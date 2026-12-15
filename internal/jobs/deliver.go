package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Ardoger/dailyworktime/internal/store"
)

const (
	// deliverAttempts bounds the tries of one delivery (River backs off
	// between them).
	deliverAttempts = 5

	maxDeliveryError = 200

	reasonNoLink    = "sin vínculo de Telegram aprobado"
	reasonNoPage    = "la persona ya no está en el horario publicado"
	reasonSameBytes = "la persona ya recibió esta misma imagen"
	reasonNoImage   = "no se pudo preparar la imagen"
	reasonSendError = "falló el envío"

	deliverCaption = "Tu horario de la semana del %s al %s"
)

// Sender sends a picture to a Telegram chat (the API client of the bot).
type Sender interface {
	SendPhoto(ctx context.Context, chatID int64, fileName string, data io.Reader, caption string) error
}

// deliverStore is the part of the store the deliver worker needs.
type deliverStore interface {
	ClaimDelivery(ctx context.Context, scheduleID, employeeID int64, channel string) (store.Delivery, error)
	FinishDelivery(ctx context.Context, id int64, status, contentHash, errText string, now time.Time) error
	ApprovedTelegramChats(ctx context.Context, employeeIDs []int64) (map[int64]int64, error)
	LastSentHash(ctx context.Context, week time.Time, employeeID int64, channel string) (string, error)
	Render(ctx context.Context, week time.Time, employeeID int64) (store.Render, error)
	QueueDeliveries(ctx context.Context, scheduleID int64, employeeIDs []int64, channel string) error
}

// DeliverArgs is the delivery job of one version to one person on Telegram.
type DeliverArgs struct {
	ScheduleID int64  `json:"schedule_id"`
	WeekStart  string `json:"week_start"`
	EmployeeID int64  `json:"employee_id"`
}

// Kind names the job in river_job.
func (DeliverArgs) Kind() string { return "deliver" }

// InsertOpts keeps one live job per version and person; the delivery row is
// what makes a repeated job harmless once the version was sent.
func (DeliverArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: deliverAttempts,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
				rivertype.JobStateRunning, rivertype.JobStateScheduled,
			},
		},
	}
}

type deliverWorker struct {
	river.WorkerDefaults[DeliverArgs]
	store    deliverStore
	renderer Renderer
	sender   Sender
	now      func() time.Time
	logger   *slog.Logger
}

// Work sends the person's PNG of the version. Each outcome is saved on the
// delivery row: a failure is recorded and returned so River retries it; a
// person without an approved link, no longer in the week or who already got
// this very image is skipped, not retried.
func (w *deliverWorker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	a := job.Args
	week, err := time.Parse(time.DateOnly, a.WeekStart)
	if err != nil {
		return river.JobCancel(fmt.Errorf("deliver: bad week %q", a.WeekStart))
	}
	d, err := w.store.ClaimDelivery(ctx, a.ScheduleID, a.EmployeeID, store.ChannelTelegram)
	if errors.Is(err, store.ErrNotFound) {
		return nil // already sent or skipped (or never queued): nothing to do
	}
	if err != nil {
		return err
	}
	log := w.logger.With("schedule_id", a.ScheduleID, "employee_id", a.EmployeeID, "attempt", d.Attempts)

	chats, err := w.store.ApprovedTelegramChats(ctx, []int64{a.EmployeeID})
	if err != nil {
		return err
	}
	chat, linked := chats[a.EmployeeID]
	if !linked {
		log.InfoContext(ctx, "deliver: no approved link")
		return w.finish(ctx, d.ID, store.DeliverySkipped, "", reasonNoLink)
	}

	name, err := w.renderer.EnsureEmployee(ctx, week, a.EmployeeID)
	if errors.Is(err, store.ErrNotFound) {
		return w.finish(ctx, d.ID, store.DeliverySkipped, "", reasonNoPage)
	}
	if err != nil {
		log.WarnContext(ctx, "deliver: render failed", "error", err)
		return w.fail(ctx, d.ID, reasonNoImage, err)
	}
	rec, err := w.store.Render(ctx, week, a.EmployeeID)
	if err != nil {
		return w.fail(ctx, d.ID, reasonNoImage, err)
	}
	last, err := w.store.LastSentHash(ctx, week, a.EmployeeID, store.ChannelTelegram)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err == nil && last == rec.ContentHash {
		return w.finish(ctx, d.ID, store.DeliverySkipped, rec.ContentHash, reasonSameBytes)
	}

	f, err := w.renderer.Open(name)
	if err != nil {
		return w.fail(ctx, d.ID, reasonNoImage, err)
	}
	defer func() { _ = f.Close() }()
	caption := fmt.Sprintf(deliverCaption, week.Format("02/01/2006"), week.AddDate(0, 0, 6).Format("02/01/2006"))
	if err := w.sender.SendPhoto(ctx, chat, "horario-"+a.WeekStart+".png", f, caption); err != nil {
		log.WarnContext(ctx, "deliver: send failed", "error", err)
		return w.fail(ctx, d.ID, reasonSendError, err)
	}
	log.InfoContext(ctx, "deliver: sent")
	return w.finish(ctx, d.ID, store.DeliverySent, rec.ContentHash, "")
}

