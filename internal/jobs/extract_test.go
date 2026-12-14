package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Ardoger/dailyworktime/internal/store"
)

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// fakeUploads records the transitions and can fail the one into a status.
type fakeUploads struct {
	steps  []string
	failTo string
	gone   bool
	msg    string
}

func (f *fakeUploads) TransitionUpload(_ context.Context, _ int64, from []string, to, errMsg string) error {
	if f.gone {
		return store.ErrNotFound
	}
	f.steps = append(f.steps, strings.Join(from, "|")+">"+to)
	if to == f.failTo {
		return errors.New("boom")
	}
	if to == store.UploadFailed {
		f.msg = errMsg
	}
	return nil
}

func extractJob(attempt int) *river.Job[ExtractArgs] {
	return &river.Job[ExtractArgs]{
		JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: extractAttempts},
		Args:   ExtractArgs{UploadID: 7},
	}
}

func TestExtractWorker(t *testing.T) {
	ctx := context.Background()

	t.Run("queued to extracting to review", func(t *testing.T) {
		f := &fakeUploads{}
		w := &extractWorker{store: f, logger: quietLogger}
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Fatal(err)
		}
		want := []string{"queued|extracting>extracting", "extracting>review"}
		if !slices.Equal(f.steps, want) {
			t.Errorf("steps = %v, want %v", f.steps, want)
		}
	})

	t.Run("missing upload completes the job", func(t *testing.T) {
		w := &extractWorker{store: &fakeUploads{gone: true}, logger: quietLogger}
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Errorf("Work = %v, want nil", err)
		}
	})

	t.Run("an early failure is retried without marking failed", func(t *testing.T) {
		f := &fakeUploads{failTo: store.UploadReview}
		w := &extractWorker{store: f, logger: quietLogger}
		if err := w.Work(ctx, extractJob(1)); err == nil {
			t.Fatal("Work succeeded")
		}
		if slices.ContainsFunc(f.steps, func(s string) bool { return strings.HasSuffix(s, ">failed") }) {
			t.Errorf("marked failed before the last attempt: %v", f.steps)
		}
	})

	t.Run("the last failure marks failed with a generic message", func(t *testing.T) {
		f := &fakeUploads{failTo: store.UploadReview}
		w := &extractWorker{store: f, logger: quietLogger}
		if err := w.Work(ctx, extractJob(extractAttempts)); err == nil {
			t.Fatal("Work succeeded")
		}
		if last := f.steps[len(f.steps)-1]; last != "queued|extracting>failed" {
			t.Errorf("last step = %q", last)
		}
		if f.msg != msgExtractFailed || strings.Contains(f.msg, "boom") {
			t.Errorf("stored error = %q", f.msg)
		}
	})
}

func TestExtractArgs(t *testing.T) {
	if k := (ExtractArgs{}).Kind(); k != "extract" {
		t.Errorf("kind = %q", k)
	}
	if n := (ExtractArgs{}).InsertOpts().MaxAttempts; n != extractAttempts {
		t.Errorf("max attempts = %d", n)
	}
}
