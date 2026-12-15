package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg" // registers JPEG for image.DecodeConfig
	_ "image/png"  // registers PNG for image.DecodeConfig
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	_ "golang.org/x/image/webp" // registers WebP for image.DecodeConfig

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Upload limits (SEGURIDAD criteria 9 and 15).
const (
	MaxUploadBytes     int64 = 10 << 20
	MaxUploadDimension       = 8000
	DefaultUploadLimit       = 10
)

const (
	// multipartSlack is the room the multipart framing gets around the file.
	multipartSlack int64 = 64 << 10
	uploadsDir           = "uploads"
	recentUploads        = 20
)

const (
	msgUploadForm       = "envía la imagen en un formulario multipart con un solo campo file"
	msgUploadTooLarge   = "la imagen supera el máximo de 10 MB"
	msgUploadType       = "el archivo debe ser una imagen PNG, JPEG o WebP"
	msgUploadDimensions = "la imagen supera el máximo de 8000 × 8000 píxeles"
	msgUploadDuplicate  = "esta imagen ya se subió"
	msgExtractionQuota  = "se alcanzó el tope diario de extracciones; intenta mañana"
)

// Enqueuer adds jobs inside the caller's transaction (a *jobs.Client).
type Enqueuer interface {
	EnqueueExtract(ctx context.Context, tx pgx.Tx, uploadID int64) error
	EnqueuePublish(ctx context.Context, tx pgx.Tx, uploadID, adminID int64) error
}

// imageKind is one accepted image type: what http.DetectContentType says,
// what image.DecodeConfig must agree with, and the extension it is saved with.
type imageKind struct {
	contentType, format, ext string
}

var acceptedImages = map[string]imageKind{
	"image/png":  {contentType: "image/png", format: "png", ext: ".png"},
	"image/jpeg": {contentType: "image/jpeg", format: "jpeg", ext: ".jpg"},
	"image/webp": {contentType: "image/webp", format: "webp", ext: ".webp"},
}

// uploadsAPI receives the weekly images under /api/admin/uploads.
type uploadsAPI struct {
	st      *store.Store
	jobs    Enqueuer
	storage *os.Root
	perHour *limiter
	now     func() time.Time
	logger  *slog.Logger
}

func (u *uploadsAPI) routes(r chi.Router) {
	r.Post("/uploads", u.create)
	r.Get("/uploads", u.list)
	r.Get("/uploads/{id}", u.get)
	r.Get("/uploads/{id}/image", u.image)
	r.Put("/uploads/{id}/cells", u.putCells)
	r.Put("/uploads/{id}/rows", u.putRows)
	r.Put("/uploads/{id}/week", u.putWeek)
	r.Post("/uploads/{id}/publish", u.publish)
}

