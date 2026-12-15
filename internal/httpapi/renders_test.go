package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/store"
)

var renderWeek = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

// renderSource is a published week in memory.
type renderSource struct {
	detail  store.ScheduleDetail
	zones   []store.Zone
	emps    []store.Employee
	renders map[int64]store.Render
}

func (s *renderSource) PublishedDetail(_ context.Context, week time.Time) (store.ScheduleDetail, error) {
	if !week.Equal(s.detail.WeekStart) {
		return store.ScheduleDetail{}, store.ErrNotFound
	}
	return s.detail, nil
}

func (s *renderSource) Zones(context.Context) ([]store.Zone, error) { return s.zones, nil }

func (s *renderSource) Employees(context.Context, store.EmployeeFilter) ([]store.Employee, error) {
	return s.emps, nil
}

func (s *renderSource) Render(_ context.Context, _ time.Time, id int64) (store.Render, error) {
	r, ok := s.renders[id]
	if !ok {
		return store.Render{}, store.ErrNotFound
	}
	return r, nil
}

func (s *renderSource) SaveRender(_ context.Context, r store.Render) (string, error) {
	prev := s.renders[r.EmployeeID].FileName
	s.renders[r.EmployeeID] = r
	return prev, nil
}

type pngCapturer struct {
	calls int
	// delay makes each capture as slow as a real browser on a busy server.
	delay time.Duration
}

func (c *pngCapturer) Capture(context.Context, []byte) ([]byte, error) {
	c.calls++
	time.Sleep(c.delay)
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1)))
	return buf.Bytes(), nil
}

// newRenderService publishes a week with five people, two of whose names
// reduce to the same file name and one with markup in it.
func newRenderService(t *testing.T) (*render.Service, *pngCapturer) {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	published := renderWeek.Add(-time.Hour)
	src := &renderSource{
		detail: store.ScheduleDetail{Schedule: store.Schedule{
			ID: 1, WeekStart: renderWeek, Version: 1, Status: store.SchedulePublished, PublishedAt: &published, Rules: []byte(`{}`),
		}},
		zones: []store.Zone{{ID: 1, Name: "Zona 2"}, {ID: 2, Name: "Óptica"}, {ID: 3, Name: "Zona 1"}},
		emps: []store.Employee{
			{ID: 1, ZoneID: 1, DisplayName: "German"},
			{ID: 2, ZoneID: 1, DisplayName: "Ángel Orozco"},
			{ID: 3, ZoneID: 2, DisplayName: "Ángel"},
			{ID: 4, ZoneID: 2, DisplayName: "Angel"},
			{ID: 5, ZoneID: 3, DisplayName: `<img src=x>/..\x`},
		},
		renders: map[int64]store.Render{},
	}
	for _, e := range src.emps {
		entry := 540
		src.detail.Days = append(src.detail.Days, store.ScheduleDay{
			EmployeeID: e.ID, ZoneID: e.ZoneID, Date: renderWeek, Kind: "work", Entry: &entry,
		})
	}
	capt := &pngCapturer{}
	return render.NewService(src, capt, root, quietLogger), capt
}

func rendersRouter(svc *render.Service) http.Handler {
	r := chi.NewRouter()
	(&rendersAPI{svc: svc, logger: quietLogger}).routes(r)
	return r
}

