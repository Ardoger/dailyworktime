package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/jobs"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

const uploadsPath = "/api/admin/uploads"

type uploadEnv struct {
	*cfgEnv
	pool *pgxpool.Pool
	dir  string
}

// newUploadEnv signs an admin in at the given time (America/Mexico_City, the
// default timezone) with uploads enabled on a temporary STORAGE_DIR and an
// unstarted River client that only inserts jobs.
func newUploadEnv(t *testing.T, at time.Time, mod func(*Deps)) *uploadEnv {
	t.Helper()
	return newUploadEnvWith(t, at, mod, jobs.Config{}, false)
}

// newUploadEnvWith also takes the jobs configuration (Store and Logger are
// filled in) and, with start, runs the workers until the test ends.
func newUploadEnvWith(t *testing.T, at time.Time, mod func(*Deps), cfg jobs.Config, start bool) *uploadEnv {
	t.Helper()
	pool := storetest.Pool(t)
	st := store.New(pool)
	cfg.Store, cfg.Logger = st, quietLogger
	q, err := jobs.New(pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if start {
		if err := q.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := q.Stop(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	env := newAuthEnv(t, false, st, func(d *Deps) {
		d.Config, d.Jobs, d.Storage, d.LoginLimit = st, q, root, 100
		if mod != nil {
			mod(d)
		}
	})
	env.clock.t = at
	return &uploadEnv{cfgEnv: &cfgEnv{authEnv: env, st: st, token: env.login()}, pool: pool, dir: dir}
}

func mexicoCity(t *testing.T, year int, month time.Month, day, hour int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(year, month, day, hour, 0, 0, 0, loc)
}

// multipartFile builds a body with one "file" part. The part claims to be
// a PNG named horario.png whatever data holds: the server must not trust it.
func multipartFile(t *testing.T, field string, data []byte) (io.Reader, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="`+field+`"; filename="horario.png"`)
	h.Set("Content-Type", "image/png")
	pw, err := mw.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &b, mw.FormDataContentType()
}

func (e *uploadEnv) send(body io.Reader, contentType string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := e.req(http.MethodPost, uploadsPath, e.token, true)
	r.Body = io.NopCloser(body)
	r.Header.Set("Content-Type", contentType)
	return do(e.t, e.h, r)
}

func (e *uploadEnv) upload(data []byte) *httptest.ResponseRecorder {
	e.t.Helper()
	body, ct := multipartFile(e.t, "file", data)
	return e.send(body, ct)
}

// stored counts the upload rows and the files saved under STORAGE_DIR.
func (e *uploadEnv) stored() (rows, files int) {
	e.t.Helper()
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM uploads").Scan(&rows); err != nil {
		e.t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(e.dir, intake.Dir))
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	return rows, len(entries)
}

func pngOf(t *testing.T, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{R: shade, G: 200, B: 100, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pngHeader is only a PNG signature and an IHDR chunk with a valid CRC:
// enough for image.DecodeConfig, with no pixels behind it.
func pngHeader(w, h uint32) []byte {
	ihdr := make([]byte, 0, 17)
	ihdr = append(ihdr, "IHDR"...)
	ihdr = binary.BigEndian.AppendUint32(ihdr, w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, 8, 2, 0, 0, 0) // 8-bit RGB, no interlace
	out := []byte("\x89PNG\r\n\x1a\n")
	out = binary.BigEndian.AppendUint32(out, 13)
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

// webpHeader is a lossless (VP8L) WebP header of w×h, without pixels.
func webpHeader(w, h uint32) []byte {
	chunk := []byte{0x2f}
	chunk = binary.LittleEndian.AppendUint32(chunk, (w-1)|(h-1)<<14)
	chunk = append(chunk, 0) // pad to an even size
	out := []byte("RIFF")
	out = binary.LittleEndian.AppendUint32(out, 4+8+6) // "WEBP", chunk header, chunk
	out = append(out, "WEBPVP8L"...)
	out = binary.LittleEndian.AppendUint32(out, 5)
	return append(out, chunk...)
}

func TestUploadRoutesNeedAnAdminSession(t *testing.T) {
	env := newUploadEnv(t, time.Now(), nil)
	for _, rt := range []string{"POST " + uploadsPath, "GET " + uploadsPath, "GET " + uploadsPath + "/1"} {
		method, path, _ := strings.Cut(rt, " ")
		if got := env.call(method, path, "", ""); got.Code != http.StatusUnauthorized {
			t.Errorf("%s without session = %d, want 401", rt, got.Code)
		}
	}
	body, ct := multipartFile(t, "file", pngOf(t, 4, 4, 1))
	r := env.req(http.MethodPost, uploadsPath, "", false)
	r.Body = io.NopCloser(body)
	r.Header.Set("Content-Type", ct)
	if got := do(t, env.h, r).Code; got != http.StatusUnauthorized {
		t.Errorf("upload without session = %d, want 401", got)
	}
	if rows, files := env.stored(); rows != 0 || files != 0 {
		t.Errorf("stored %d rows and %d files without a session", rows, files)
	}
}

func TestUploadStoresImageComputesWeekAndEnqueues(t *testing.T) {
	// Sunday 13 December 2026, 17:00: before the 20:00 cutoff, so the week of
	// 7 to 13 December (PLAN 2.6).
	env := newUploadEnv(t, mexicoCity(t, 2026, time.December, 13, 17), nil)
	ctx := context.Background()

	rec := env.upload(pngOf(t, 40, 30, 1))
	env.want(rec, http.StatusCreated)
	got := decodeBody[uploadJSON](t, rec)
	if got.WeekStart != "2026-12-07" || got.WeekEnd != "2026-12-13" || got.Status != store.UploadQueued {
		t.Errorf("upload = %+v", got)
	}
	if got.ContentType != "image/png" || got.Width != 40 || got.Height != 30 || len(got.SHA256) != 64 {
		t.Errorf("image fields = %+v", got)
	}
	if strings.Contains(rec.Body.String(), "uploads/") || strings.Contains(rec.Body.String(), "horario") {
		t.Errorf("response leaks a path or the client's file name: %s", rec.Body.String())
	}

	// The original is saved under a generated name, never the client's.
	saved, err := env.st.Upload(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^uploads/[0-9a-f]{32}\.png$`).MatchString(saved.FilePath) {
		t.Errorf("file path = %q", saved.FilePath)
	}
	data, err := os.ReadFile(filepath.Join(env.dir, filepath.FromSlash(saved.FilePath)))
	if err != nil || !bytes.Equal(data, pngOf(t, 40, 30, 1)) {
		t.Errorf("saved file differs (%v)", err)
	}

	// The extract job is in River's table, for this upload.
	var jobsFound int
	err = env.pool.QueryRow(ctx,
		"SELECT count(*) FROM river_job WHERE kind = 'extract' AND (args->>'upload_id')::bigint = $1", got.ID).Scan(&jobsFound)
	if err != nil || jobsFound != 1 {
		t.Errorf("extract jobs for upload %d = %d (%v)", got.ID, jobsFound, err)
	}
	if actions := strings.Join(auditActions(t, env.cfgEnv), ","); !strings.Contains(actions, "upload.create") {
		t.Errorf("audit = %s", actions)
	}

	// From the Sunday cutoff on, the next week (a new session: the old one
	// idled out).
	env.clock.t = mexicoCity(t, 2026, time.December, 13, 20)
	env.token = env.login()
	rec = env.upload(pngOf(t, 40, 30, 2))
	env.want(rec, http.StatusCreated)
	if second := decodeBody[uploadJSON](t, rec); second.WeekStart != "2026-12-14" || second.WeekEnd != "2026-12-20" {
		t.Errorf("week at 20:00 = %s to %s", second.WeekStart, second.WeekEnd)
	}

	rec = env.admin(http.MethodGet, uploadsPath+"/"+strconv.FormatInt(got.ID, 10), "")
	env.want(rec, http.StatusOK)
	if one := decodeBody[uploadJSON](t, rec); one.ID != got.ID || one.Status != store.UploadQueued || one.Error != "" {
		t.Errorf("GET upload = %+v", one)
	}
	env.want(env.admin(http.MethodGet, uploadsPath+"/999999", ""), http.StatusNotFound)
	env.want(env.admin(http.MethodGet, uploadsPath+"/abc", ""), http.StatusNotFound)

	rec = env.admin(http.MethodGet, uploadsPath, "")
	env.want(rec, http.StatusOK)
	list := decodeBody[map[string][]uploadJSON](t, rec)["uploads"]
	if len(list) != 2 || list[0].WeekStart != "2026-12-14" || list[1].ID != got.ID {
		t.Errorf("list = %+v", list)
	}
}

func TestUploadAcceptsJPEGAndWebP(t *testing.T) {
	env := newUploadEnv(t, time.Now(), nil)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 6)), nil); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		data []byte
		ct   string
		ext  string
	}{
		"jpeg": {b.Bytes(), "image/jpeg", ".jpg"},
		"webp": {webpHeader(120, 80), "image/webp", ".webp"},
	} {
		rec := env.upload(tc.data)
		if rec.Code != http.StatusCreated {
			t.Errorf("%s: status %d: %s", name, rec.Code, rec.Body.String())
			continue
		}
		got := decodeBody[uploadJSON](t, rec)
		saved, err := env.st.Upload(context.Background(), got.ID)
		if err != nil || got.ContentType != tc.ct || !strings.HasSuffix(saved.FilePath, tc.ext) {
			t.Errorf("%s: %+v, path %q, %v", name, got, saved.FilePath, err)
		}
	}
}

