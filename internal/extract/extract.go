// Package extract reads the grid and the cell colors of a weekly schedule
// image: the table of PLAN 2.1 (Colaborador plus seven days) and the color
// legend to its right. The cell text comes from the vision step.
package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registers JPEG for image.Decode
	_ "image/png"  // registers PNG for image.Decode

	_ "golang.org/x/image/webp" // registers WebP for image.Decode

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// Extractor reads the rows and cells of a schedule image, without their text.
type Extractor interface {
	Extract(ctx context.Context, img image.Image, rules schedule.Rules) (*Grid, error)
}

// RowKind tells what a table row holds.
type RowKind string

// Row kinds.
const (
	RowHeader   RowKind = "header"
	RowZone     RowKind = "zone"
	RowEmployee RowKind = "employee"
	RowEmpty    RowKind = "empty"
)

// Days is the number of day columns after Colaborador.
const Days = 7

// Grid is what the extractor found in one image.
type Grid struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	// Table is the main table, from its outer lines.
	Table image.Rectangle `json:"table"`
	// Columns holds the x of the table's vertical lines (Days+2 of them).
	Columns []int `json:"columns"`
	// Rows are the table rows from the top; the first is the header.
	Rows []Row `json:"rows"`
	// Legend holds the legend entries from the top; empty when there is none.
	Legend []LegendEntry `json:"legend"`
}

// Row is one table row.
type Row struct {
	Index int     `json:"index"`
	Kind  RowKind `json:"kind"`
	// Name is the Colaborador cell; a colored name marks temporary staff.
	Name Cell `json:"name"`
	// Days is indexed by schedule.Day-1 (Monday first).
	Days [Days]Cell `json:"days"`
}

