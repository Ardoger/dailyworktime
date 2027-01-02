package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Upload statuses (PLAN 4).
const (
	UploadQueued     = "queued"
	UploadExtracting = "extracting"
	UploadReview     = "review"
	UploadPublished  = "published"
	UploadFailed     = "failed"
)

// DefaultMaxExtractionsPerDay is the daily extraction cap until an admin changes it.
const DefaultMaxExtractionsPerDay = 20

// ErrQuotaExceeded is returned when the uploads of the day already reached
// max_extractions_per_day.
var ErrQuotaExceeded = errors.New("daily extraction quota exceeded")

// uploadLockKey serializes CreateUpload (pg_advisory_xact_lock), so two
// concurrent uploads cannot both pass the daily quota check.
const uploadLockKey int64 = 0x64777475706c64

// Upload is one row of uploads. FilePath is relative to STORAGE_DIR.
type Upload struct {
	ID          int64
	Source      string
	UploadedBy  *int64
	UploadedAt  time.Time
	FilePath    string
	ContentType string
	SizeBytes   int64
	Width       int
	Height      int
	SHA256      []byte
	WeekStart   time.Time
	Status      string
	Error       string
	// AutoPublished is set when the extraction queued the publication itself.
	AutoPublished bool
}

const uploadColumns = "id, source, uploaded_by, uploaded_at, file_path, content_type, size_bytes, width, height, sha256, week_start, status, error, auto_published"

func scanUpload(row pgx.Row) (Upload, error) {
	var u Upload
	err := row.Scan(&u.ID, &u.Source, &u.UploadedBy, &u.UploadedAt, &u.FilePath, &u.ContentType, &u.SizeBytes,
		&u.Width, &u.Height, &u.SHA256, &u.WeekStart, &u.Status, &u.Error, &u.AutoPublished)
	return u, err
}

// EnqueueFunc adds a job for the new upload inside the transaction that
// creates it, so an upload never exists without its job, nor a job without
// its upload.
type EnqueueFunc func(ctx context.Context, tx pgx.Tx, uploadID int64) error

// CreateUpload stores u (ID, Status and Error are ignored), enqueues its
// extraction and audits it, all in one transaction. Uploads made since
// dayStart count against max_extractions_per_day: over it, nothing is stored
// and ErrQuotaExceeded is returned. ErrDuplicate means an upload with the
// same SHA-256 that did not fail already exists.
func (s *Store) CreateUpload(ctx context.Context, u Upload, dayStart time.Time, enqueue EnqueueFunc) (Upload, error) {
	var out Upload
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", uploadLockKey); err != nil {
			return fmt.Errorf("lock uploads: %w", err)
		}
		limit, err := maxExtractionsPerDay(ctx, tx)
		if err != nil {
			return err
		}
		var today int64
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM uploads WHERE uploaded_at >= $1", dayStart).Scan(&today); err != nil {
			return fmt.Errorf("count uploads: %w", err)
		}
		if today >= int64(limit) {
			return ErrQuotaExceeded
		}
		out, err = scanUpload(tx.QueryRow(ctx,
			"INSERT INTO uploads (source, uploaded_by, uploaded_at, file_path, content_type, size_bytes, width, height, sha256, week_start) "+
				"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING "+uploadColumns,
			u.Source, u.UploadedBy, u.UploadedAt, u.FilePath, u.ContentType, u.SizeBytes, u.Width, u.Height, u.SHA256,
			u.WeekStart.Format(time.DateOnly)))
		if err != nil {
			return fmt.Errorf("insert upload: %w", err)
		}
		if err := enqueue(ctx, tx, out.ID); err != nil {
			return fmt.Errorf("enqueue extraction: %w", err)
		}
		return insertAudit(ctx, tx, AuditEntry{
			AdminID: u.UploadedBy, Action: "upload.create", Target: target("upload", out.ID),
			Detail: map[string]any{
				"source": out.Source, "sha256": hex.EncodeToString(out.SHA256), "week_start": out.WeekStart.Format(time.DateOnly),
				"content_type": out.ContentType, "size_bytes": out.SizeBytes, "width": out.Width, "height": out.Height,
			},
		})
	})
	if err != nil {
		return Upload{}, mapPgErr(err)
	}
	return out, nil
}

// maxExtractionsPerDay reads the cap; a database seeded before the setting
// existed uses the default.
func maxExtractionsPerDay(ctx context.Context, q queryer) (int, error) {
	var raw json.RawMessage
	err := q.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", keyMaxExtractions).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultMaxExtractionsPerDay, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read setting %s: %w", keyMaxExtractions, err)
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("setting %s: %w", keyMaxExtractions, err)
	}
	return n, nil
}

// Upload returns one upload.
func (s *Store) Upload(ctx context.Context, id int64) (Upload, error) {
	u, err := scanUpload(s.db.QueryRow(ctx, "SELECT "+uploadColumns+" FROM uploads WHERE id = $1", id))
	return u, notFoundOr(err, "read upload")
}

// UploadBySHA256 returns the upload of that image that did not fail, if any.
func (s *Store) UploadBySHA256(ctx context.Context, sum []byte) (Upload, error) {
	u, err := scanUpload(s.db.QueryRow(ctx,
		"SELECT "+uploadColumns+" FROM uploads WHERE sha256 = $1 AND status <> $2", sum, UploadFailed))
	return u, notFoundOr(err, "read upload by sha256")
}

// RecentUploads returns the newest uploads first, at most limit of them.
func (s *Store) RecentUploads(ctx context.Context, limit int) ([]Upload, error) {
	rows, err := s.db.Query(ctx, "SELECT "+uploadColumns+" FROM uploads ORDER BY uploaded_at DESC, id DESC LIMIT $1", limit)
	if err != nil {
		return nil, fmt.Errorf("list uploads: %w", err)
	}
	defer rows.Close()
	out := []Upload{}
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, fmt.Errorf("list uploads: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// TransitionUpload moves the upload id to status to, with errMsg as its
// error, only if its current status is one of from. ErrNotFound means the
// upload does not exist or is in another status.
func (s *Store) TransitionUpload(ctx context.Context, id int64, from []string, to, errMsg string) error {
	tag, err := s.db.Exec(ctx,
		"UPDATE uploads SET status = $2, error = $3, updated_at = now() WHERE id = $1 AND status = ANY($4)",
		id, to, errMsg, from)
	if err != nil {
		return fmt.Errorf("update upload %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
