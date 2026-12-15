// Package ocr reads the text of the weekly schedule image without any
// external service: it crops each cell of the grid found by internal/extract
// (day headers, names, schedule cells and legend labels), cleans it up and
// runs the local Tesseract binary on it. Like the Claude reader it only
// transcribes: the text stays raw for the rules engine, and what Tesseract is
// not sure of comes back with a low confidence for the review.
package ocr

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

// DefaultTimeout bounds each Tesseract run (one per cropped image).
const DefaultTimeout = 20 * time.Second

const (
	defaultBinary = "tesseract"
	maxWorkers    = 4
)

// Errors of Read. ErrNotInstalled, ErrFailed and ErrNoGrid leave the upload
// for review (vision.NeedsReview); ErrTimeout is worth a retry.
var (
	ErrNotInstalled = fmt.Errorf("%w: tesseract not found", vision.ErrUnavailable)
	ErrFailed       = fmt.Errorf("%w: tesseract failed", vision.ErrUnavailable)
	ErrTimeout      = fmt.Errorf("%w: tesseract did not finish in time", vision.ErrTimeout)
	ErrNoGrid       = fmt.Errorf("%w: the OCR reader needs the table grid", vision.ErrInvalidOutput)
)

// Options configure the reader.
type Options struct {
	// Path is the tesseract binary (TESSERACT_PATH); empty looks for
	// tesseract in PATH.
	Path string
	// Timeout bounds each run; zero uses DefaultTimeout.
	Timeout time.Duration
}

// Reader reads the schedule text with Tesseract. It implements vision.Reader
// and, to reuse the grid the extract job already found, ReadGrid.
type Reader struct {
	path string
	// prefix goes before Tesseract's own arguments (tests run a fake binary).
	prefix  []string
	timeout time.Duration
	workers int
	// unavailable is why Tesseract cannot run; nil when it was found.
	unavailable error
}

// New looks up the binary once. A missing binary is not an error here: the
// server still starts and every read fails with ErrNotInstalled, which
// leaves the upload for the admin to capture (see Err).
func New(o Options) *Reader {
	name := o.Path
	if name == "" {
		name = defaultBinary
	}
	r := &Reader{timeout: o.Timeout, workers: max(1, min(maxWorkers, runtime.NumCPU()))}
	if r.timeout <= 0 {
		r.timeout = DefaultTimeout
	}
	path, err := exec.LookPath(name)
	if err != nil {
		r.unavailable = fmt.Errorf("%w (%s): %v", ErrNotInstalled, name, err)
		return r
	}
	r.path = path
	return r
}

// Err tells why the reader cannot run (Tesseract not found); nil when it can.
func (r *Reader) Err() error { return r.unavailable }

// Read implements vision.Reader: it finds the grid itself (with the default
// rules, which only matter for the status letters) and reads it.
func (r *Reader) Read(ctx context.Context, data []byte) (*vision.Result, error) {
	if r.unavailable != nil {
		return nil, r.unavailable
	}
	img, err := extract.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", vision.ErrImage, err)
	}
	rules := schedule.DefaultRules()
	grid, err := extract.GridExtractor{}.Extract(ctx, img, rules)
	if errors.Is(err, extract.ErrNoTable) {
		return nil, fmt.Errorf("%w: %v", ErrNoGrid, err)
	}
	if err != nil {
		return nil, err
	}
	return r.ReadGrid(ctx, img, grid, rules)
}

// task is one cropped image to read and where its text goes.
type task struct {
	bounds image.Rectangle
	// hasText is the grid's opinion; a cell without text is not read.
	hasText bool
	// cell marks a schedule cell: digits, separators and status letters.
	cell bool
	text *string
	conf *float64
}

