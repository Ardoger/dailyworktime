package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Ardoger/dailyworktime/internal/store"
)

// renderAttempts bounds the retries of one person's image.
const renderAttempts = 5

// Renderer renders, when it changed, the PNG of an employee's published week
// and opens the file (a *render.Service).
type Renderer interface {
	EnsureEmployee(ctx context.Context, week time.Time, employeeID int64) (string, error)
	Open(name string) (*os.File, error)
}

// RenderArgs is the render job of one person's week.
type RenderArgs struct {
	WeekStart  string `json:"week_start"`
	EmployeeID int64  `json:"employee_id"`
}

// Kind names the job in river_job.
func (RenderArgs) Kind() string { return "render" }

// InsertOpts keeps one live render per person and week. River requires the
// running state in a custom ByState; a render that was already running when
// a newer version is published is covered by the deliveries and the download,
// which render on demand.
func (RenderArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: renderAttempts,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
				rivertype.JobStateRunning, rivertype.JobStateScheduled,
			},
		},
	}
}

type renderWorker struct {
	river.WorkerDefaults[RenderArgs]
	renderer Renderer
	logger   *slog.Logger
}

// Work renders the person's image from the newest published version of the
// week. A week no longer published or a person no longer in it has nothing to
// render.
func (w *renderWorker) Work(ctx context.Context, job *river.Job[RenderArgs]) error {
	week, err := time.Parse(time.DateOnly, job.Args.WeekStart)
	if err != nil {
		return river.JobCancel(fmt.Errorf("render: bad week %q", job.Args.WeekStart))
	}
	_, err = w.renderer.EnsureEmployee(ctx, week, job.Args.EmployeeID)
	if errors.Is(err, store.ErrNotFound) {
		w.logger.InfoContext(ctx, "render: nothing to render", "week", job.Args.WeekStart, "employee_id", job.Args.EmployeeID)
		return nil
	}
	return err
}

// renderJobs are the render jobs of everyone in a published version.
func renderJobs(week time.Time, employeeIDs []int64) []river.InsertManyParams {
	out := make([]river.InsertManyParams, len(employeeIDs))
	for i, id := range employeeIDs {
		out[i] = river.InsertManyParams{Args: RenderArgs{WeekStart: week.Format(time.DateOnly), EmployeeID: id}}
	}
	return out
}

// enqueueRenders queues the image of every person of the published version.
// Everyone gets a job, not only who changed: the render itself skips a page
// that is the same, and this also recovers a missing file.
func enqueueRenders(ctx context.Context, week time.Time, days []store.ScheduleDay) error {
	client, err := river.ClientFromContextSafely[pgx.Tx](ctx)
	if err != nil {
		return fmt.Errorf("render jobs: %w", err)
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, d := range days {
		if !seen[d.EmployeeID] {
			seen[d.EmployeeID] = true
			ids = append(ids, d.EmployeeID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := client.InsertMany(ctx, renderJobs(week, ids)); err != nil {
		return fmt.Errorf("insert render jobs: %w", err)
	}
	return nil
}
