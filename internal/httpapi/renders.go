package httpapi

import (
	"archive/zip"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/store"
)

const (
	msgNotPublished = "esa semana no tiene un horario publicado o la persona no está en él"
	msgRenderFailed = "no se pudo generar la imagen del horario; intenta de nuevo en un momento"

	// zipWriteTimeout replaces the server's WriteTimeout for the ZIP download:
	// it bounds rendering every missing PNG of the week (up to
	// render.DefaultCaptureTimeout each) plus sending the archive.
	zipWriteTimeout = 15 * time.Minute
)

// rendersAPI serves the PNG of each person's published week and the ZIP of
// the whole week. A PNG that does not exist yet (or is stale) is rendered in
// the request, so the download always matches the newest published version;
// normally the render job has already made it after the publication.
type rendersAPI struct {
	svc    *render.Service
	logger *slog.Logger
}

func (a *rendersAPI) routes(r chi.Router) {
	r.Get("/weeks/{start}/employees/{file}", a.png)
	r.Get("/weeks/{start}/export.zip", a.zip)
}

// downloadHeaders marks a download: its type, a server-made file name, no
// sniffing and no caching.
func downloadHeaders(w http.ResponseWriter, contentType, filename string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
}

// renderFail answers a person or week that is not published with 404 and a
// failed render with 503, logging the cause.
func (a *rendersAPI) renderFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, msgNotPublished)
		return
	}
	a.logger.ErrorContext(r.Context(), "render failed", "path", r.URL.Path, "error", err)
	writeError(w, http.StatusServiceUnavailable, msgRenderFailed)
}

func (a *rendersAPI) png(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	raw, isPNG := strings.CutSuffix(chi.URLParam(r, "file"), ".png")
	id, err := strconv.ParseInt(raw, 10, 64)
	if !isPNG || err != nil || id < 1 {
		notFound(w, r)
		return
	}
	a.servePNG(w, r, week, id)
}

// servePNG sends the PNG of one person of a published week; the caller has
// already decided the requester may see it.
func (a *rendersAPI) servePNG(w http.ResponseWriter, r *http.Request, week time.Time, id int64) {
	ctx := r.Context()
	p, err := a.svc.Person(ctx, week, id)
	if err != nil {
		a.renderFail(w, r, err)
		return
	}
	name, err := a.svc.Ensure(ctx, p)
	if err != nil {
		a.renderFail(w, r, err)
		return
	}
	f, err := a.svc.Open(name)
	if err != nil {
		a.renderFail(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	downloadHeaders(w, "image/png", render.FileName(p.Page.Zone, p.Page.Name)+"-"+week.Format(time.DateOnly)+".png")
	if st, err := f.Stat(); err == nil {
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	}
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, f); err != nil {
		a.logger.InfoContext(ctx, "send png", "path", r.URL.Path, "error", err)
	}
}

// zipEntry is one PNG of the ZIP.
type zipEntry struct {
	name string
	file string
}

// zipNames names each PNG of the ZIP "zona-nombre.png"; two people whose
// names reduce to the same text get "-2", "-3"...
func zipNames(people []render.Person) []string {
	out := make([]string, len(people))
	used := map[string]bool{}
	for i, p := range people {
		base := render.FileName(p.Page.Zone, p.Page.Name)
		name := base + ".png"
		for n := 2; used[name]; n++ {
			name = base + "-" + strconv.Itoa(n) + ".png"
		}
		used[name] = true
		out[i] = name
	}
	return out
}

// zip streams one PNG per person of the published week. Every PNG is made
// before the first byte is sent, so a failed render still gets a clean error
// instead of a broken archive.
func (a *rendersAPI) zip(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	// Rendering a large week takes longer than the server's WriteTimeout,
	// which would cut the archive: this route gets its own write deadline.
	// A writer without deadlines (a test recorder) has nothing to cut.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(zipWriteTimeout)); err != nil &&
		!errors.Is(err, http.ErrNotSupported) {
		a.logger.WarnContext(ctx, "zip write deadline", "path", r.URL.Path, "error", err)
	}
	people, err := a.svc.Week(ctx, week)
	if err != nil {
		a.renderFail(w, r, err)
		return
	}
	names := zipNames(people)
	entries := make([]zipEntry, len(people))
	for i, p := range people {
		file, err := a.svc.Ensure(ctx, p)
		if err != nil {
			a.renderFail(w, r, err)
			return
		}
		entries[i] = zipEntry{name: names[i], file: file}
	}

	downloadHeaders(w, "application/zip", "horarios-"+week.Format(time.DateOnly)+".zip")
	w.WriteHeader(http.StatusOK)
	zw := zip.NewWriter(w)
	modified := time.Now()
	for _, e := range entries {
		if err := a.addToZip(zw, e, modified); err != nil {
			// The status is already sent: abort so the client sees a broken
			// download rather than a short archive.
			a.logger.ErrorContext(ctx, "write zip", "path", r.URL.Path, "entry", e.name, "error", err)
			panic(http.ErrAbortHandler)
		}
	}
	if err := zw.Close(); err != nil {
		a.logger.InfoContext(ctx, "close zip", "path", r.URL.Path, "error", err)
	}
}

func (a *rendersAPI) addToZip(zw *zip.Writer, e zipEntry, modified time.Time) error {
	f, err := a.svc.Open(e.file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	// PNGs are already compressed: store them as they are.
	dst, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store, Modified: modified})
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, f)
	return err
}
