package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// Colors of the synthetic image, close to the sample's.
var synthLegend = []struct{ code, hex string }{
	{"descarga", "#F4A582"},
	{"etiquetas", "#F9D3E3"},
	{"pase", "#D9CCF5"},
	{"inventario", "#FFF59D"},
	{"fondos", "#C9EEF9"},
}

const (
	synthHeader = "#D0D0D0"
	synthZone   = "#D9E1F2"
	synthLeft   = 30
	synthTop    = 50
	synthNameW  = 120
	synthDayW   = 90
	synthRowH   = 24
)

// synthRow describes one table row. A day is "" (blank), "x" (white with
// text), "zone" (zone fill, no text) or a mutator code (its color, with text).
type synthRow struct {
	nameFill string
	nameText bool
	days     [Days]string
}

var synthRows = []synthRow{
	{nameFill: synthHeader, nameText: true, days: [Days]string{"hdr", "hdr", "hdr", "hdr", "hdr", "hdr", "hdr"}},
	{nameFill: synthZone, nameText: true, days: [Days]string{"zone", "zone", "zone", "zone", "zone", "zone", "zone"}},
	{nameText: true, days: [Days]string{"descarga", "x", "inventario", "x", "pase", "x", ""}},
	{nameFill: "#F4A582", nameText: true, days: [Days]string{"x", "etiquetas", "x", "fondos", "x", "x", "x"}},
	{},
	{},
	{nameFill: synthZone, nameText: true},
	{nameText: true, days: [Days]string{"x", "x", "x", "x", "x", "x", "x"}},
	{nameText: true, days: [Days]string{"fondos", "x", "x", "x", "x", "x", "descarga"}},
}

var synthKinds = []RowKind{RowHeader, RowZone, RowEmployee, RowEmployee, RowEmpty, RowEmpty, RowZone, RowEmployee, RowEmployee}

// synthImage draws a schedule table with antialiased 1 px lines, a title
// and, if withLegend, the legend at its right. colors maps a mutator code to
// the fill used for it.
func synthImage(t *testing.T, colors map[string]string, withLegend bool) *image.RGBA {
	t.Helper()
	h := synthTop + len(synthRows)*synthRowH + 30
	img := image.NewRGBA(image.Rect(0, 0, 1000, h))
	fill(img, img.Bounds(), "#FFFFFF")
	text(img, image.Rect(350, 15, 430, 30)) // title

	xs := []int{synthLeft, synthLeft + synthNameW}
	for range Days {
		xs = append(xs, xs[len(xs)-1]+synthDayW)
	}
	for i, row := range synthRows {
		y0 := synthTop + i*synthRowH
		cell := func(c int) image.Rectangle { return image.Rect(xs[c], y0, xs[c+1], y0+synthRowH) }
		if row.nameFill != "" {
			fill(img, cell(0), row.nameFill)
		}
		if row.nameText {
			text(img, cell(0))
		}
		for d, spec := range row.days {
			switch spec {
			case "":
			case "x":
				text(img, cell(d+1))
			case "zone":
				fill(img, cell(d+1), synthZone)
			case "hdr":
				fill(img, cell(d+1), synthHeader)
				text(img, cell(d+1))
			default:
				fill(img, cell(d+1), colors[spec])
				text(img, cell(d+1))
			}
		}
	}
	bottom := synthTop + len(synthRows)*synthRowH
	for i := range len(synthRows) + 1 {
		hLine(img, xs[0], xs[len(xs)-1], synthTop+i*synthRowH)
	}
	for _, x := range xs {
		vLine(img, x, synthTop, bottom)
	}

	if withLegend {
		lx := []int{850, 930, 980}
		for i, e := range synthLegend {
			y0 := synthTop + i*22
			text(img, image.Rect(lx[0], y0, lx[1], y0+22))
			fill(img, image.Rect(lx[1], y0, lx[2], y0+22), e.hex)
		}
		for i := range len(synthLegend) + 1 {
			hLine(img, lx[0], lx[2], synthTop+i*22)
		}
		for _, x := range lx {
			vLine(img, x, synthTop, synthTop+len(synthLegend)*22)
		}
	}
	return img
}

func fill(img *image.RGBA, r image.Rectangle, hex string) {
	c, ok := parseHex(hex)
	if !ok {
		panic("bad color " + hex)
	}
	draw.Draw(img, r, image.NewUniform(color.RGBA{c.r, c.g, c.b, 255}), image.Point{}, draw.Src)
}

// text draws a dark glyph-like mark in the middle of r.
func text(img *image.RGBA, r image.Rectangle) {
	cx, cy := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
	for _, dx := range []int{-10, 0, 10} {
		fill(img, image.Rect(cx+dx, cy-4, cx+dx+2, cy+4), "#202020")
	}
	fill(img, image.Rect(cx-10, cy-1, cx+10, cy+1), "#202020")
}

// hLine draws a light gray line with an antialiased row below it.
func hLine(img *image.RGBA, x0, x1, y int) {
	fill(img, image.Rect(x0, y, x1+1, y+1), "#BFBFBF")
	fill(img, image.Rect(x0, y+1, x1+1, y+2), "#E6E6E6")
}

// vLine draws a light gray line with an antialiased column to its right.
func vLine(img *image.RGBA, x, y0, y1 int) {
	fill(img, image.Rect(x, y0, x+1, y1+1), "#BFBFBF")
	fill(img, image.Rect(x+1, y0, x+2, y1+1), "#E6E6E6")
}