// TestUploadRejections covers SEGURIDAD criterion 15: size, type by content
// and dimensions. Nothing is stored for a rejected upload.
func TestUploadRejections(t *testing.T) {
	env := newUploadEnv(t, time.Now(), func(d *Deps) { d.UploadLimit = 100 })

	tooBig := append(pngOf(t, 2, 2, 1), make([]byte, MaxUploadBytes)...)
	exe := append([]byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xff\xff"), bytes.Repeat([]byte("This program cannot be run in DOS mode."), 20)...)
	for name, tc := range map[string]struct {
		data   []byte
		status int
	}{
		"over 10 MB":                    {tooBig, http.StatusRequestEntityTooLarge},
		"executable renamed to .png":    {exe, http.StatusUnsupportedMediaType},
		"text renamed to .png":          {[]byte("hola, no soy una imagen"), http.StatusUnsupportedMediaType},
		"PNG signature with garbage":    {append([]byte("\x89PNG\r\n\x1a\n"), "garbage garbage garbage"...), http.StatusUnsupportedMediaType},
		"PNG header with a bad CRC":     {append(pngHeader(100, 100)[:29], 0, 0, 0, 0), http.StatusUnsupportedMediaType},
		"GIF is not in the list":        {[]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), http.StatusUnsupportedMediaType},
		"PNG of 20000 x 20000 (header)": {pngHeader(20000, 20000), http.StatusRequestEntityTooLarge},
		"PNG of 8001 x 10 (header)":     {pngHeader(8001, 10), http.StatusRequestEntityTooLarge},
		"WebP of 10 x 9000 (header)":    {webpHeader(10, 9000), http.StatusRequestEntityTooLarge},
		"PNG of 0 x 10 (header)":        {pngHeader(0, 10), http.StatusUnsupportedMediaType},
		"empty file":                    {nil, http.StatusBadRequest},
	} {
		if rec := env.upload(tc.data); rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
		}
	}

	// A body far over the limit is cut by MaxBytesReader.
	body, ct := multipartFile(t, "file", make([]byte, 2*MaxUploadBytes))
	if rec := env.send(body, ct); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("20 MB body: status %d", rec.Code)
	}
	// Exactly 10 MB is still within the limit (and then fails as a type).
	body, ct = multipartFile(t, "file", make([]byte, MaxUploadBytes))
	if rec := env.send(body, ct); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("10 MB of zeros: status %d", rec.Code)
	}

	body, ct = multipartFile(t, "image", pngOf(t, 2, 2, 1))
	if rec := env.send(body, ct); rec.Code != http.StatusBadRequest {
		t.Errorf("wrong field name: status %d", rec.Code)
	}
	if rec := env.send(bytes.NewReader(pngOf(t, 2, 2, 1)), "image/png"); rec.Code != http.StatusBadRequest {
		t.Errorf("raw body: status %d", rec.Code)
	}

	if rows, files := env.stored(); rows != 0 || files != 0 {
		t.Errorf("rejections stored %d rows and %d files", rows, files)
	}
	if n := len(auditActions(t, env.cfgEnv)); n != 0 {
		t.Errorf("rejections left %d audit rows", n)
	}
}