// Cell is one table cell.
type Cell struct {
	Bounds image.Rectangle `json:"bounds"`
	// ColorHex is the median background color, without borders or text.
	ColorHex string `json:"color"`
	HasText  bool   `json:"has_text"`
	// Mutator is the proposed mutator code ("" = none) of an employee day
	// cell, and Confidence how sure the match is, from 0 to 1.
	Mutator    string  `json:"mutator,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

// LegendEntry is one label/color pair of the legend.
type LegendEntry struct {
	Label    image.Rectangle `json:"label"`
	Swatch   image.Rectangle `json:"swatch"`
	ColorHex string          `json:"color"`
	// Mutator is the configured mutator whose color this swatch matches best,
	// or "" when none is close enough. The vision step reads the label.
	Mutator string `json:"mutator,omitempty"`
}

// maxSide matches the upload limit of 8000 × 8000 pixels.
const maxSide = 8000

// Decode decodes a PNG, JPEG or WebP image after checking its dimensions
// from the header, so an oversized image is never decoded.
func Decode(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image header: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide {
		return nil, fmt.Errorf("image is %d × %d; the maximum is %d × %d", cfg.Width, cfg.Height, maxSide, maxSide)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	return img, nil
}

// ErrNoTable means no ruled table with Colaborador plus seven day columns was found.
var ErrNoTable = errors.New("no schedule table found in the image")

// GridExtractor finds the grid with line projections and the colors in Lab.
// It needs no external service.
type GridExtractor struct{}

// Extract implements Extractor.
func (GridExtractor) Extract(ctx context.Context, img image.Image, rules schedule.Rules) (*Grid, error) {
	r := newRaster(img)
	if r.w == 0 || r.h == 0 {
		return nil, ErrNoTable
	}
	blocks := r.blocks()
	if len(blocks) == 0 {
		return nil, ErrNoTable
	}
	block := blocks[0]
	for _, b := range blocks[1:] {
		if area(b) > area(block) {
			block = b
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	hs := r.hLines(block)
	if len(hs) < 3 {
		return nil, fmt.Errorf("%w: %d horizontal lines", ErrNoTable, len(hs))
	}
	vs := r.vLines(image.Rect(block.Min.X, hs[0], block.Max.X, hs[len(hs)-1]))
	if len(vs) != Days+2 {
		return nil, fmt.Errorf("%w: %d columns, want %d", ErrNoTable, len(vs)-1, Days+1)
	}
	g := &Grid{
		Width:   r.w,
		Height:  r.h,
		Table:   image.Rect(vs[0], hs[0], vs[len(vs)-1], hs[len(hs)-1]),
		Columns: vs,
		Rows:    []Row{},
		Legend:  []LegendEntry{},
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if legend, ok := legendBlock(blocks, block); ok {
		g.Legend = r.legend(legend)
	}
	palette := buildPalette(rules, g.Legend)

	for i := 0; i+1 < len(hs); i++ {
		if hs[i+1]-hs[i] < minCell {
			continue
		}
		var cells [Days + 1]measured
		for c := range cells {
			b := image.Rect(vs[c], hs[i], vs[c+1], hs[i+1])
			s := r.cell(b)
			cells[c] = measured{bounds: b, stats: s, lab: s.color.lab()}
		}
		row := Row{Index: len(g.Rows), Name: cells[0].cell()}
		row.Kind = rowKind(row.Index, cells[0], cells[1:])
		for d := range Days {
			c := cells[d+1]
			row.Days[d] = c.cell()
			if row.Kind == RowEmployee {
				row.Days[d].Mutator, row.Days[d].Confidence = classify(c.lab, palette)
			}
		}
		g.Rows = append(g.Rows, row)
	}
	return g, nil
}

// measured is a cell with its color already in Lab.
type measured struct {
	bounds image.Rectangle
	stats  cellStats
	lab    lab
}

func (m measured) cell() Cell {
	return Cell{Bounds: m.bounds, ColorHex: m.stats.color.hex(), HasText: m.stats.hasText}
}

// rowKind classifies a row: the first one is the header; a zone row has a
// colored name with text and day cells without text, each white or of the
// name's color; an empty row has no text at all.
func rowKind(index int, name measured, days []measured) RowKind {
	if index == 0 {
		return RowHeader
	}
	anyText, sameFill := false, true
	for _, d := range days {
		anyText = anyText || d.stats.hasText
		sameFill = sameFill && (isWhite(d.lab) || deltaE(d.lab, name.lab) <= sameColorDeltaE)
	}
	switch {
	case anyText:
		return RowEmployee
	case name.stats.hasText && sameFill && !isWhite(name.lab):
		return RowZone
	case !name.stats.hasText:
		return RowEmpty
	default:
		return RowEmployee
	}
}

func area(r image.Rectangle) int { return r.Dx() * r.Dy() }

// legendBlock picks the largest block to the right of the table that
// overlaps it vertically.
func legendBlock(blocks []image.Rectangle, table image.Rectangle) (image.Rectangle, bool) {
	var best image.Rectangle
	for _, b := range blocks {
		if b.Min.X >= table.Max.X && b.Min.Y < table.Max.Y && b.Max.Y > table.Min.Y && area(b) > area(best) {
			best = b
		}
	}
	return best, !best.Empty()
}

// legend reads the label/swatch rows of the legend block. The swatch is the
// colored cell without text; the label is the cell with text. A legend cut
// at the image edge closes at that edge.
func (r *raster) legend(block image.Rectangle) []LegendEntry {
	out := []LegendEntry{}
	hs := r.hLines(block)
	if len(hs) < 2 {
		return out
	}
	vs := r.vLines(image.Rect(block.Min.X, hs[0], block.Max.X, hs[len(hs)-1]))
	if len(vs) == 0 {
		return out
	}
	if vs[0]-block.Min.X >= minCell {
		vs = append([]int{block.Min.X}, vs...)
	}
	if block.Max.X-vs[len(vs)-1] >= minCell {
		vs = append(vs, block.Max.X)
	}
	for i := 0; i+1 < len(hs); i++ {
		if hs[i+1]-hs[i] < minCell {
			continue
		}
		var e LegendEntry
		found := false
		for c := 0; c+1 < len(vs); c++ {
			b := image.Rect(vs[c], hs[i], vs[c+1], hs[i+1])
			s := r.cell(b)
			switch {
			case s.hasText && e.Label.Empty():
				e.Label = b
			case !s.hasText && !found && !isWhite(s.color.lab()):
				e.Swatch, e.ColorHex, found = b, s.color.hex(), true
			}
		}
		if found {
			out = append(out, e)
		}
	}
	return out
}

// buildPalette returns white plus one reference color per active mutator: the
// legend swatch matched to it, or else its configured color. It sets the
// Mutator of the legend entries it matches.
func buildPalette(rules schedule.Rules, legend []LegendEntry) []swatch {
	var muts []swatch
	for _, m := range rules.Mutators {
		if c, ok := parseHex(m.ColorHex); m.Active && ok {
			muts = append(muts, swatch{code: m.Code, lab: c.lab()})
		}
	}
	legendLabs := make([]lab, len(legend))
	for i, e := range legend {
		c, _ := parseHex(e.ColorHex)
		legendLabs[i] = c.lab()
	}
	mutLabs := make([]lab, len(muts))
	for i, m := range muts {
		mutLabs[i] = m.lab
	}
	for i, j := range assign(legendLabs, mutLabs) {
		if j >= 0 {
			legend[i].Mutator = muts[j].code
			muts[j].lab = legendLabs[i]
		}
	}
	return append([]swatch{{code: "", lab: whiteLab}}, muts...)
}