func extractPNG(t *testing.T, img image.Image) *Grid {
	t.Helper()
	// Round-trip through PNG to go the way of a real upload.
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	g, err := GridExtractor{}.Extract(context.Background(), decoded, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestExtractSynthetic(t *testing.T) {
	colors := map[string]string{}
	for _, e := range synthLegend {
		colors[e.code] = e.hex
	}
	g := extractPNG(t, synthImage(t, colors, true))
	defer logGridOnFailure(t, g)

	if len(g.Columns) != Days+2 {
		t.Fatalf("columns = %v", g.Columns)
	}
	wantX := synthLeft
	for i, x := range g.Columns {
		if x < wantX-1 || x > wantX+2 {
			t.Errorf("column line %d at x=%d, want about %d", i, x, wantX)
		}
		if i == 0 {
			wantX += synthNameW
		} else {
			wantX += synthDayW
		}
	}
	if len(g.Rows) != len(synthKinds) {
		t.Fatalf("rows = %d, want %d", len(g.Rows), len(synthKinds))
	}
	for i, want := range synthKinds {
		if g.Rows[i].Kind != want {
			t.Errorf("row %d kind = %s, want %s", i, g.Rows[i].Kind, want)
		}
	}
	checkSynthCells(t, g, colors)

	if len(g.Legend) != len(synthLegend) {
		t.Fatalf("legend = %d entries, want %d", len(g.Legend), len(synthLegend))
	}
	for i, want := range synthLegend {
		got := g.Legend[i]
		if got.Mutator != want.code || got.ColorHex != want.hex || got.Label.Empty() {
			t.Errorf("legend %d = %s %s label %v, want %s %s", i, got.Mutator, got.ColorHex, got.Label, want.code, want.hex)
		}
	}
}

// TestExtractSyntheticWithoutLegend uses the configured mutator colors when
// the image has no legend.
func TestExtractSyntheticWithoutLegend(t *testing.T) {
	colors := map[string]string{}
	for _, m := range schedule.DefaultRules().Mutators {
		colors[m.Code] = m.ColorHex
	}
	g := extractPNG(t, synthImage(t, colors, false))
	defer logGridOnFailure(t, g)
	if len(g.Legend) != 0 {
		t.Errorf("legend = %v, want none", g.Legend)
	}
	if len(g.Rows) != len(synthKinds) {
		t.Fatalf("rows = %d, want %d", len(g.Rows), len(synthKinds))
	}
	checkSynthCells(t, g, colors)
}

func checkSynthCells(t *testing.T, g *Grid, colors map[string]string) {
	t.Helper()
	for i, row := range synthRows {
		got := g.Rows[i]
		if got.Name.HasText != row.nameText {
			t.Errorf("row %d name has_text = %v", i, got.Name.HasText)
		}
		for d, spec := range row.days {
			c := got.Days[d]
			if synthKinds[i] != RowEmployee {
				if c.Mutator != "" {
					t.Errorf("row %d day %d: mutator %q outside an employee row", i, d+1, c.Mutator)
				}
				continue
			}
			want, wantHex := "", "#FFFFFF"
			if spec != "" && spec != "x" {
				want, wantHex = spec, strings.ToUpper(colors[spec])
			}
			if c.Mutator != want || c.ColorHex != wantHex || c.Confidence < 0.5 {
				t.Errorf("row %d day %d = %q %s (%.2f), want %q %s", i, d+1, c.Mutator, c.ColorHex, c.Confidence, want, wantHex)
			}
			if c.HasText != (spec != "") {
				t.Errorf("row %d day %d has_text = %v", i, d+1, c.HasText)
			}
		}
	}
}

func TestExtractNoTable(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	fill(img, img.Bounds(), "#FFFFFF")
	text(img, image.Rect(50, 40, 150, 60))
	if _, err := (GridExtractor{}).Extract(context.Background(), img, schedule.DefaultRules()); !errors.Is(err, ErrNoTable) {
		t.Errorf("err = %v, want ErrNoTable", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	colors := map[string]string{}
	for _, e := range synthLegend {
		colors[e.code] = e.hex
	}
	if _, err := (GridExtractor{}).Extract(ctx, synthImage(t, colors, true), schedule.DefaultRules()); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled err = %v", err)
	}
}

func TestDecodeRejects(t *testing.T) {
	if _, err := Decode([]byte("not an image")); err == nil {
		t.Error("garbage decoded")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, maxSide+1, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(buf.Bytes()); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Errorf("oversized image: err = %v", err)
	}
}

// logGridOnFailure prints the grid in short form when the test failed.
func logGridOnFailure(t *testing.T, g *Grid) {
	t.Helper()
	if !t.Failed() {
		return
	}
	t.Logf("table %v columns %v", g.Table, g.Columns)
	for _, r := range g.Rows {
		var b strings.Builder
		fmt.Fprintf(&b, "%2d %-8s y=%d-%d name %s/%v |", r.Index, r.Kind, r.Name.Bounds.Min.Y, r.Name.Bounds.Max.Y, r.Name.ColorHex, r.Name.HasText)
		for _, c := range r.Days {
			fmt.Fprintf(&b, " %s/%v/%s/%.2f", c.ColorHex, c.HasText, c.Mutator, c.Confidence)
		}
		t.Log(b.String())
	}
	for _, e := range g.Legend {
		t.Logf("legend %v %v %s %s", e.Label, e.Swatch, e.ColorHex, e.Mutator)
	}
}