func TestUploadDuplicateAnswers409WithTheExistingID(t *testing.T) {
	env := newUploadEnv(t, time.Now(), nil)
	img := pngOf(t, 10, 10, 7)
	rec := env.upload(img)
	env.want(rec, http.StatusCreated)
	first := decodeBody[uploadJSON](t, rec)

	rec = env.upload(img)
	env.want(rec, http.StatusConflict)
	dup := decodeBody[duplicateJSON](t, rec)
	if dup.ID != first.ID || dup.Error != msgUploadDuplicate {
		t.Errorf("409 body = %+v, want id %d", dup, first.ID)
	}
	if rows, files := env.stored(); rows != 1 || files != 1 {
		t.Errorf("after a duplicate: %d rows and %d files, want 1 and 1", rows, files)
	}

	// Once the first one failed, the same image may be uploaded again.
	if err := env.st.TransitionUpload(context.Background(), first.ID, []string{store.UploadQueued}, store.UploadFailed, "x"); err != nil {
		t.Fatal(err)
	}
	env.want(env.upload(img), http.StatusCreated)
}

func TestUploadHourlyLimitPerAdmin(t *testing.T) {
	env := newUploadEnv(t, time.Now(), nil)
	for i := range DefaultUploadLimit {
		// Rejected attempts count too: the limit is on requests.
		if rec := env.send(strings.NewReader("x"), "text/plain"); rec.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d: status %d", i+1, rec.Code)
		}
	}
	rec := env.upload(pngOf(t, 3, 3, 3))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("upload %d: status %d, Retry-After %q", DefaultUploadLimit+1, rec.Code, rec.Header().Get("Retry-After"))
	}
	if rows, _ := env.stored(); rows != 0 {
		t.Errorf("limited upload stored %d rows", rows)
	}
	env.clock.Advance(time.Hour)
	env.want(env.upload(pngOf(t, 3, 3, 3)), http.StatusCreated)
}

