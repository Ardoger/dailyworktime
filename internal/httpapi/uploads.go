package httpapi

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Upload limits (SEGURIDAD criteria 9 and 15).
const (
	MaxUploadBytes     = intake.MaxBytes
	DefaultUploadLimit = 10
)

const (
	// multipartSlack is the room the multipart framing gets around the file.
	multipartSlack int64 = 64 << 10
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

// uploadsAPI receives the weekly images under /api/admin/uploads.
type uploadsAPI struct {
	st      *store.Store
	jobs    Enqueuer
	intake  *intake.Service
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
	// AutoPublished is true when the extraction published the week by itself.
	AutoPublished bool `json:"auto_published"`
}

// uploadResponse leaves out the file path: where the original lives on the
// server is none of the client's business.
func uploadResponse(x store.Upload) uploadJSON {
	return uploadJSON{
		ID: x.ID, Source: x.Source, UploadedBy: x.UploadedBy, UploadedAt: x.UploadedAt,
		ContentType: x.ContentType, SizeBytes: x.SizeBytes, Width: x.Width, Height: x.Height,
		SHA256: hex.EncodeToString(x.SHA256), WeekStart: x.WeekStart.Format(time.DateOnly),
		WeekEnd: x.WeekStart.AddDate(0, 0, 6).Format(time.DateOnly), Status: x.Status, Error: x.Error,
		AutoPublished: x.AutoPublished,
	}
}

type duplicateJSON struct {
	Error string `json:"error"`
	ID    int64  `json:"id"`
}

// create validates the image by its content, saves it under a generated name
// in STORAGE_DIR, computes its week and enqueues its extraction: the same
// path the Telegram bot takes (intake.Service).
func (u *uploadsAPI) create(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r)
	if ok, retry := u.perHour.allow(strconv.FormatInt(sess.SubjectID, 10)); !ok {
		tooManyRequests(w, retry)
		return
	}
	data, ok := readUploadFile(w, r)
	if !ok {
		return
	}
	up, err := u.intake.Create(r.Context(), data, intake.SourceWeb, sess.SubjectID)
	var dup *intake.DuplicateError
	var quota *intake.QuotaError
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, uploadResponse(up))
	case errors.Is(err, intake.ErrType):
		writeError(w, http.StatusUnsupportedMediaType, msgUploadType)
	case errors.Is(err, intake.ErrDimensions):
		writeError(w, http.StatusRequestEntityTooLarge, msgUploadDimensions)
	case errors.Is(err, intake.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, msgUploadTooLarge)
	case errors.As(err, &dup):
		writeJSON(w, http.StatusConflict, duplicateJSON{Error: msgUploadDuplicate, ID: dup.ID})
	case errors.As(err, &quota):
		limitReached(w, quota.Retry, msgExtractionQuota)
	default:
		writeInternalError(w, r, err)
	}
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
			return nil, uploadReadFailed(w, r, err, msgUploadForm)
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
			return nil, uploadReadFailed(w, r, err, msgUploadForm)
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

// uploadReadFailed answers an oversized body or, with formMsg, a broken one;
// it always returns false.
func uploadReadFailed(w http.ResponseWriter, r *http.Request, err error, formMsg string) bool {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, msgUploadTooLarge)
		return false
	}
	slog.InfoContext(r.Context(), "invalid multipart body", "path", r.URL.Path, "error", err)
	badRequest(w, formMsg)
	return false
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
	kind, known := intake.KindOf(up.ContentType)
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
	h.Set("Content-Type", kind.ContentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Length", strconv.FormatInt(up.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, io.LimitReader(f, up.SizeBytes)); err != nil {
		u.logger.WarnContext(r.Context(), "send upload image", "id", id, "error", err)
	}
}