type uploadJSON struct {
	ID          int64     `json:"id"`
	Source      string    `json:"source"`
	UploadedBy  *int64    `json:"uploaded_by"`
	UploadedAt  time.Time `json:"uploaded_at"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	SHA256      string    `json:"sha256"`
	WeekStart   string    `json:"week_start"`
	WeekEnd     string    `json:"week_end"`
	Status      string    `json:"status"`
	Error       string    `json:"error"`
}

// uploadResponse leaves out the file path: where the original lives on the
// server is none of the client's business.
func uploadResponse(x store.Upload) uploadJSON {
	return uploadJSON{
		ID: x.ID, Source: x.Source, UploadedBy: x.UploadedBy, UploadedAt: x.UploadedAt,
		ContentType: x.ContentType, SizeBytes: x.SizeBytes, Width: x.Width, Height: x.Height,
		SHA256: hex.EncodeToString(x.SHA256), WeekStart: x.WeekStart.Format(time.DateOnly),
		WeekEnd: x.WeekStart.AddDate(0, 0, 6).Format(time.DateOnly), Status: x.Status, Error: x.Error,
	}
}

type duplicateJSON struct {
	Error string `json:"error"`
	ID    int64  `json:"id"`
}

// create validates the image by its content, saves it under a generated name
// in STORAGE_DIR, computes its week and enqueues its extraction.
func (u *uploadsAPI) create(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess, _ := sessionFrom(r)
	if ok, retry := u.perHour.allow(strconv.FormatInt(sess.SubjectID, 10)); !ok {
		tooManyRequests(w, retry)
		return
	}
	data, ok := readUploadFile(w, r)
	if !ok {
		return
	}
	kind, cfg, status, msg := checkImage(data)
	if status != 0 {
		u.logger.InfoContext(ctx, "upload rejected", "status", status, "size", len(data))
		writeError(w, status, msg)
		return
	}
	sum := sha256.Sum256(data)
	if u.answerDuplicate(w, r, sum[:]) {
		return
	}

	rules, err := u.st.LoadRules(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	loc, err := rules.Location()
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	now := u.now()
	week, err := schedule.WeekFor(now, rules)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	y, m, d := now.In(loc).Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)

	path, err := u.save(data, kind.ext)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	adminID := sess.SubjectID
	up, err := u.st.CreateUpload(ctx, store.Upload{
		Source: "web", UploadedBy: &adminID, UploadedAt: now, FilePath: path,
		ContentType: kind.contentType, SizeBytes: int64(len(data)), Width: cfg.Width, Height: cfg.Height,
		SHA256: sum[:], WeekStart: week.Start,
	}, dayStart, u.jobs.EnqueueExtract)
	if err != nil {
		u.remove(ctx, path)
		switch {
		case errors.Is(err, store.ErrQuotaExceeded):
			limitReached(w, dayStart.AddDate(0, 0, 1).Sub(now), msgExtractionQuota)
		case errors.Is(err, store.ErrDuplicate) && u.answerDuplicate(w, r, sum[:]):
		default:
			writeInternalError(w, r, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, uploadResponse(up))
}

// answerDuplicate answers 409 with the id of the existing upload of the same
// image, if there is one, and reports whether it did.
func (u *uploadsAPI) answerDuplicate(w http.ResponseWriter, r *http.Request, sum []byte) bool {
	prev, err := u.st.UploadBySHA256(r.Context(), sum)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return false
	case err != nil:
		writeInternalError(w, r, err)
		return true
	}
	writeJSON(w, http.StatusConflict, duplicateJSON{Error: msgUploadDuplicate, ID: prev.ID})
	return true
}

// readUploadFile reads the only part, "file", of a multipart body of at most
// MaxUploadBytes. On failure it has already answered 400 or 413.
func readUploadFile(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadBytes+multipartSlack)
	mr, err := r.MultipartReader()
	if err != nil {
		badRequest(w, msgUploadForm)
		return nil, false
	}
	var data []byte
	found := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, uploadReadFailed(w, r, err)
		}
		if part.FormName() != "file" || found {
			_ = part.Close()
			badRequest(w, msgUploadForm)
			return nil, false
		}
		found = true
		data, err = io.ReadAll(io.LimitReader(part, MaxUploadBytes+1))
		_ = part.Close()
		if err != nil {
			return nil, uploadReadFailed(w, r, err)
		}
		if int64(len(data)) > MaxUploadBytes {
			writeError(w, http.StatusRequestEntityTooLarge, msgUploadTooLarge)
			return nil, false
		}
	}
	if len(data) == 0 {
		badRequest(w, msgUploadForm)
		return nil, false
	}
	return data, true
}

// uploadReadFailed answers a broken or oversized body; it always returns false.
func uploadReadFailed(w http.ResponseWriter, r *http.Request, err error) bool {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, msgUploadTooLarge)
		return false
	}
	slog.InfoContext(r.Context(), "invalid multipart body", "path", r.URL.Path, "error", err)
	badRequest(w, msgUploadForm)
	return false
}

// checkImage decides the type by the content, never by the file name or the
// client's Content-Type: the sniffed type must be in the list and the header
// must decode as that same format. image.DecodeConfig reads only the header,
// so the dimensions are checked before anything decodes the pixels. A
// non-zero status is the rejection to answer.
func checkImage(data []byte) (imageKind, image.Config, int, string) {
	kind, ok := acceptedImages[http.DetectContentType(data)]
	if !ok {
		return imageKind{}, image.Config{}, http.StatusUnsupportedMediaType, msgUploadType
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != kind.format || cfg.Width <= 0 || cfg.Height <= 0 {
		return imageKind{}, image.Config{}, http.StatusUnsupportedMediaType, msgUploadType
	}
	if cfg.Width > MaxUploadDimension || cfg.Height > MaxUploadDimension {
		return imageKind{}, image.Config{}, http.StatusRequestEntityTooLarge, msgUploadDimensions
	}
	return kind, cfg, 0, ""
}

// save writes the original under a random name in STORAGE_DIR/uploads and
// returns its path relative to STORAGE_DIR. os.Root keeps every write inside
// that directory.
func (u *uploadsAPI) save(data []byte, ext string) (string, error) {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf) // never fails (crypto/rand)
	name := hex.EncodeToString(buf) + ext
	if err := u.storage.MkdirAll(uploadsDir, 0o700); err != nil {
		return "", err
	}
	diskPath := filepath.Join(uploadsDir, name)
	f, err := u.storage.OpenFile(diskPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = u.storage.Remove(diskPath)
		return "", err
	}
	return uploadsDir + "/" + name, nil
}

// remove deletes a saved original whose upload was not stored.
func (u *uploadsAPI) remove(ctx context.Context, path string) {
	if err := u.storage.Remove(filepath.FromSlash(path)); err != nil {
		u.logger.WarnContext(ctx, "remove orphan upload file", "path", path, "error", err)
	}
}

func (u *uploadsAPI) list(w http.ResponseWriter, r *http.Request) {
	list, err := u.st.RecentUploads(r.Context(), recentUploads)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]uploadJSON, len(list))
	for i, x := range list {
		out[i] = uploadResponse(x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploads": out})
}

func (u *uploadsAPI) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u.writeDetail(w, r, id, http.StatusOK)
}

// image serves the original of an upload to the review page. The type is the
// one validated at upload time and stored with the row; the file is opened
// through os.Root, so the stored path cannot leave STORAGE_DIR.
func (u *uploadsAPI) image(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	up, err := u.st.Upload(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	kind, known := acceptedImages[up.ContentType]
	if !known {
		writeInternalError(w, r, errors.New("upload has an unknown content type"))
		return
	}
	f, err := u.storage.Open(filepath.FromSlash(up.FilePath))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, msgNotFound)
			return
		}
		writeInternalError(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	h.Set("Content-Type", kind.contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Length", strconv.FormatInt(up.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, io.LimitReader(f, up.SizeBytes)); err != nil {
		u.logger.WarnContext(r.Context(), "send upload image", "id", id, "error", err)
	}
}