// ReadGrid reads the text of every cell of grid in img. Rows keep the grid's
// kinds and order, so they pair one to one with the grid in the review.
func (r *Reader) ReadGrid(ctx context.Context, img image.Image, grid *extract.Grid, rules schedule.Rules) (*vision.Result, error) {
	if r.unavailable != nil {
		return nil, r.unavailable
	}
	if grid == nil || len(grid.Rows) == 0 || grid.Rows[0].Kind != extract.RowHeader {
		return nil, ErrNoGrid
	}
	statuses := statusCodes(rules)
	res := &vision.Result{
		Days:          make([]string, extract.Days),
		DayConfidence: make([]float64, extract.Days),
		Rows:          make([]vision.Row, len(grid.Rows)-1),
		Legend:        []vision.LegendItem{},
	}
	var tasks []task
	for d := range extract.Days {
		c := grid.Rows[0].Days[d]
		tasks = append(tasks, task{bounds: c.Bounds, hasText: c.HasText, text: &res.Days[d], conf: &res.DayConfidence[d]})
	}
	for i, gr := range grid.Rows[1:] {
		row := &res.Rows[i]
		row.Cells = make([]string, extract.Days)
		switch gr.Kind {
		case extract.RowZone:
			row.Kind = vision.KindZone
		case extract.RowEmployee:
			row.Kind = vision.KindEmployee
		default:
			row.Kind = vision.KindEmpty
			continue
		}
		row.NameConfidence = new(float64)
		tasks = append(tasks, task{bounds: gr.Name.Bounds, hasText: gr.Name.HasText, text: &row.Name, conf: row.NameConfidence})
		if row.Kind != vision.KindEmployee {
			continue
		}
		row.CellConfidence = make([]float64, extract.Days)
		for d, c := range gr.Days {
			tasks = append(tasks, task{bounds: c.Bounds, hasText: c.HasText, cell: true, text: &row.Cells[d], conf: &row.CellConfidence[d]})
		}
	}
	for _, e := range grid.Legend {
		if !e.Label.Empty() {
			res.Legend = append(res.Legend, vision.LegendItem{Confidence: new(float64)})
		}
	}
	li := 0
	for _, e := range grid.Legend {
		if !e.Label.Empty() {
			item := &res.Legend[li]
			tasks = append(tasks, task{bounds: e.Label, hasText: true, text: &item.Label, conf: item.Confidence})
			li++
		}
	}

	src := toRGBA(img)
	cellArgs := cellArgs(statuses)
	err := r.runAll(ctx, tasks, func(ctx context.Context, t task) error {
		args := textArgs
		if t.cell {
			args = cellArgs
		}
		return r.read(ctx, src, t, args, statuses)
	})
	if err != nil {
		return nil, err
	}
	// A legend label that read as nothing is dropped, as Claude would.
	legend := res.Legend[:0]
	for _, l := range res.Legend {
		if l.Label != "" {
			legend = append(legend, l)
		}
	}
	res.Legend = legend
	return res, nil
}

// read crops, cleans and reads one task.
func (r *Reader) read(ctx context.Context, src *image.RGBA, t task, args []string, statuses map[string]bool) error {
	if !t.hasText {
		*t.text, *t.conf = "", 1
		return nil
	}
	p, err := prepare(src, t.bounds)
	if err != nil {
		return err
	}
	if p == nil {
		// The grid sees text there but no ink survived the cleanup.
		*t.text, *t.conf = "", 0
		return nil
	}
	out, err := r.run(ctx, p.png, args)
	if err != nil {
		return err
	}
	words, err := parseTSV(out)
	if err != nil {
		return err
	}
	text, conf := joinWords(words)
	if t.cell {
		text = normalizeCell(text)
		if !plausibleCell(text, statuses) || glyphCount(text) != p.glyphs {
			conf = min(conf, doubtful)
		}
	} else {
		text = normalizeText(text)
	}
	if text == "" {
		conf = 0
	}
	*t.text, *t.conf = text, conf
	return nil
}

// runAll runs fn over tasks with up to r.workers at a time. The first error
// cancels the rest and is returned.
func (r *Reader) runAll(ctx context.Context, tasks []task, fn func(context.Context, task) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, r.workers)
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
	)
	for _, t := range tasks {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			if err := fn(ctx, t); err != nil {
				once.Do(func() { first = err; cancel() })
			}
		})
	}
	wg.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

// statusCodes returns the active status codes in upper case.
func statusCodes(rules schedule.Rules) map[string]bool {
	out := map[string]bool{}
	for _, s := range rules.Statuses {
		if s.Active && schedule.ValidStatusCode(s.Code) {
			out[strings.ToUpper(s.Code)] = true
		}
	}
	return out
}

// toRGBA copies img over white with its origin at 0,0, as the grid's
// coordinates are.
func toRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}
