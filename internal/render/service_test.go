package render

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeSource is a published week held in memory.
type fakeSource struct {
	detail  store.ScheduleDetail
	zones   []store.Zone
	emps    []store.Employee
	renders map[int64]store.Render
}

func (f *fakeSource) PublishedDetail(_ context.Context, week time.Time) (store.ScheduleDetail, error) {
	if !week.Equal(f.detail.WeekStart) {
		return store.ScheduleDetail{}, store.ErrNotFound
	}
	return f.detail, nil
}

func (f *fakeSource) Zones(context.Context) ([]store.Zone, error) { return f.zones, nil }

func (f *fakeSource) Employees(context.Context, store.EmployeeFilter) ([]store.Employee, error) {
	return f.emps, nil
}

func (f *fakeSource) Render(_ context.Context, _ time.Time, id int64) (store.Render, error) {
	r, ok := f.renders[id]
	if !ok {
		return store.Render{}, store.ErrNotFound
	}
	return r, nil
}

func (f *fakeSource) SaveRender(_ context.Context, r store.Render) (string, error) {
	prev := f.renders[r.EmployeeID].FileName
	f.renders[r.EmployeeID] = r
	return prev, nil
}

// countingCapturer returns a small valid PNG and counts its captures.
type countingCapturer struct{ calls int }

func (c *countingCapturer) Capture(context.Context, []byte) ([]byte, error) {
	c.calls++
	return testPNG(), nil
}

func testPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func newFakeSource(t *testing.T) *fakeSource {
	t.Helper()
	published := time.Date(2026, 12, 13, 23, 5, 0, 0, time.UTC)
	return &fakeSource{
		detail: store.ScheduleDetail{
			Schedule: store.Schedule{
				ID: 7, WeekStart: testWeek, Version: 1, Status: store.SchedulePublished, PublishedAt: &published,
				Rules: []byte(`{"Timezone":"America/Mexico_City"}`),
			},
			Days: scheduleDays(t, 1, 10, germanCells),
		},
		zones:   []store.Zone{{ID: 10, Name: "Zona 2"}},
		emps:    []store.Employee{{ID: 1, ZoneID: 10, DisplayName: "German"}},
		renders: map[int64]store.Render{},
	}
}

func TestEnsureRendersOnlyWhenContentChanges(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	src := newFakeSource(t)
	capt := &countingCapturer{}
	svc := NewService(src, capt, root, quietLogger)
	ctx := context.Background()

	first, err := svc.EnsureEmployee(ctx, testWeek, 1)
	if err != nil {
		t.Fatal(err)
	}
	if capt.calls != 1 || !validFileName(first) {
		t.Fatalf("first render: %d captures, file %q", capt.calls, first)
	}
	p, err := svc.Person(ctx, testWeek, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Page.UpdatedText(); got != "13 de diciembre de 2026, 17:05" {
		t.Errorf("update date in the rules' time zone = %q", got)
	}

	// Same content: no capture, same file.
	again, err := svc.EnsureEmployee(ctx, testWeek, 1)
	if err != nil || again != first || capt.calls != 1 {
		t.Fatalf("unchanged render = %q, %v after %d captures", again, err, capt.calls)
	}
	// A newer version that leaves the person's week alone keeps the image.
	later := src.detail.PublishedAt.Add(24 * time.Hour)
	src.detail.ID, src.detail.Version, src.detail.PublishedAt = 8, 2, &later
	if again, err = svc.EnsureEmployee(ctx, testWeek, 1); err != nil || again != first || capt.calls != 1 {
		t.Fatalf("republished unchanged = %q, %v after %d captures", again, err, capt.calls)
	}

	// A changed day renders again and removes the old file.
	entry := int(schedule.At(8, 0))
	src.detail.Days[0].Entry = &entry
	changed, err := svc.EnsureEmployee(ctx, testWeek, 1)
	if err != nil {
		t.Fatal(err)
	}
	if capt.calls != 2 || changed == first {
		t.Fatalf("changed render = %q after %d captures", changed, capt.calls)
	}
	if _, err := root.Stat(filepath.Join(Dir, first)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old file still there: %v", err)
	}
	f, err := svc.Open(changed)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	_ = f.Close()
	if !bytes.Equal(data, testPNG()) {
		t.Error("saved file is not the captured PNG")
	}

	// A file lost from disk is rendered again.
	if err := root.Remove(filepath.Join(Dir, changed)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EnsureEmployee(ctx, testWeek, 1); err != nil || capt.calls != 3 {
		t.Fatalf("missing file: %v after %d captures", err, capt.calls)
	}

	// Unknown people and weeks are not found.
	if _, err := svc.EnsureEmployee(ctx, testWeek, 99); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown employee = %v", err)
	}
	if _, err := svc.EnsureEmployee(ctx, testWeek.AddDate(0, 0, 7), 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unpublished week = %v", err)
	}
}

func TestOpenRejectsOtherNames(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	svc := NewService(newFakeSource(t), &countingCapturer{}, root, quietLogger)
	for _, name := range []string{"", "../x.png", "German.png", "0123456789ABCDEF0123456789ABCDEF.png", "0123456789abcdef0123456789abcdef.jpg"} {
		if f, err := svc.Open(name); err == nil {
			_ = f.Close()
			t.Errorf("Open(%q) succeeded", name)
		}
	}
}
