// Package jobs runs the slow tasks (extraction, publication and rendering;
// delivery later) on River, a job queue stored in Postgres. River's tables are created
// by store.Migrate with the migrations role; the server only reads and writes
// them. River UI is not part of the binary.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/mail"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

const (
	defaultWorkers    = 2
	defaultJobTimeout = 5 * time.Minute
	cancelTimeout     = 5 * time.Second
)

// Config are the collaborators of the workers.
type Config struct {
	// Store moves each upload through its statuses and saves the published
	// schedules (a *store.Store).
	Store jobStore
	// Originals reads the uploaded images (an *os.Root on STORAGE_DIR).
	Originals Originals
	// Extractor finds the grid and colors; nil uses extract.GridExtractor.
	Extractor extract.Extractor
	// Reader reads the text: the local OCR (ocr.Reader, which reads on the
	// grid) or Claude. nil leaves the text for the admin to capture in the
	// review.
	Reader vision.Reader
	// AfterPublish runs once a version is published; nil does nothing yet
	// (rendering and deliveries plug in here).
	AfterPublish AfterPublish
	// Renderer renders the PNG of each person after a publication; nil
	// queues no render jobs.
	Renderer Renderer
	// Sender sends each changed person their PNG on Telegram after a
	// publication; nil queues no deliveries (the bot is off). It needs
	// Renderer.
	Sender Sender
	// Mailer mails each changed person who has an address and consent after
	// a publication; nil queues no e-mails (SMTP_HOST is unset). It needs
	// Renderer.
	Mailer mail.Sender
	// Now is the clock of the deliveries; nil uses time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// jobStore is what the workers of all the jobs need from the store.
type jobStore interface {
	uploadStore
	publishStore
	deliverStore
}

// Client enqueues jobs and, once started, works them.
type Client struct {
	river *river.Client[pgx.Tx]
}

// New builds the client without starting it: an unstarted client only
// inserts jobs.
func New(pool *pgxpool.Pool, cfg Config) (*Client, error) {
	if cfg.Store == nil {
		return nil, errors.New("jobs: Store is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Extractor == nil {
		cfg.Extractor = extract.GridExtractor{}
	}
	workers := river.NewWorkers()
	// The extract worker enqueues publications through the client built below.
	client := &Client{}
	river.AddWorker(workers, &extractWorker{
		store: cfg.Store, originals: cfg.Originals, extractor: cfg.Extractor, reader: cfg.Reader, logger: cfg.Logger,
		enqueuePublish: client.EnqueuePublish,
	})

	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	var channels []string
	if cfg.Renderer != nil && cfg.Sender != nil {
		channels = append(channels, store.ChannelTelegram)
	}
	if cfg.Renderer != nil && cfg.Mailer != nil {
		channels = append(channels, store.ChannelEmail)
	}
	river.AddWorker(workers, &publishWorker{
		store: cfg.Store, after: cfg.AfterPublish, renders: cfg.Renderer != nil, channels: channels, dstore: cfg.Store,
		logger: cfg.Logger,
	})
	if cfg.Renderer != nil {
		river.AddWorker(workers, &renderWorker{renderer: cfg.Renderer, logger: cfg.Logger})
	}
	if len(channels) > 0 {
		river.AddWorker(workers, &deliverWorker{
			store: cfg.Store, renderer: cfg.Renderer, sender: cfg.Sender, mailer: cfg.Mailer, now: cfg.Now, logger: cfg.Logger,
		})
	}

	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues:     map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: defaultWorkers}},
		Workers:    workers,
		Logger:     cfg.Logger,
		JobTimeout: defaultJobTimeout,
		// Must exceed the job timeout, or River would hand a running job to
		// another worker.
		RescueStuckJobsAfter: defaultJobTimeout + 5*time.Minute,
	})
	if err != nil {
		return nil, fmt.Errorf("river client: %w", err)
	}
	client.river = rc
	return client, nil
}

// EnqueuePublish adds the publish job of an upload inside tx; adminID is who
// asked for it.
func (c *Client) EnqueuePublish(ctx context.Context, tx pgx.Tx, uploadID, adminID int64) error {
	if _, err := c.river.InsertTx(ctx, tx, PublishArgs{UploadID: uploadID, AdminID: adminID}, nil); err != nil {
		return fmt.Errorf("insert publish job: %w", err)
	}
	return nil
}

// Start begins working jobs. Cancelling ctx is a hard stop: use Stop.
func (c *Client) Start(ctx context.Context) error {
	if err := c.river.Start(ctx); err != nil {
		return fmt.Errorf("start job queue: %w", err)
	}
	return nil
}

// Stop stops fetching jobs and waits for the running ones until ctx ends;
// then it cancels them, and River retries them on the next start.
func (c *Client) Stop(ctx context.Context) error {
	err := c.river.Stop(ctx)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelTimeout)
		defer cancel()
		err = c.river.StopAndCancel(cctx)
	}
	if err != nil {
		return fmt.Errorf("stop job queue: %w", err)
	}
	return nil
}

// EnqueueExtract adds the extract job of an upload inside tx (see
// store.EnqueueFunc).
func (c *Client) EnqueueExtract(ctx context.Context, tx pgx.Tx, uploadID int64) error {
	if _, err := c.river.InsertTx(ctx, tx, ExtractArgs{UploadID: uploadID}, nil); err != nil {
		return fmt.Errorf("insert extract job: %w", err)
	}
	return nil
}
