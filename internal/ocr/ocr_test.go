package ocr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

// fakeEnv makes the test binary act as a fake tesseract (see TestFakeTesseract).
const fakeEnv = "DWT_OCR_FAKE_TESSERACT"

// TestFakeTesseract is not a test: run as a subprocess with fakeEnv set, it
// plays tesseract. "sleep" never answers, "empty" prints nothing, "fail"
// exits with an error and "word" prints one word of TSV.
func TestFakeTesseract(t *testing.T) {
	mode := os.Getenv(fakeEnv)
	if mode == "" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	switch mode {
	case "sleep":
		time.Sleep(time.Minute)
	case "fail":
		fmt.Fprintln(os.Stderr, "Error opening data file spa.traineddata")
		os.Exit(1)
	case "word":
		fmt.Print("level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
			"1\t1\t0\t0\t0\t0\t0\t0\t100\t40\t-1\t\n" +
			"5\t1\t1\t1\t1\t1\t20\t10\t50\t20\t96.5\t2:30\n")
	}
	os.Exit(0)
}

func fakeReader(t *testing.T, mode string, timeout time.Duration) *Reader {
	t.Setenv(fakeEnv, mode)
	return &Reader{
		path: os.Args[0], prefix: []string{"-test.run=^TestFakeTesseract$", "--"},
		timeout: timeout, workers: 2,
	}
}

// tesseract returns the real reader, or skips without Tesseract.
func tesseract(t *testing.T) *Reader {
	t.Helper()
	r := New(Options{})
	if r.Err() != nil {
		t.Skipf("tesseract not installed: %v", r.Err())
	}
	return r
}

func TestRunTimeout(t *testing.T) {
	r := fakeReader(t, "sleep", 300*time.Millisecond)
	start := time.Now()
	_, err := r.run(t.Context(), []byte("png"), textArgs)
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, vision.ErrTimeout) || vision.NeedsReview(err) {
		t.Fatalf("err = %v, want a retryable timeout", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("timeout took %s", d)
	}
}

func TestRunCancelled(t *testing.T) {
	r := fakeReader(t, "sleep", time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := r.run(ctx, []byte("png"), textArgs); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
}

func TestMissingBinary(t *testing.T) {
	r := New(Options{Path: filepath.Join(t.TempDir(), "no-tesseract")})
	if !errors.Is(r.Err(), ErrNotInstalled) {
		t.Fatalf("Err() = %v, want ErrNotInstalled", r.Err())
	}
	img, grid := syntheticTable(t)
	for _, err := range []error{
		func() error { _, err := r.ReadGrid(t.Context(), img, grid, schedule.DefaultRules()); return err }(),
		func() error { _, err := r.Read(t.Context(), []byte("not an image")); return err }(),
	} {
		if !errors.Is(err, ErrNotInstalled) || !vision.NeedsReview(err) {
			t.Errorf("err = %v, want ErrNotInstalled for the review", err)
		}
	}

	// A binary that disappears after startup fails the same way.
	gone := &Reader{path: filepath.Join(t.TempDir(), "gone"), timeout: time.Second, workers: 1}
	if _, err := gone.run(t.Context(), []byte("png"), textArgs); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("run err = %v, want ErrNotInstalled", err)
	}
}

func TestRunFailure(t *testing.T) {
	r := fakeReader(t, "fail", 10*time.Second)
	_, err := r.run(t.Context(), []byte("png"), textArgs)
	if !errors.Is(err, ErrFailed) || !vision.NeedsReview(err) || !strings.Contains(err.Error(), "spa.traineddata") {
		t.Fatalf("err = %v, want ErrFailed with the stderr", err)
	}
}

