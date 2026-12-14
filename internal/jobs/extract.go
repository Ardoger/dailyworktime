package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/Ardoger/dailyworktime/internal/store"
)

// extractAttempts bounds the retries of an extraction: each one may cost a
// vision call.
const extractAttempts = 3

// msgExtractFailed is what the admin sees when an extraction gives up; the
// cause stays in the server log.
const msgExtractFailed = "no se pudo procesar la imagen; vuelve a subirla o revisa el registro del servidor"

const failTimeout = 10 * time.Second

// uploadStore is the part of the store the extract worker needs.
type uploadStore interface {
	TransitionUpload(ctx context.Context, id int64, from []string, to, errMsg string) error
}

// ExtractArgs is the extract job of one upload.
type ExtractArgs struct {
	UploadID int64 `json:"upload_id"`
}

// Kind names the job in river_job.
func (ExtractArgs) Kind() string { return "extract" }

// InsertOpts sets the attempts of every extract job.
func (ExtractArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: extractAttempts}
}

type extractWorker struct {
	river.WorkerDefaults[ExtractArgs]
	store  uploadStore
	logger *slog.Logger
}

// Work moves the upload from queued to extracting, extracts it and leaves it
// in review. When the last attempt fails, the upload is marked failed with a
// generic message.
func (w *extractWorker) Work(ctx context.Context, job *river.Job[ExtractArgs]) error {
	id := job.Args.UploadID
	err := w.store.TransitionUpload(ctx, id, []string{store.UploadQueued, store.UploadExtracting}, store.UploadExtracting, "")
	if errors.Is(err, store.ErrNotFound) {
		// Deleted, or already past extraction (a retry after success).
		w.logger.WarnContext(ctx, "extract: upload is gone or not waiting", "upload_id", id)
		return nil
	}
	if err == nil {
		err = w.extract(ctx, id)
	}
	if err == nil {
		err = w.store.TransitionUpload(ctx, id, []string{store.UploadExtracting}, store.UploadReview, "")
	}
	if err != nil && job.Attempt >= job.MaxAttempts {
		w.fail(ctx, id, err)
	}
	return err
}

// extract reads the schedule out of the image.
//
// TODO(F2 step 4): open the original under STORAGE_DIR, detect the grid and
// the cell colors, read the text with Claude, merge both, store upload_rows
// and upload_cells and build the draft. Until then the upload goes straight
// to review with nothing extracted.
func (w *extractWorker) extract(_ context.Context, _ int64) error {
	return nil
}

// fail marks the upload failed after its last attempt. It uses its own
// deadline: the job's context may be the one that expired.
func (w *extractWorker) fail(ctx context.Context, id int64, cause error) {
	w.logger.ErrorContext(ctx, "extract: giving up", "upload_id", id, "error", cause)
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failTimeout)
	defer cancel()
	from := []string{store.UploadQueued, store.UploadExtracting}
	if err := w.store.TransitionUpload(fctx, id, from, store.UploadFailed, msgExtractFailed); err != nil {
		w.logger.ErrorContext(ctx, "extract: mark upload failed", "upload_id", id, "error", err)
	}
}