func TestSettingsIncludeInactiveZonesRoundTrip(t *testing.T) {
	env := newUploadEnv(t, mexicoCity(t, 2026, time.December, 13, 17), nil)
	const path = "/api/admin/config/settings"
	read := func(rec *httptest.ResponseRecorder) bool {
		t.Helper()
		env.want(rec, http.StatusOK)
		s := decodeBody[settingsBody](t, rec)
		if s.IncludeInactiveZones == nil {
			t.Fatal("include_inactive_zones is missing from the settings")
		}
		return *s.IncludeInactiveZones
	}

	if read(env.admin(http.MethodGet, path, "")) {
		t.Fatal("include_inactive_zones must default to false")
	}
	settings := `{"timezone":"America/Mexico_City","week_cutoff":"20:00","short_lunch_minutes":30,` +
		`"tentative_lunch_minutes":60,"rest_limit":2,"am_from":7,"am_to":11`
	if !read(env.admin(http.MethodPut, path, settings+`,"include_inactive_zones":true}`)) {
		t.Fatal("include_inactive_zones was not saved")
	}
	// A PUT without the field keeps the value.
	if !read(env.admin(http.MethodPut, path, settings+`}`)) {
		t.Fatal("a PUT without include_inactive_zones changed it")
	}
	if read(env.admin(http.MethodPut, path, settings+`,"include_inactive_zones":false}`)) {
		t.Fatal("include_inactive_zones was not turned off")
	}
}

func TestSettingsAutoPublishRoundTrip(t *testing.T) {
	env := newUploadEnv(t, mexicoCity(t, 2026, time.December, 13, 17), nil)
	const path = "/api/admin/config/settings"
	read := func(rec *httptest.ResponseRecorder) bool {
		t.Helper()
		env.want(rec, http.StatusOK)
		s := decodeBody[settingsBody](t, rec)
		if s.AutoPublish == nil {
			t.Fatal("auto_publish is missing from the settings")
		}
		return *s.AutoPublish
	}

	if !read(env.admin(http.MethodGet, path, "")) {
		t.Fatal("auto_publish must default to true")
	}
	settings := `{"timezone":"America/Mexico_City","week_cutoff":"20:00","short_lunch_minutes":30,` +
		`"tentative_lunch_minutes":60,"rest_limit":2,"am_from":7,"am_to":11`
	if read(env.admin(http.MethodPut, path, settings+`,"auto_publish":false}`)) {
		t.Fatal("auto_publish was not turned off")
	}
	// A PUT without the field keeps the value.
	if read(env.admin(http.MethodPut, path, settings+`}`)) {
		t.Fatal("a PUT without auto_publish changed it")
	}
	if !read(env.admin(http.MethodPut, path, settings+`,"auto_publish":true}`)) {
		t.Fatal("auto_publish was not turned on")
	}
}

