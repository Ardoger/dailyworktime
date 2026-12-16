// Package intake receives the weekly schedule images. The web upload and the
// Telegram bot go through the same checks (SEGURIDAD criterion 15): type by
// content, size, dimensions, duplicates and the daily extraction cap.
package intake

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registers JPEG for image.DecodeConfig
	_ "image/png"  // registers PNG for image.DecodeConfig
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "golang.org/x/image/webp" // registers WebP for image.DecodeConfig

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Limits of an uploaded image.
const (
	MaxBytes     int64 = 10 << 20
	MaxDimension       = 8000
)

// Dir is the folder of the originals inside STORAGE_DIR.
const Dir = "uploads"

// Upload sources (uploads.source).
const (
	SourceWeb      = "web"
	SourceTelegram = "telegram"
)

var (
	// ErrTooLarge means the file is over MaxBytes.
	ErrTooLarge = errors.New("image over the size limit")
	// ErrType means the content is not a PNG, JPEG or WebP image.
	ErrType = errors.New("unsupported image type")
	// ErrDimensions means the image is wider or taller than MaxDimension.
	ErrDimensions = errors.New("image over the dimension limit")
)

// DuplicateError means the same image was already uploaded as upload ID.
type DuplicateError struct{ ID int64 }

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("image already uploaded as upload %d", e.ID)
}

// QuotaError means the daily extraction cap is reached until Retry passes.
type QuotaError struct{ Retry time.Duration }

func (e *QuotaError) Error() string { return store.ErrQuotaExceeded.Error() }

func (e *QuotaError) Unwrap() error { return store.ErrQuotaExceeded }

// Kind is one accepted image type: what http.DetectContentType says, what
// image.DecodeConfig must agree with, and the extension it is saved with.
type Kind struct {
	ContentType, Format, Ext string
}

var accepted = map[string]Kind{
	"image/png":  {ContentType: "image/png", Format: "png", Ext: ".png"},
	"image/jpeg": {ContentType: "image/jpeg", Format: "jpeg", Ext: ".jpg"},
	"image/webp": {ContentType: "image/webp", Format: "webp", Ext: ".webp"},
}

// KindOf returns the accepted kind of a stored content type.
func KindOf(contentType string) (Kind, bool) {
	k, ok := accepted[contentType]
	return k, ok
}

// Check decides the type by the content, never by a file name or a declared
// type: the sniffed type must be in the list and the header must decode as
// that same format. image.DecodeConfig reads only the header, so the
// dimensions are checked before anything decodes the pixels.
func Check(data []byte) (Kind, image.Config, error) {
	if int64(len(data)) > MaxBytes {
		return Kind{}, image.Config{}, ErrTooLarge
	}
	kind, ok := accepted[http.DetectContentType(data)]
	if !ok {
		return Kind{}, image.Config{}, ErrType
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != kind.Format || cfg.Width <= 0 || cfg.Height <= 0 {
		return Kind{}, image.Config{}, ErrType
	}
	if cfg.Width > MaxDimension || cfg.Height > MaxDimension {
		return Kind{}, image.Config{}, ErrDimensions
	}
	return kind, cfg, nil
}

// Service stores the accepted images and enqueues their extraction.
type Service struct {
	st      *store.Store
	enqueue store.EnqueueFunc
	root    *os.Root
	now     func() time.Time
	logger  *slog.Logger
}

// New builds the service; root is STORAGE_DIR and now nil uses time.Now.
func New(st *store.Store, enqueue store.EnqueueFunc, root *os.Root, now func() time.Time, logger *slog.Logger) *Service {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{st: st, enqueue: enqueue, root: root, now: now, logger: logger}
}

// Create validates data, saves it under a generated name, computes its week
// and stores the upload with its extraction job. The errors callers answer
// are ErrTooLarge, ErrType, ErrDimensions, *DuplicateError and *QuotaError.
func (s *Service) Create(ctx context.Context, data []byte, source string, adminID int64) (store.Upload, error) {
	kind, cfg, err := Check(data)
	if err != nil {
		s.logger.InfoContext(ctx, "upload rejected", "source", source, "reason", err, "size", len(data))
		return store.Upload{}, err
	}
	sum := sha256.Sum256(data)
	if err := s.duplicate(ctx, sum[:]); err != nil {
		return store.Upload{}, err
	}

	rules, err := s.st.LoadRules(ctx)
	if err != nil {
		return store.Upload{}, err
	}
	loc, err := rules.Location()
	if err != nil {
		return store.Upload{}, err
	}
	now := s.now()
	week, err := schedule.WeekFor(now, rules)
	if err != nil {
		return store.Upload{}, err
	}
	y, m, d := now.In(loc).Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)

	path, err := s.save(data, kind.Ext)
	if err != nil {
		return store.Upload{}, err
	}
	up, err := s.st.CreateUpload(ctx, store.Upload{
		Source: source, UploadedBy: &adminID, UploadedAt: now, FilePath: path,
		ContentType: kind.ContentType, SizeBytes: int64(len(data)), Width: cfg.Width, Height: cfg.Height,
		SHA256: sum[:], WeekStart: week.Start,
	}, dayStart, s.enqueue)
	if err != nil {
		s.remove(ctx, path)
		switch {
		case errors.Is(err, store.ErrQuotaExceeded):
			return store.Upload{}, &QuotaError{Retry: dayStart.AddDate(0, 0, 1).Sub(now)}
		case errors.Is(err, store.ErrDuplicate):
			if dup := s.duplicate(ctx, sum[:]); dup != nil {
				return store.Upload{}, dup
			}
		}
		return store.Upload{}, err
	}
	return up, nil
}

// duplicate returns a *DuplicateError when an upload of the same image that
// did not fail exists, nil when none does, or the lookup error.
func (s *Service) duplicate(ctx context.Context, sum []byte) error {
	prev, err := s.st.UploadBySHA256(ctx, sum)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	return &DuplicateError{ID: prev.ID}
}

// save writes the original under a random name in STORAGE_DIR/uploads and
// returns its path relative to STORAGE_DIR. os.Root keeps every write inside
// that directory.
func (s *Service) save(data []byte, ext string) (string, error) {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf) // never fails (crypto/rand)
	name := hex.EncodeToString(buf) + ext
	if err := s.root.MkdirAll(Dir, 0o700); err != nil {
		return "", err
	}
	diskPath := filepath.Join(Dir, name)
	f, err := s.root.OpenFile(diskPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = s.root.Remove(diskPath)
		return "", err
	}
	return Dir + "/" + name, nil
}

// remove deletes a saved original whose upload was not stored.
func (s *Service) remove(ctx context.Context, path string) {
	if err := s.root.Remove(filepath.FromSlash(path)); err != nil {
		s.logger.WarnContext(ctx, "remove orphan upload file", "path", path, "error", err)
	}
}
