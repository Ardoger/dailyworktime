package jobs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/jobs"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

const uploadFile = "uploads/0123456789abcdef0123456789abcdef.png"

// recordedReader returns the recorded transcription of the sample (F2 step 3).
type recordedReader struct{ res *vision.Result }

func (r recordedReader) Read(context.Context, []byte) (*vision.Result, error) { return r.res, nil }

// original returns the sample image, or a blank PNG (no grid) without it.
func original(t *testing.T) (data []byte, sample bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean("../../testdata/horario_ejemplo.png"))
	if err == nil {
		return data, true
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	blank := image.NewGray(image.Rect(0, 0, 4, 4))
	for i := range blank.Pix {
		blank.Pix[i] = 0xFF
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, blank); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), false
}

// TestExtractJobRunsOnRiver enqueues an extraction with the upload, starts
// River on the test schema with the recorded transcription and waits for the
// worker to leave the upload in review with its rows, cells and draft.
func TestExtractJobRunsOnRiver(t *testing.T) {
	pool := storetest.Pool(t)
	st := store.New(pool)
	ctx := context.Background()

	data, sample := original(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "uploads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(uploadFile)), data, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	raw, err := os.ReadFile("../../testdata/vision/horario_ejemplo.json")
	if err != nil {
		t.Fatal(err)
	}
	var read vision.Result
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}
	// The name is untrusted text: it must be stored literally.
	const xss = "<img src=x onerror=alert(1)>"
	read.Rows[3].Name = xss // Gustavo

	q, err := jobs.New(pool, jobs.Config{
		Store: st, Originals: root, Reader: recordedReader{&read},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(data)
	now := time.Now()
	up, err := st.CreateUpload(ctx, store.Upload{
		Source: "web", UploadedAt: now, FilePath: uploadFile,
		ContentType: "image/png", SizeBytes: int64(len(data)), Width: 4, Height: 4, SHA256: sum[:],
		WeekStart: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
	}, now.Add(-time.Hour), q.EnqueueExtract)
	if err != nil {
		t.Fatal(err)
	}
	if up.Status != store.UploadQueued {
		t.Fatalf("status = %q, want queued", up.Status)
	}

	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := q.Stop(stopCtx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})

	deadline := time.Now().Add(60 * time.Second)
	for {
		got, err := st.Upload(ctx, up.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == store.UploadReview {
			break
		}
		if got.Status == store.UploadFailed || time.Now().After(deadline) {
			t.Fatalf("upload is %q (%q)", got.Status, got.Error)
		}
		time.Sleep(100 * time.Millisecond)
	}

	ex, err := st.UploadExtraction(ctx, up.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.Rows) != len(read.Rows) {
		t.Fatalf("stored %d rows, want %d", len(ex.Rows), len(read.Rows))
	}
	if sample != (len(ex.Warnings) == 0) {
		t.Errorf("warnings = %q (sample image here: %v)", ex.Warnings, sample)
	}
	zone := ex.Rows[0]
	if zone.Kind != "zone" || zone.ZoneID == nil || zone.ZoneName != "Zona 2" || zone.Proposal != "" {
		t.Errorf("Zona 2 row = %+v", zone)
	}
	if g := ex.Rows[3]; g.RawName != xss || g.Proposal != "new_employee" || g.EmployeeID != nil {
		t.Errorf("untrusted name row = %+v", g)
	}
	german := ex.Rows[6]
	if german.RawName != "German" || len(german.Cells) != 7 {
		t.Fatalf("German = %+v", german)
	}
	tue := german.Cells[1]
	wantEntry, wantMutator := int(schedule.At(9, 0)), ""
	if sample {
		wantEntry, wantMutator = int(schedule.At(8, 30)), "descarga"
	}
	if tue.RawText != "12:30-2:00" || tue.Entry == nil || *tue.Entry != wantEntry || tue.MutatorCode != wantMutator {
		t.Errorf("German martes = %+v (entry %v)", tue, tue.Entry)
	}
	n := 0
	for _, c := range ex.Conflicts {
		if c.ZoneName == "Zona 2" {
			n++
		}
	}
	if n != 9 {
		t.Errorf("Zona 2 conflicts = %d, want 9", n)
	}
}
