package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

const testFile = "uploads/0123456789abcdef0123456789abcdef.png"

// fakeUploads records the transitions and what the extraction stored.
type fakeUploads struct {
	steps     []string
	failTo    string
	gone      bool
	msg       string
	completed *store.Extraction
	failSave  bool
	settings  store.Settings
	queued    []int64
	queuedBy  *int64
	// inactiveZone adds an inactive zone to the catalog.
	inactiveZone bool
}

func (f *fakeUploads) Mutators(context.Context) ([]store.Mutator, error) {
	return nil, nil
}

func (f *fakeUploads) Statuses(context.Context) ([]store.CellStatus, error) {
	return nil, nil
}

func (f *fakeUploads) QueueAutoPublish(ctx context.Context, id int64, adminID *int64, enqueue func(ctx context.Context, tx pgx.Tx) error) error {
	if err := enqueue(ctx, nil); err != nil {
		return err
	}
	f.queued, f.queuedBy = append(f.queued, id), adminID
	return nil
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

func (f *fakeUploads) Upload(_ context.Context, id int64) (store.Upload, error) {
	admin := int64(3)
	return store.Upload{ID: id, FilePath: testFile, Status: store.UploadExtracting, UploadedBy: &admin}, nil
}

func (f *fakeUploads) LoadRules(context.Context) (schedule.Rules, error) {
	return schedule.DefaultRules(), nil
}

func (f *fakeUploads) Settings(context.Context) (store.Settings, error) {
	return f.settings, nil
}

func (f *fakeUploads) Zones(context.Context) ([]store.Zone, error) {
	zones := []store.Zone{{ID: 1, Name: "Zona 2", Active: true}}
	if f.inactiveZone {
		zones = append(zones, store.Zone{ID: 2, Name: "Zona Vieja"})
	}
	return zones, nil
}

func (f *fakeUploads) Employees(context.Context, store.EmployeeFilter) ([]store.Employee, error) {
	return []store.Employee{{ID: 5, ZoneID: 1, DisplayName: "German", Active: true}}, nil
}

func (f *fakeUploads) CompleteExtraction(_ context.Context, _ int64, ex store.Extraction) error {
	if f.failSave {
		return errors.New("boom")
	}
	f.steps = append(f.steps, "extracting>review")
	f.completed = &ex
	return nil
}

// fakeFiles serves one image, or none.
type fakeFiles map[string][]byte

func (f fakeFiles) ReadFile(name string) ([]byte, error) {
	if data, ok := f[name]; ok {
		return data, nil
	}
	return nil, fs.ErrNotExist
}

type fakeExtractor struct {
	grid *extract.Grid
	err  error
}

func (f fakeExtractor) Extract(context.Context, image.Image, schedule.Rules) (*extract.Grid, error) {
	return f.grid, f.err
}

type fakeReader struct {
	res *vision.Result
	err error
}

func (f fakeReader) Read(context.Context, []byte) (*vision.Result, error) { return f.res, f.err }

// fakeGridReader plays the OCR reader: it reads on the grid it is given.
type fakeGridReader struct {
	res   *vision.Result
	err   error
	grid  *extract.Grid
	calls int
}

func (f *fakeGridReader) Read(context.Context, []byte) (*vision.Result, error) {
	return nil, errors.New("Read called instead of ReadGrid")
}

func (f *fakeGridReader) ReadGrid(_ context.Context, _ image.Image, g *extract.Grid, _ schedule.Rules) (*vision.Result, error) {
	f.calls++
	f.grid = g
	return f.res, f.err
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.Black)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func recorded(t *testing.T) *vision.Result {
	t.Helper()
	data, err := os.ReadFile("../../testdata/vision/horario_ejemplo.json")
	if err != nil {
		t.Fatal(err)
	}
	var r vision.Result
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

func extractJob(attempt int) *river.Job[ExtractArgs] {
	return &river.Job[ExtractArgs]{
		JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: extractAttempts},
		Args:   ExtractArgs{UploadID: 7},
	}
}

func TestExtractWorker(t *testing.T) {
	ctx := context.Background()
	newWorker := func(t *testing.T, f *fakeUploads, ex extract.Extractor, rd vision.Reader) *extractWorker {
		return &extractWorker{
			store: f, originals: fakeFiles{testFile: tinyPNG(t)}, extractor: ex, reader: rd, logger: quietLogger,
		}
	}
	noTable := fakeExtractor{err: extract.ErrNoTable}

	t.Run("queued to extracting to review", func(t *testing.T) {
		f := &fakeUploads{}
		w := newWorker(t, f, noTable, fakeReader{res: recorded(t)})
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Fatal(err)
		}
		want := []string{"queued|extracting>extracting", "extracting>review"}
		if !slices.Equal(f.steps, want) {
			t.Errorf("steps = %v, want %v", f.steps, want)
		}
		ex := f.completed
		if len(ex.Rows) != 29 || len(ex.Warnings) != 1 || !strings.Contains(ex.Warnings[0], "cuadrícula") {
			t.Fatalf("stored %d rows, warnings %q", len(ex.Rows), ex.Warnings)
		}
		german := ex.Rows[6]
		if german.RawName != "German" || german.EmployeeID == nil || *german.EmployeeID != 5 || len(german.Cells) != 7 {
			t.Errorf("German = %+v", german)
		}
		if c := german.Cells[2]; c.DraftKind != "work" || c.Entry == nil || *c.Entry != int(schedule.At(10, 30)) ||
			c.LunchStart == nil || *c.LunchStart != int(schedule.At(15, 0)) || c.Note != "Media hora de comida" {
			t.Errorf("German miércoles = %+v", c)
		}
		if gustavo := ex.Rows[3]; gustavo.Proposal != "new_employee" || gustavo.EmployeeID != nil {
			t.Errorf("Gustavo = %+v", gustavo)
		}
		n := 0
		for _, c := range ex.Conflicts {
			if c.ZoneName == "Zona 2" {
				n++
			}
		}
		if n != 9 {
			t.Errorf("Zona 2 conflicts = %d, want 9", n)
		}
	})

	t.Run("text that needs review keeps the grid", func(t *testing.T) {
		f := &fakeUploads{}
		grid := &extract.Grid{Columns: make([]int, extract.Days+2), Rows: []extract.Row{
			{Kind: extract.RowHeader}, {Kind: extract.RowZone}, {Kind: extract.RowEmployee},
		}}
		w := newWorker(t, f, fakeExtractor{grid: grid}, fakeReader{err: vision.ErrRefused})
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Fatal(err)
		}
		if f.completed == nil || len(f.completed.Rows) != 2 || len(f.completed.Warnings) != 1 {
			t.Errorf("stored %+v", f.completed)
		}
	})

	t.Run("a grid reader reads on the grid; unavailable leaves a clear warning", func(t *testing.T) {
		grid := &extract.Grid{Columns: make([]int, extract.Days+2), Rows: []extract.Row{
			{Kind: extract.RowHeader}, {Kind: extract.RowZone}, {Kind: extract.RowEmployee},
		}}
		res := &vision.Result{Days: recorded(t).Days, Rows: []vision.Row{
			{Kind: vision.KindZone, Name: "Zona 2", Cells: make([]string, 7)},
			{Kind: vision.KindEmployee, Name: "German", Cells: []string{"D", "D", "D", "D", "D", "D", "D"}},
		}}
		f := &fakeUploads{}
		gr := &fakeGridReader{res: res}
		w := newWorker(t, f, fakeExtractor{grid: grid}, gr)
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Fatal(err)
		}
		if gr.grid != grid || f.completed == nil || f.completed.Rows[1].RawName != "German" || len(f.completed.Warnings) != 0 {
			t.Errorf("grid passed %v, stored %+v", gr.grid == grid, f.completed)
		}

		f = &fakeUploads{}
		w = newWorker(t, f, fakeExtractor{grid: grid}, &fakeGridReader{err: vision.ErrUnavailable})
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Fatal(err)
		}
		if f.completed == nil || !slices.Contains(f.completed.Warnings, msgReaderUnavailable) {
			t.Errorf("stored %+v, want the OCR warning", f.completed)
		}

		// Without a grid the OCR has nothing to crop: the upload waits in
		// review with a warning, not failed.
		f = &fakeUploads{}
		gr = &fakeGridReader{res: res}
		w = newWorker(t, f, noTable, gr)
		if err := w.Work(ctx, extractJob(1)); err != nil || gr.calls != 0 {
			t.Errorf("Work = %v after %d reads, want review without reading", err, gr.calls)
		}
		if f.completed == nil || f.msg != "" || !slices.Contains(f.completed.Warnings, msgNothingRead) {
			t.Errorf("stored %+v, failed %q, want the manual-capture warning", f.completed, f.msg)
		}
	})

	t.Run("a failed vision call is retried", func(t *testing.T) {
		f := &fakeUploads{}
		w := newWorker(t, f, noTable, fakeReader{err: vision.ErrAPI})
		if err := w.Work(ctx, extractJob(1)); !errors.Is(err, vision.ErrAPI) {
			t.Fatalf("Work = %v, want ErrAPI", err)
		}
		if f.completed != nil || f.msg != "" {
			t.Errorf("stored %+v, failed %q", f.completed, f.msg)
		}
	})

	t.Run("nothing readable fails at once", func(t *testing.T) {
		f := &fakeUploads{}
		w := newWorker(t, f, noTable, fakeReader{err: vision.ErrInvalidOutput})
		if err := w.Work(ctx, extractJob(1)); err == nil {
			t.Fatal("Work succeeded")
		}
		// Marked failed on the first attempt: it is not retried.
		if f.msg != msgExtractFailed {
			t.Errorf("stored error = %q", f.msg)
		}
	})

	t.Run("a missing original fails at once with a generic message", func(t *testing.T) {
		f := &fakeUploads{}
		w := newWorker(t, f, noTable, fakeReader{res: recorded(t)})
		w.originals = fakeFiles{}
		if err := w.Work(ctx, extractJob(1)); err == nil {
			t.Fatal("Work succeeded")
		}
		if f.msg != msgExtractFailed || strings.Contains(f.msg, testFile) {
			t.Errorf("stored error = %q", f.msg)
		}
	})

	t.Run("missing upload completes the job", func(t *testing.T) {
		w := newWorker(t, &fakeUploads{gone: true}, noTable, nil)
		if err := w.Work(ctx, extractJob(1)); err != nil {
			t.Errorf("Work = %v, want nil", err)
		}
	})

	t.Run("an early failure is retried without marking failed", func(t *testing.T) {
		f := &fakeUploads{failSave: true}
		w := newWorker(t, f, noTable, fakeReader{res: recorded(t)})
		if err := w.Work(ctx, extractJob(1)); err == nil {
			t.Fatal("Work succeeded")
		}
		if slices.ContainsFunc(f.steps, func(s string) bool { return strings.HasSuffix(s, ">failed") }) {
			t.Errorf("marked failed before the last attempt: %v", f.steps)
		}
	})

	t.Run("the last failure marks failed with a generic message", func(t *testing.T) {
		f := &fakeUploads{failSave: true}
		w := newWorker(t, f, noTable, fakeReader{res: recorded(t)})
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
