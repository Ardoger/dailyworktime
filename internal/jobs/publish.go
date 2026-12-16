package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/workflow"
)

// publishAttempts bounds the retries of a publication.
const publishAttempts = 3

// publishStore is the part of the store the publish worker needs.
type publishStore interface {
	workflow.CatalogSource
	Upload(ctx context.Context, id int64) (store.Upload, error)
	UploadExtraction(ctx context.Context, id int64) (store.Extraction, error)
	LoadRules(ctx context.Context) (schedule.Rules, error)
	SaveSchedule(ctx context.Context, in store.NewSchedule) (store.Schedule, error)
}

// AfterPublish is the hook that runs once a version is published and saved.
// The rendering of the images (F3) and the deliveries (F5, F6) plug in here:
// the schedule says which employees changed since the previous published
// version of the week (ChangedEmployeeIDs), the ones to notify. Its failure
// is logged and does not undo the publication.
type AfterPublish func(ctx context.Context, published store.Schedule) error

// PublishArgs is the publish job of one upload. AdminID is who asked for it.
type PublishArgs struct {
	UploadID int64 `json:"upload_id"`
	AdminID  int64 `json:"admin_id"`
}

// Kind names the job in river_job.
func (PublishArgs) Kind() string { return "publish" }

// InsertOpts sets the attempts and lets only one publish of the same upload
// and admin wait or run at a time, so a double click does not publish twice.
// Finished jobs do not count: republishing the same upload is allowed.
func (PublishArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: publishAttempts,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
				rivertype.JobStateRunning, rivertype.JobStateScheduled,
			},
		},
	}
}

type publishWorker struct {
	river.WorkerDefaults[PublishArgs]
	store publishStore
	after AfterPublish
	// renders queues the image of each person once published.
	renders bool
	// channels are the delivery channels that are on; each changed person
	// who can be reached there gets a notice.
	channels []string
	dstore   deliverStore
	logger   *slog.Logger
}

// Work builds the version of the upload's week with the current rules and
// saves it as the next published version. A job that can never succeed (the
// upload is gone, not in review, or has problems the admin must fix first) is
// cancelled, not retried.
func (w *publishWorker) Work(ctx context.Context, job *river.Job[PublishArgs]) error {
	id := job.Args.UploadID
	up, err := w.store.Upload(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		w.logger.WarnContext(ctx, "publish: upload is gone", "upload_id", id)
		return river.JobCancel(err)
	}
	if err != nil {
		return err
	}
	if up.Status != store.UploadReview && up.Status != store.UploadPublished {
		w.logger.WarnContext(ctx, "publish: upload cannot be published", "upload_id", id, "status", up.Status)
		return river.JobCancel(fmt.Errorf("upload %d is %s", id, up.Status))
	}

	rules, err := w.store.LoadRules(ctx)
	if err != nil {
		return err
	}
	cat, err := workflow.LoadCatalog(ctx, w.store)
	if err != nil {
		return err
	}
	ex, err := w.store.UploadExtraction(ctx, id)
	if err != nil {
		return err
	}
	ns, problems, err := workflow.Build(up.WeekStart, &up.ID, ex, cat, rules)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		w.logger.WarnContext(ctx, "publish: upload has problems", "upload_id", id, "problems", len(problems), "first", problems[0])
		return river.JobCancel(fmt.Errorf("upload %d has %d problems", id, len(problems)))
	}

	jobID := job.ID
	ns.Publish, ns.JobID = true, &jobID
	if job.Args.AdminID > 0 {
		admin := job.Args.AdminID
		ns.AdminID = &admin
	}
	saved, err := w.store.SaveSchedule(ctx, ns)
	if errors.Is(err, store.ErrNotFound) {
		w.logger.WarnContext(ctx, "publish: upload changed while publishing", "upload_id", id)
		return river.JobCancel(err)
	}
	if err != nil {
		return err
	}
	w.logger.InfoContext(ctx, "publish: schedule published", "upload_id", id, "week", saved.WeekStart.Format("2006-01-02"),
		"version", saved.Version, "changed_employees", len(saved.ChangedEmployeeIDs))

	if w.renders {
		// Returning the error retries the job: saving again finds the version
		// this job already saved and only the queueing runs again.
		if err := enqueueRenders(ctx, saved.WeekStart, ns.Days); err != nil {
			return err
		}
	}
	if len(w.channels) > 0 {
		// Only who changed since the previous version, and only where they
		// can be reached; a retry finds the delivery rows already there.
		if err := enqueueDeliveries(ctx, w.dstore, saved, w.channels); err != nil {
			return err
		}
	}
	if w.after != nil {
		if err := w.after(ctx, saved); err != nil {
			w.logger.ErrorContext(ctx, "publish: after-publish hook failed", "schedule_id", saved.ID, "error", err)
		}
	}
	return nil
}