func TestEmptyOutput(t *testing.T) {
	r := fakeReader(t, "empty", 10*time.Second)
	img, grid := syntheticTable(t)
	res, err := r.ReadGrid(t.Context(), img, grid, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range res.Rows {
		if row.Kind != vision.KindEmployee {
			continue
		}
		for d, c := range row.Cells {
			hasText := grid.Rows[i+1].Days[d].HasText
			if c != "" || hasText && row.CellConfidence[d] >= vision.LowConfidence {
				t.Errorf("row %d day %d = %q (%.2f), want empty and doubtful", i, d, c, row.CellConfidence[d])
			}
		}
		if *row.NameConfidence >= vision.LowConfidence {
			t.Errorf("row %d: empty name with confidence %.2f", i, *row.NameConfidence)
		}
	}
}

func TestFakeWord(t *testing.T) {
	r := fakeReader(t, "word", 10*time.Second)
	img, grid := syntheticTable(t)
	res, err := r.ReadGrid(t.Context(), img, grid, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	// "2:30" leaves 5 blobs of ink: it is trusted only where the cell really
	// says so, never in a cell with another glyph count.
	emp := res.Rows[1]
	for d, want := range synthRows[1].cells {
		if emp.Cells[d] == "" {
			continue
		}
		if trusted := emp.CellConfidence[d] >= vision.LowConfidence; trusted != (want == "2:30") {
			t.Errorf("day %d: %q trusted=%v for a cell that says %q", d, emp.Cells[d], trusted, want)
		}
	}
}

func TestReadGridNeedsGrid(t *testing.T) {
	r := fakeReader(t, "word", time.Second)
	if _, err := r.ReadGrid(t.Context(), image.NewRGBA(image.Rect(0, 0, 10, 10)), nil, schedule.DefaultRules()); !errors.Is(err, ErrNoGrid) || !vision.NeedsReview(err) {
		t.Errorf("err = %v, want ErrNoGrid", err)
	}
}

func TestParseTSV(t *testing.T) {
	out := "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\r\n" +
		"5\t1\t1\t1\t1\t1\t0\t0\t1\t1\t91\tÁngel\r\n" +
		"5\t1\t1\t1\t1\t2\t0\t0\t1\t1\t60.5\tOrozco\r\n" +
		"5\t1\t1\t1\t1\t3\t0\t0\t1\t1\t95\t \r\n"
	words, err := parseTSV([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	text, conf := joinWords(words)
	if text != "Ángel Orozco" || conf >= vision.LowConfidence {
		t.Errorf("got %q %.2f, want the words with a doubtful confidence", text, conf)
	}
	if _, err := parseTSV([]byte("5\t1\t1\t1\t1\t1\t0\t0\t1\t1\tx\ty\n")); !errors.Is(err, ErrFailed) {
		t.Errorf("bad confidence: err = %v", err)
	}
	if text, conf := joinWords(nil); text != "" || conf != 0 {
		t.Errorf("no words = %q %.2f", text, conf)
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"11 - 12:3O": "11-12:30",
		"3:30–4:00":  "3:30-4:00",
		" D ":        "D",
		"1/2":        "1/2",
		"12—1:30":    "12-1:30",
	} {
		if got := normalizeCell(in); got != want {
			t.Errorf("normalizeCell(%q) = %q, want %q", in, got, want)
		}
	}
	if got := normalizeText("| Emmanuel.  O "); got != "Emmanuel. O" {
		t.Errorf("normalizeText = %q", got)
	}
	statuses := statusCodes(schedule.DefaultRules())
	for text, want := range map[string]bool{
		"D": true, "v": true, "11-12:30": true, "2:30": true, "1/2": true, "12-1:30": true, "": true,
		"X": false, "13:00": false, "3:75": false, "3:30-": false, "1-2-3": false, "0-1": false,
	} {
		if got := plausibleCell(text, statuses); got != want {
			t.Errorf("plausibleCell(%q) = %v, want %v", text, got, want)
		}
	}
	if n := glyphCount("3:30-4:00"); n != 11 {
		t.Errorf("glyphCount = %d, want 11", n)
	}
	if args := strings.Join(cellArgs(statuses), " "); !strings.Contains(args, "tessedit_char_whitelist=-/0123456789:DVdv") {
		t.Errorf("cell args = %s", args)
	}
}

// synthRow is one row of the synthetic table.
type synthRow struct {
	kind  extract.RowKind
	name  string
	cells [extract.Days]string
	fill  [extract.Days]color.RGBA
}

var (
	orange = color.RGBA{0xF4, 0xB1, 0x83, 0xff}
	pink   = color.RGBA{0xF8, 0xCB, 0xDC, 0xff}
	blue   = color.RGBA{0xD9, 0xE1, 0xF2, 0xff}

	synthDays = [extract.Days]string{"Lunes", "Martes", "Miércoles", "Jueves", "Viernes", "Sábado", "Domingo"}
	synthRows = []synthRow{
		{kind: extract.RowZone, name: "Zona 1"},
		{kind: extract.RowEmployee, name: "Ángel", cells: [extract.Days]string{"D", "11-12:30", "3:30-4:00", "2:30", "12-1:30", "V", "1/2"},
			fill: [extract.Days]color.RGBA{1: orange, 3: pink}},
		{kind: extract.RowEmployee, name: "Andrés Núñez", cells: [extract.Days]string{"12-1:30", "D", "2:30", "3:30-4:00", "11-12:30", "D", ""},
			fill: [extract.Days]color.RGBA{0: orange, 4: pink}},
		{kind: extract.RowEmpty},
		{kind: extract.RowEmployee, name: "José", cells: [extract.Days]string{"1-2", "D", "11-12:30", "D", "3:30-4:00", "2:30", "12-1:30"}},
	}
)

// syntheticTable draws a schedule like PLAN 2.1 with the Go fonts and
// returns it with its grid, built from the drawing (no detection).
func syntheticTable(t *testing.T) (*image.RGBA, *extract.Grid) {
	t.Helper()
	regular, bold := face(t, goregular.TTF), face(t, gobold.TTF)
	const nameW, dayW, rowH, x0, y0 = 170, 120, 34, 20, 20
	cols := []int{x0, x0 + nameW}
	for range extract.Days {
		cols = append(cols, cols[len(cols)-1]+dayW)
	}
	n := len(synthRows) + 1
	img := image.NewRGBA(image.Rect(0, 0, cols[len(cols)-1]+x0, y0+n*rowH+y0))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	grid := &extract.Grid{Width: img.Bounds().Dx(), Height: img.Bounds().Dy(), Columns: cols}

	cell := func(c, r int) image.Rectangle { return image.Rect(cols[c], y0+r*rowH, cols[c+1], y0+(r+1)*rowH) }
	put := func(b image.Rectangle, fill color.RGBA, f font.Face, text string) extract.Cell {
		if fill.A != 0 {
			draw.Draw(img, b, image.NewUniform(fill), image.Point{}, draw.Src)
		}
		if text != "" {
			d := font.Drawer{Dst: img, Src: image.Black, Face: f}
			m := f.Metrics()
			x := b.Min.X + (b.Dx()-d.MeasureString(text).Ceil())/2
			y := b.Min.Y + (b.Dy()+m.Ascent.Ceil()-m.Descent.Ceil())/2
			d.Dot = fixed.P(x, y)
			d.DrawString(text)
		}
		return extract.Cell{Bounds: b, HasText: text != ""}
	}

	header := extract.Row{Index: 0, Kind: extract.RowHeader}
	gray := color.RGBA{0xBF, 0xBF, 0xBF, 0xff}
	header.Name = put(cell(0, 0), gray, bold, "Colaborador")
	for d, day := range synthDays {
		header.Days[d] = put(cell(d+1, 0), gray, bold, day)
	}
	grid.Rows = append(grid.Rows, header)
	for i, sr := range synthRows {
		r := i + 1
		row := extract.Row{Index: r, Kind: sr.kind}
		var nameFill color.RGBA
		if sr.kind == extract.RowZone {
			nameFill = blue
		}
		row.Name = put(cell(0, r), nameFill, bold, sr.name)
		for d := range extract.Days {
			fill := sr.fill[d]
			if sr.kind == extract.RowZone {
				fill = blue
			}
			row.Days[d] = put(cell(d+1, r), fill, regular, sr.cells[d])
		}
		grid.Rows = append(grid.Rows, row)
	}

	// Grid lines over everything, as in a spreadsheet export.
	line := image.NewUniform(color.RGBA{0x99, 0x99, 0x99, 0xff})
	top, bottom := y0, y0+n*rowH
	for _, x := range cols {
		draw.Draw(img, image.Rect(x, top, x+1, bottom+1), line, image.Point{}, draw.Src)
	}
	for r := 0; r <= n; r++ {
		y := y0 + r*rowH
		draw.Draw(img, image.Rect(cols[0], y, cols[len(cols)-1]+1, y+1), line, image.Point{}, draw.Src)
	}
	grid.Table = image.Rect(cols[0], top, cols[len(cols)-1], bottom)
	return img, grid
}

func face(t *testing.T, ttf []byte) font.Face {
	t.Helper()
	f, err := opentype.Parse(ttf)
	if err != nil {
		t.Fatal(err)
	}
	fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 15, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	return fc
}

// TestPrepare checks the cleanup on its own: background gone and one blob
// per glyph, so the glyph check of a cell is fair.
func TestPrepare(t *testing.T) {
	img, grid := syntheticTable(t)
	for d, want := range synthRows[1].cells {
		c := grid.Rows[2].Days[d]
		p, err := prepare(img, c.Bounds)
		if err != nil {
			t.Fatal(err)
		}
		if p == nil {
			t.Errorf("day %d (%q): no ink", d, want)
			continue
		}
		if p.glyphs != glyphCount(want) {
			t.Errorf("day %d (%q): %d glyphs, want %d", d, want, p.glyphs, glyphCount(want))
		}
	}
	if p, err := prepare(img, grid.Rows[1].Days[0].Bounds); err != nil || p != nil {
		t.Errorf("blank zone cell: %v %v, want no ink", p, err)
	}
}

// TestSyntheticTable reads the synthetic table with the real Tesseract and
// wants every text exactly.
func TestSyntheticTable(t *testing.T) {
	r := tesseract(t)
	img, grid := syntheticTable(t)
	res, err := r.ReadGrid(t.Context(), img, grid, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	for d, want := range synthDays {
		if res.Days[d] != want {
			t.Errorf("day %d = %q (%.2f), want %q", d, res.Days[d], res.DayConfidence[d], want)
		}
	}
	if len(res.Rows) != len(synthRows) {
		t.Fatalf("%d rows, want %d", len(res.Rows), len(synthRows))
	}
	for i, sr := range synthRows {
		row := res.Rows[i]
		if row.Name != sr.name {
			t.Errorf("row %d name = %q, want %q", i, row.Name, sr.name)
		}
		if row.Kind != vision.KindEmployee {
			continue
		}
		for d, want := range sr.cells {
			if row.Cells[d] != want {
				t.Errorf("row %d (%s) day %d = %q (%.2f), want %q", i, sr.name, d, row.Cells[d], row.CellConfidence[d], want)
			} else if want != "" && row.CellConfidence[d] < vision.LowConfidence {
				t.Errorf("row %d (%s) day %d = %q read right but with confidence %.2f", i, sr.name, d, want, row.CellConfidence[d])
			}
		}
	}
}

const (
	samplePath    = "../../testdata/horario_ejemplo.png"
	referencePath = "../../testdata/vision/horario_ejemplo.json"
)

// foldText compares names, zones and labels: accents, case and punctuation
// do not count.
func foldText(s string) string {
	return schedule.NormalizeName(strings.NewReplacer("Á", "á", "É", "é", "Í", "í", "Ó", "ó", "Ú", "ú", "Ñ", "ñ").Replace(s))
}

func noSpaces(s string) string { return strings.Join(strings.Fields(s), "") }

// TestSample reads the real example image. Every schedule cell must match
// the reference transcription; names, zones, days and legend must match
// after folding accents and punctuation. Whatever differs must come with a
// low confidence: a wrong reading may reach the review, but never silently.
func TestSample(t *testing.T) {
	data, err := os.ReadFile(samplePath)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("testdata/horario_ejemplo.png is local only")
	}
	if err != nil {
		t.Fatal(err)
	}
	r := tesseract(t)
	ref, err := os.ReadFile(referencePath)
	if err != nil {
		t.Fatal(err)
	}
	var want vision.Result
	if err := json.Unmarshal(ref, &want); err != nil {
		t.Fatal(err)
	}
	got, err := r.Read(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}

	var cells, cellsOK, cellsFlagged, names, namesOK, namesFlagged int
	silent := func(format string, a ...any) { t.Errorf("silent difference: "+format, a...) }
	for d := range want.Days {
		names++
		switch {
		case foldText(got.Days[d]) == foldText(want.Days[d]):
			namesOK++
		case got.DayConfidence[d] < vision.LowConfidence:
			namesFlagged++
		default:
			silent("day %d = %q (%.2f), want %q", d, got.Days[d], got.DayConfidence[d], want.Days[d])
		}
	}
	if len(got.Rows) != len(want.Rows) {
		t.Fatalf("%d rows, want %d", len(got.Rows), len(want.Rows))
	}
	for i, w := range want.Rows {
		g := got.Rows[i]
		if g.Kind != w.Kind {
			t.Errorf("row %d kind = %s, want %s", i, g.Kind, w.Kind)
			continue
		}
		if w.Kind == vision.KindEmpty {
			continue
		}
		names++
		switch {
		case foldText(g.Name) == foldText(w.Name):
			namesOK++
		case *g.NameConfidence < vision.LowConfidence:
			namesFlagged++
		default:
			silent("row %d name = %q (%.2f), want %q", i, g.Name, *g.NameConfidence, w.Name)
		}
		if w.Kind != vision.KindEmployee {
			continue
		}
		for d := range w.Cells {
			cells++
			switch {
			case noSpaces(g.Cells[d]) == noSpaces(w.Cells[d]):
				cellsOK++
			case g.CellConfidence[d] < vision.LowConfidence:
				cellsFlagged++
			default:
				silent("row %d (%s) day %d = %q (%.2f), want %q", i, w.Name, d, g.Cells[d], g.CellConfidence[d], w.Cells[d])
			}
		}
	}
	for i, w := range want.Legend {
		names++
		switch {
		case i >= len(got.Legend):
			t.Errorf("legend %d (%s) missing", i, w.Label)
		case foldText(got.Legend[i].Label) == foldText(w.Label):
			namesOK++
		case *got.Legend[i].Confidence < vision.LowConfidence:
			namesFlagged++
		default:
			silent("legend %d = %q (%.2f), want %q", i, got.Legend[i].Label, *got.Legend[i].Confidence, w.Label)
		}
	}
	t.Logf("cells: %d/%d match, %d differ flagged; names, zones, days and legend: %d/%d match, %d differ flagged",
		cellsOK, cells, cellsFlagged, namesOK, names, namesFlagged)
	// The reference has every cell; most must come out right.
	if cellsOK*10 < cells*9 {
		t.Errorf("only %d of %d cells match", cellsOK, cells)
	}
	t.Errorf("DIAG cells %d/%d flagged %d names %d/%d flagged %d\n%s", cellsOK, cells, cellsFlagged, namesOK, names, namesFlagged, dump(got))
}

func dump(r *vision.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "days %q %v\n", r.Days, r.DayConfidence)
	for i, row := range r.Rows {
		nc := -1.0
		if row.NameConfidence != nil {
			nc = *row.NameConfidence
		}
		fmt.Fprintf(&b, "%d %s %q %.2f", i, row.Kind, row.Name, nc)
		for d, c := range row.Cells {
			cc := -1.0
			if d < len(row.CellConfidence) {
				cc = row.CellConfidence[d]
			}
			fmt.Fprintf(&b, " | %q %.2f", c, cc)
		}
		b.WriteByte('\n')
	}
	for _, l := range r.Legend {
		fmt.Fprintf(&b, "legend %q %.2f\n", l.Label, *l.Confidence)
	}
	return b.String()
}