func TestRenderRoutesNeedSession(t *testing.T) {
	svc, capt := newRenderService(t)
	h := NewRouter(Deps{Logger: quietLogger, DB: fakePinger{}, Renders: svc})
	for _, path := range []string{"/api/admin/weeks/2026-12-14/employees/1.png", "/api/admin/weeks/2026-12-14/export.zip"} {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized || decodeBody[errorBody](t, rec).Error != msgUnauthorized {
			t.Errorf("GET %s without session = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if capt.calls != 0 {
		t.Errorf("%d renders without a session", capt.calls)
	}
}

func checkDownloadHeaders(t *testing.T, rec *httptest.ResponseRecorder, contentType, disposition string) {
	t.Helper()
	h := rec.Header()
	for key, want := range map[string]string{
		"Content-Type": contentType, "Content-Disposition": disposition,
		"X-Content-Type-Options": "nosniff", "Cache-Control": "no-store",
	} {
		if got := h.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestEmployeePNG(t *testing.T) {
	svc, capt := newRenderService(t)
	h := rendersRouter(svc)

	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/weeks/2026-12-14/employees/2.png", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	checkDownloadHeaders(t, rec, "image/png", `attachment; filename=zona-2-angel-orozco-2026-12-14.png`)
	if _, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Errorf("body is not a PNG: %v", err)
	}
	// A second download reuses the image.
	if rec := do(t, h, httptest.NewRequest(http.MethodGet, "/weeks/2026-12-14/employees/2.png", nil)); rec.Code != http.StatusOK || capt.calls != 1 {
		t.Errorf("second download = %d after %d renders", rec.Code, capt.calls)
	}

	// Markup in a name never reaches the header.
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/weeks/2026-12-14/employees/5.png", nil))
	checkDownloadHeaders(t, rec, "image/png", `attachment; filename=zona-1-img-src-x-x-2026-12-14.png`)

	for _, path := range []string{
		"/weeks/2026-12-14/employees/99.png", // not in the week
		"/weeks/2026-12-21/employees/1.png",  // week not published
		"/weeks/2026-12-14/employees/1.jpg",
		"/weeks/2026-12-14/employees/abc.png",
		"/weeks/2026-12-14/employees/0.png",
		"/weeks/2026-12-15/employees/1.png", // not a Monday
	} {
		if rec := do(t, h, httptest.NewRequest(http.MethodGet, path, nil)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestExportZip(t *testing.T) {
	svc, _ := newRenderService(t)
	h := rendersRouter(svc)

	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/weeks/2026-12-14/export.zip", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	checkDownloadHeaders(t, rec, "application/zip", `attachment; filename=horarios-2026-12-14.zip`)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zona-2-german.png", "zona-2-angel-orozco.png", "optica-angel.png", "optica-angel-2.png", "zona-1-img-src-x-x.png",
	}
	if len(zr.File) != len(want) {
		t.Fatalf("zip has %d files, want %d", len(zr.File), len(want))
	}
	for i, f := range zr.File {
		if f.Name != want[i] {
			t.Errorf("entry %d = %q, want %q", i, f.Name, want[i])
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			t.Errorf("entry %s is not a PNG: %v", f.Name, err)
		}
	}

	if rec := do(t, h, httptest.NewRequest(http.MethodGet, "/weeks/2026-12-21/export.zip", nil)); rec.Code != http.StatusNotFound {
		t.Errorf("unpublished week = %d, want 404", rec.Code)
	}
}

// TestExportZipOutlivesWriteTimeout renders a week that takes longer than the
// server's WriteTimeout: the PNG route, which keeps that timeout, is cut,
// while the ZIP route sets its own deadline and arrives whole.
func TestExportZipOutlivesWriteTimeout(t *testing.T) {
	const writeTimeout = 200 * time.Millisecond
	get := func(t *testing.T, path string) (*http.Response, []byte, error) {
		t.Helper()
		svc, capt := newRenderService(t)
		capt.delay = 2 * writeTimeout
		srv := httptest.NewUnstartedServer(rendersRouter(svc))
		srv.Config.WriteTimeout = writeTimeout
		srv.Start()
		t.Cleanup(srv.Close)
		res, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		return res, body, err
	}

	if res, _, err := get(t, "/weeks/2026-12-14/employees/1.png"); err == nil {
		t.Fatalf("PNG slower than WriteTimeout arrived (status %d): the test no longer exercises the timeout", res.StatusCode)
	}

	res, body, err := get(t, "/weeks/2026-12-14/export.zip")
	if err != nil {
		t.Fatalf("ZIP cut by the server's WriteTimeout: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d %s", res.StatusCode, body)
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 5 {
		t.Errorf("zip has %d files, want 5", len(zr.File))
	}
}