func TestUploadDailyExtractionQuota(t *testing.T) {
	env := newUploadEnv(t, mexicoCity(t, 2026, time.December, 13, 17), nil)

	rec := env.admin(http.MethodGet, "/api/admin/config/settings", "")
	env.want(rec, http.StatusOK)
	s := decodeBody[settingsBody](t, rec)
	if s.MaxExtractionsPerDay == nil || *s.MaxExtractionsPerDay != store.DefaultMaxExtractionsPerDay {
		t.Fatalf("default max_extractions_per_day = %v", s.MaxExtractionsPerDay)
	}
	settings := `{"timezone":"America/Mexico_City","week_cutoff":"20:00","short_lunch_minutes":30,` +
		`"tentative_lunch_minutes":60,"rest_limit":2,"am_from":7,"am_to":11`
	env.want(env.admin(http.MethodPut, "/api/admin/config/settings", settings+`,"max_extractions_per_day":-1}`), http.StatusBadRequest)
	env.want(env.admin(http.MethodPut, "/api/admin/config/settings", settings+`,"max_extractions_per_day":2}`), http.StatusOK)
	// A PUT without the field keeps the cap.
	rec = env.admin(http.MethodPut, "/api/admin/config/settings", settings+`}`)
	env.want(rec, http.StatusOK)
	if s := decodeBody[settingsBody](t, rec); s.MaxExtractionsPerDay == nil || *s.MaxExtractionsPerDay != 2 {
		t.Fatalf("max_extractions_per_day after PUT = %v", s.MaxExtractionsPerDay)
	}

	env.want(env.upload(pngOf(t, 5, 5, 1)), http.StatusCreated)
	env.want(env.upload(pngOf(t, 5, 5, 2)), http.StatusCreated)
	rec = env.upload(pngOf(t, 5, 5, 3))
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "tope diario") {
		t.Fatalf("third upload: %d %s", rec.Code, rec.Body.String())
	}
	// Until midnight in Mexico City: 7 hours.
	if ra := rec.Header().Get("Retry-After"); ra != strconv.Itoa(7*3600) {
		t.Errorf("Retry-After = %q", ra)
	}
	if rows, files := env.stored(); rows != 2 || files != 2 {
		t.Errorf("after the quota: %d rows and %d files, want 2 and 2", rows, files)
	}

	// The next local day has its own quota (a new session: the old one idled out).
	env.clock.Advance(8 * time.Hour)
	env.token = env.login()
	env.want(env.upload(pngOf(t, 5, 5, 3)), http.StatusCreated)
}

func TestUploadImageIsServedToAdminsWithItsType(t *testing.T) {
	env := newUploadEnv(t, mexicoCity(t, 2026, time.December, 13, 17), nil)
	data := pngOf(t, 40, 30, 1)
	created := decodeBody[uploadJSON](t, env.upload(data))
	path := uploadsPath + "/" + strconv.FormatInt(created.ID, 10) + "/image"

	if got := env.call(http.MethodGet, path, "", ""); got.Code != http.StatusUnauthorized {
		t.Errorf("image without session = %d, want 401", got.Code)
	}
	rec := env.admin(http.MethodGet, path, "")
	env.want(rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff")
	}
	if !bytes.Equal(rec.Body.Bytes(), data) {
		t.Errorf("body differs from the uploaded image")
	}
	env.want(env.admin(http.MethodGet, uploadsPath+"/999999/image", ""), http.StatusNotFound)

	// An employee session is signed in but not an admin: 403, never the image.
	emp, _, err := env.svc.CreateSession(context.Background(), store.SubjectEmployee, 7)
	if err != nil {
		t.Fatal(err)
	}
	got := env.call(http.MethodGet, path, emp, "")
	if got.Code != http.StatusForbidden {
		t.Errorf("image with an employee session = %d, want 403", got.Code)
	}
	if bytes.Contains(got.Body.Bytes(), data) {
		t.Errorf("the 403 carries the image")
	}
}