func (w *deliverWorker) finish(ctx context.Context, id int64, status, hash, reason string) error {
	// A shutdown cancels ctx; the outcome of what already happened is still saved.
	return w.store.FinishDelivery(context.WithoutCancel(ctx), id, status, hash, reason, w.now())
}

// fail records a failed attempt and returns the cause so River retries.
func (w *deliverWorker) fail(ctx context.Context, id int64, reason string, cause error) error {
	text := reason + ": " + scrub(cause)
	if ferr := w.finish(ctx, id, store.DeliveryFailed, "", text); ferr != nil {
		w.logger.ErrorContext(ctx, "deliver: save failure", "delivery_id", id, "error", ferr)
	}
	return cause
}

// secretLike matches what looks like a bot token (digits, colon, a long
// token) so it never reaches the delivery table, whatever the error says.
var secretLike = regexp.MustCompile(`\d{6,}:[A-Za-z0-9_-]{20,}`)

// scrub is the text of err for the delivery row: no secrets, short.
func scrub(err error) string {
	s := secretLike.ReplaceAllString(err.Error(), "[redacted]")
	if r := []rune(s); len(r) > maxDeliveryError {
		s = string(r[:maxDeliveryError])
	}
	return s
}

// enqueueDeliveries queues the notice of a published version for the people
// that changed and have an approved Telegram link, and the job of each one.
// Re-running it (a retried publish job) finds the rows and jobs there.
func enqueueDeliveries(ctx context.Context, st deliverStore, saved store.Schedule) error {
	if len(saved.ChangedEmployeeIDs) == 0 {
		return nil
	}
	chats, err := st.ApprovedTelegramChats(ctx, saved.ChangedEmployeeIDs)
	if err != nil {
		return fmt.Errorf("deliver: read links: %w", err)
	}
	var ids []int64
	for _, id := range saved.ChangedEmployeeIDs {
		if _, ok := chats[id]; ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	client, err := river.ClientFromContextSafely[pgx.Tx](ctx)
	if err != nil {
		return fmt.Errorf("deliver jobs: %w", err)
	}
	if err := st.QueueDeliveries(ctx, saved.ID, ids, store.ChannelTelegram); err != nil {
		return err
	}
	week := saved.WeekStart.Format(time.DateOnly)
	params := make([]river.InsertManyParams, len(ids))
	for i, id := range ids {
		params[i] = river.InsertManyParams{Args: DeliverArgs{ScheduleID: saved.ID, WeekStart: week, EmployeeID: id}}
	}
	if _, err := client.InsertMany(ctx, params); err != nil {
		return fmt.Errorf("insert deliver jobs: %w", err)
	}
	return nil
}
