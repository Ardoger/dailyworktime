package jobs

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

// autoPublishRun extracts a one-employee schedule (German, zone 1) read as res
// and returns what the worker queued.
func autoPublishRun(t *testing.T, auto bool, res *vision.Result) (*fakeUploads, [][2]int64) {
	t.Helper()
	return autoPublishRunOn(t, auto, fakeExtractor{grid: cleanGrid(extract.RowZone, extract.RowEmployee)}, res)
}

// cleanGrid is a grid that read every cell with full confidence: a header and
// one row per kind given. Employee cells have text, as oneEmployee reads "D";
// the row of an inactive zone's person (no text) is the only other case.
func cleanGrid(kinds ...extract.RowKind) *extract.Grid {
	g := &extract.Grid{Columns: make([]int, extract.Days+2), Rows: []extract.Row{{Kind: extract.RowHeader}}}
	for i, k := range kinds {
		r := extract.Row{Kind: k}
		for d := range r.Days {
			r.Days[d].Confidence = 1
			r.Days[d].HasText = k == extract.RowEmployee && i < 2
		}
		g.Rows = append(g.Rows, r)
	}
	return g
}

func autoPublishRunOn(t *testing.T, auto bool, ext fakeExtractor, res *vision.Result) (*fakeUploads, [][2]int64) {
	t.Helper()
	f := &fakeUploads{settings: store.Settings{AutoPublish: auto}}
	var jobs [][2]int64
	w := &extractWorker{
		store: f, originals: fakeFiles{testFile: tinyPNG(t)}, extractor: ext,
		reader: fakeReader{res: res}, logger: quietLogger,
		enqueuePublish: func(_ context.Context, _ pgx.Tx, uploadID, adminID int64) error {
			jobs = append(jobs, [2]int64{uploadID, adminID})
			return nil
		},
	}
	if err := w.Work(context.Background(), extractJob(1)); err != nil {
		t.Fatal(err)
	}
	if f.completed == nil {
		t.Fatal("the extraction was not stored")
	}
	return f, jobs
}

func oneEmployee(t *testing.T, mutate func(*vision.Row)) *vision.Result {
	t.Helper()
	res := &vision.Result{Days: recorded(t).Days, Rows: []vision.Row{
		{Kind: vision.KindZone, Name: "Zona 2", Cells: make([]string, 7)},
		{Kind: vision.KindEmployee, Name: "German", Cells: []string{"D", "D", "D", "D", "D", "D", "D"}},
	}}
	if mutate != nil {
		mutate(&res.Rows[1])
	}
	return res
}

func TestExtractAutoPublish(t *testing.T) {
	low := 0.2
	tests := []struct {
		name   string
		auto   bool
		mutate func(*vision.Row)
		want   bool
	}{
		{name: "clean upload is published", auto: true, want: true},
		{name: "setting off stays in review", auto: false},
		{name: "unknown employee has a proposal", auto: true, mutate: func(r *vision.Row) { r.Name = "Nadie Conocido" }},
		{name: "doubtful name", auto: true, mutate: func(r *vision.Row) { r.NameConfidence = &low }},
		{name: "low confidence cell", auto: true, mutate: func(r *vision.Row) { r.CellConfidence = []float64{1, 1, low, 1, 1, 1, 1} }},
		{name: "unreadable cell", auto: true, mutate: func(r *vision.Row) { r.Cells[3] = "???" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, jobs := autoPublishRun(t, tc.auto, oneEmployee(t, tc.mutate))
			if got := len(jobs) == 1; got != tc.want || len(f.queued) != len(jobs) {
				t.Fatalf("queued jobs = %v (store %v), want published = %v", jobs, f.queued, tc.want)
			}
			if tc.want && (jobs[0] != [2]int64{7, 3} || f.queuedBy == nil || *f.queuedBy != 3) {
				t.Errorf("job = %v by %v, want upload 7 by the uploader 3", jobs[0], f.queuedBy)
			}
		})
	}

	t.Run("no grid stays in review and queues nothing", func(t *testing.T) {
		f, jobs := autoPublishRunOn(t, true, fakeExtractor{err: extract.ErrNoTable}, oneEmployee(t, nil))
		if len(jobs) != 0 || len(f.queued) != 0 {
			t.Errorf("queued jobs = %v (store %v), want none without a grid", jobs, f.queued)
		}
	})

	t.Run("rows of an inactive zone do not stop it", func(t *testing.T) {
		res := oneEmployee(t, nil)
		res.Rows = append(res.Rows,
			vision.Row{Kind: vision.KindZone, Name: "Zona Vieja", Cells: make([]string, 7)},
			vision.Row{Kind: vision.KindEmployee, Name: "Fulano", Cells: make([]string, 7), NameConfidence: &low})
		f := &fakeUploads{settings: store.Settings{AutoPublish: true}, inactiveZone: true}
		var n int
		w := &extractWorker{
			store: f, originals: fakeFiles{testFile: tinyPNG(t)},
			extractor: fakeExtractor{grid: cleanGrid(extract.RowZone, extract.RowEmployee, extract.RowZone, extract.RowEmployee)},
			reader:    fakeReader{res: res}, logger: quietLogger,
			enqueuePublish: func(context.Context, pgx.Tx, int64, int64) error { n++; return nil },
		}
		if err := w.Work(context.Background(), extractJob(1)); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("publish jobs = %d, want 1: the inactive zone's rows are ignored", n)
		}
	})
}
