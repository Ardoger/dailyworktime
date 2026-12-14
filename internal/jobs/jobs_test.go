package jobs_test

import (
	"context"
	"crypto/sha256"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/jobs"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

// TestExtractJobRunsOnRiver enqueues an extraction with the upload, starts
// River on the test schema and waits for the worker to leave the upload in
// review.
func TestExtractJobRunsOnRiver(t *testing.T) {
	pool := storetest.Pool(t)
	st := store.New(pool)
	ctx := context.Background()
	q, err := jobs.New(pool, jobs.Config{Store: st, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256([]byte("river"))
	now := time.Now()
	up, err := st.CreateUpload(ctx, store.Upload{
		Source: "web", UploadedAt: now, FilePath: "uploads/0123456789abcdef0123456789abcdef.png",
		ContentType: "image/png", SizeBytes: 10, Width: 2, Height: 2, SHA256: sum[:],
		WeekStart: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
	}, now.Add(-time.Hour), q.EnqueueExtract)
	if err != nil {
		t.Fatal(err)
	}
	if up.Status != store.UploadQueued {
		t.Fatalf("status = %q, want queued", up.Status)
	}

	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := q.Stop(stopCtx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})

	deadline := time.Now().Add(30 * time.Second)
	for {
		got, err := st.Upload(ctx, up.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == store.UploadReview {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("upload still %q after 30s", got.Status)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
