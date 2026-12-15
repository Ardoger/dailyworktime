package review_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

const (
	recordedPath = "../../testdata/vision/horario_ejemplo.json"
	// samplePath is local only (not in git): without it the tests use a
	// synthetic grid with the colors of the sample.
	samplePath = "../../testdata/horario_ejemplo.png"
)

// recorded returns the recorded Claude transcription of the sample (step 3).
func recorded(t *testing.T) *vision.Result {
	t.Helper()
	data, err := os.ReadFile(recordedPath)
	if err != nil {
		t.Fatal(err)
	}
	var r vision.Result
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

// zona2Colors are the mutators of Zona 2 in the sample, Monday first
// (PLAN 2.7 and the extract tests).
var zona2Colors = map[string][7]string{
	"Ángel":        {"", "", "", "descarga", "", "descarga", ""},
	"Emmanuel. O":  {"inventario", "etiquetas", "descarga", "", "descarga", "", ""},
	"Gustavo":      {"descarga", "", "", "", "descarga", "", ""},
	"Andrea. V":    {"fondos", "", "etiquetas", "etiquetas", "etiquetas", "etiquetas", "fondos"},
	"Fernando":     {"", "inventario", "descarga", "descarga", "", "", ""},
	"German":       {"", "descarga", "", "", "", "", ""},
	"Ángel Orozco": {"", "descarga", "", "", "", "", "descarga"},
}

// synthGrid builds what the extractor would find for the rows of r: a
// header, then one grid row per transcribed row, with the Zona 2 colors.
func synthGrid(r *vision.Result) *extract.Grid {
	rules := schedule.DefaultRules()
	g := &extract.Grid{Width: 1000, Height: 1000, Columns: []int{0, 100, 200, 300, 400, 500, 600, 700, 800}}
	g.Rows = append(g.Rows, extract.Row{Index: 0, Kind: extract.RowHeader})
	zone := ""
	for i, vr := range r.Rows {
		row := extract.Row{Index: i + 1, Name: extract.Cell{HasText: vr.Name != ""}}
		switch vr.Kind {
		case vision.KindZone:
			row.Kind, zone = extract.RowZone, vr.Name
		case vision.KindEmployee:
			row.Kind = extract.RowEmployee
		default:
			row.Kind = extract.RowEmpty
		}
		for d := range extract.Days {
			c := extract.Cell{Bounds: image.Rect(0, 0, 1, 1), ColorHex: "#FFFFFF", HasText: vr.Cells[d] != ""}
			if row.Kind == extract.RowEmployee {
				c.Confidence = 0.9
				if zone == "Zona 2" {
					if code := zona2Colors[vr.Name][d]; code != "" {
						m, _ := rules.Mutator(code)
						c.Mutator, c.ColorHex = code, m.ColorHex
					}
				}
			}
			row.Days[d] = c
		}
		g.Rows = append(g.Rows, row)
	}
	return g
}

// sampleGrid reads the grid of the sample image, or builds the synthetic one
// when the image is not here.
func sampleGrid(t *testing.T, r *vision.Result) *extract.Grid {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(samplePath))
	if errors.Is(err, fs.ErrNotExist) {
		t.Logf("%s is not here: using the synthetic grid", samplePath)
		return synthGrid(r)
	}
	if err != nil {
		t.Fatal(err)
	}
	img, err := extract.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	g, err := extract.GridExtractor{}.Extract(context.Background(), img, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func findRow(t *testing.T, rows []review.Row, zone, name string) review.Row {
	t.Helper()
	for _, r := range rows {
		if r.Kind == review.KindEmployee && r.ZoneName == zone && r.RawName == name {
			return r
		}
	}
	t.Fatalf("no row %q in %q", name, zone)
	return review.Row{}
}

func describeDay(c review.Cell) string {
	if c.ParseError != "" {
		return "error: " + c.ParseError
	}
	d := c.Draft
	entry, lunch := "—", "—"
	if d.Entry != nil {
		entry = d.Entry.String()
	}
	if d.Lunch != nil {
		lunch = d.Lunch.Start.Short() + " – " + d.Lunch.End.Short()
	}
	note := d.Note
	if note == "" {
		note = "—"
	}
	return fmt.Sprintf("%s | %s | %s | %s | %s", c.Day, c.RawText, entry, lunch, note)
}

func zoneConflicts(res review.Result, zone string) []string {
	var out []string
	for _, c := range res.Conflicts {
		if c.Zone == zone {
			out = append(out, fmt.Sprintf("%s | %s | %s", c.Day, c.Label(), c.Detail))
		}
	}
	return out
}

func diff(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestMergeSampleZona2 is the golden case of PLAN 2.7: the sample grid plus
// the recorded transcription give German's table and the 9 conflicts of
// Zona 2.
func TestMergeSampleZona2(t *testing.T) {
	read := recorded(t)
	res := review.Merge(sampleGrid(t, read), read, review.Catalog{}, schedule.DefaultRules())

	if len(res.Warnings) != 0 {
		t.Errorf("upload warnings = %q", res.Warnings)
	}
	if len(res.Rows) != len(read.Rows) {
		t.Fatalf("rows = %d, want %d", len(res.Rows), len(read.Rows))
	}

	german := findRow(t, res.Rows, "Zona 2", "German")
	var got []string
	for _, c := range german.Cells {
		got = append(got, describeDay(c))
	}
	diff(t, "German", got, []string{
		"Lunes | 1:30-2:30 | 9:00 | 1:30 – 2:30 | —",
		"Martes | 12:30-2:00 | 8:30 | 12:30 – 2:00 | Descarga",
		"Miércoles | 3:00-3:30 | 10:30 | 3:00 – 3:30 | Media hora de comida",
		"Jueves | D | — | — | Descanso (D)",
		"Viernes | D | — | — | Descanso (D)",
		"Sábado | 3:30-4:00 | 10:30 | 3:30 – 4:00 | Media hora de comida",
		"Domingo | 4:00-5:00 | 10:30 | 4:00 – 5:00 | —",
	})

	diff(t, "Zona 2 conflicts", zoneConflicts(res, "Zona 2"), []string{
		"Lunes | Comida (posible) | Andrea. V 2:30-3:30 y Fernando 2:30",
		"Martes | Comida | Fernando 1:00-2:00 y German 12:30-2:00",
		"Miércoles | Comida | Andrea. V 2:00-3:30 y German 3:00-3:30",
		"Jueves | Descansos | Ángel Orozco, Emmanuel. O y German (3 > 2)",
		"Viernes | Descansos | Ángel, Fernando y German (3 > 2)",
		"Sábado | Comida | Andrea. V 2:00-3:30 y Fernando 1:30-2:30",
		"Sábado | Comida | Andrea. V 2:00-3:30 y Gustavo 3:00-3:30",
		"Sábado | Comida | Ángel Orozco 3:30-4:00 y German 3:30-4:00",
		"Domingo | Comida | Ángel 12:00-1:00 y Ángel Orozco 11:00-12:30",
	})

	// Other reference cases of PLAN 2.7.
	emmanuel := findRow(t, res.Rows, "Zona 2", "Emmanuel. O")
	if d := emmanuel.Cells[0].Draft; d == nil || d.Kind != schedule.KindRest || d.Entry != nil {
		t.Errorf("Emmanuel lunes = %s, want a rest whatever its color", describeDay(emmanuel.Cells[0]))
	}
	angel := findRow(t, res.Rows, "Optica", "Ángel")
	if got := describeDay(angel.Cells[4]); !strings.Contains(got, "1:00 – 2:00") {
		t.Errorf("Ángel (Optica) viernes = %s", got)
	}
}

func TestMergeRowCountMismatch(t *testing.T) {
	read := recorded(t)
	grid := synthGrid(read)
	// The transcription misses the first of the two empty rows of Zona 2.
	short := *read
	short.Rows = slices.Delete(slices.Clone(read.Rows), 8, 9)

	res := review.Merge(grid, &short, review.Catalog{}, schedule.DefaultRules())
	if !slices.ContainsFunc(res.Warnings, func(w string) bool { return strings.Contains(w, "29 filas y el texto leído 28") }) {
		t.Errorf("warnings = %q, want the row count mismatch", res.Warnings)
	}
	if len(res.Rows) != 29 {
		t.Fatalf("rows = %d, want every row kept (29)", len(res.Rows))
	}
	var unread []review.Row
	for _, r := range res.Rows {
		if slices.ContainsFunc(r.Warnings, func(w string) bool { return strings.Contains(w, "no aparece en el texto leído") }) {
			unread = append(unread, r)
		}
	}
	if len(unread) != 1 || unread[0].Kind != review.KindEmpty {
		t.Errorf("rows flagged as missing from the text = %+v", unread)
	}
	// The rows after the gap keep their colors.
	luz := findRow(t, res.Rows, "Zona 1", "Luz")
	if luz.Cells[0].Confidence == nil {
		t.Error("Luz lost the grid after the gap")
	}
	if d := findRow(t, res.Rows, "Zona 2", "German").Cells[1].Draft; d == nil || d.MutatorCode != "descarga" {
		t.Errorf("German martes = %+v", d)
	}
}

func TestMergeWithoutGridOrText(t *testing.T) {
	read := recorded(t)
	rules := schedule.DefaultRules()

	res := review.Merge(nil, read, review.Catalog{}, rules)
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "cuadrícula") {
		t.Errorf("without grid: warnings = %q", res.Warnings)
	}
	if len(res.Rows) != len(read.Rows) || res.Rows[1].Cells[0].Confidence != nil {
		t.Errorf("without grid: %d rows, confidence %v", len(res.Rows), res.Rows[1].Cells[0].Confidence)
	}
	if n := len(zoneConflicts(res, "Zona 2")); n != 9 {
		t.Errorf("without grid: %d Zona 2 conflicts, want 9 (colors do not change lunches)", n)
	}

	res = review.Merge(synthGrid(read), nil, review.Catalog{}, rules)
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "texto") {
		t.Errorf("without text: warnings = %q", res.Warnings)
	}
	if len(res.Rows) != len(read.Rows) {
		t.Fatalf("without text: %d rows", len(res.Rows))
	}
	cell := res.Rows[1].Cells[0]
	if cell.RawText != "" || cell.ParseError == "" || cell.Draft != nil || cell.Confidence == nil {
		t.Errorf("without text: cell = %+v", cell)
	}
}

func TestMergeFlagsDoubtfulText(t *testing.T) {
	read := recorded(t)
	sure, doubt := 0.95, 0.3
	for i := range read.Rows {
		read.Rows[i].NameConfidence = &sure
		read.Rows[i].CellConfidence = []float64{sure, sure, sure, sure, sure, sure, sure}
	}
	read.Rows[6].NameConfidence = &doubt   // German
	read.Rows[6].CellConfidence[1] = doubt // Tuesday, on a sure color
	read.Rows[6].CellConfidence[2] = doubt // Wednesday
	grid := synthGrid(read)
	grid.Rows[7].Days[2].Confidence = 0.1 // Wednesday's color is even less sure

	res := review.Merge(grid, read, review.Catalog{}, schedule.DefaultRules())
	german := findRow(t, res.Rows, "Zona 2", "German")
	has := func(ws []string, want string) bool {
		return slices.ContainsFunc(ws, func(w string) bool { return strings.Contains(w, want) })
	}
	if !has(german.Warnings, "Nombre dudoso") {
		t.Errorf("German warnings = %q", german.Warnings)
	}
	tue, wed, mon := german.Cells[1], german.Cells[2], german.Cells[0]
	if !has(tue.Warnings, "Texto dudoso") || tue.Confidence == nil || *tue.Confidence != doubt {
		t.Errorf("Tuesday = %v %q, want the text's low confidence", tue.Confidence, tue.Warnings)
	}
	if !has(wed.Warnings, "Texto dudoso") || !has(wed.Warnings, "Color dudoso") || wed.Confidence == nil || *wed.Confidence != 0.1 {
		t.Errorf("Wednesday = %v %q, want the lower confidence and both warnings", wed.Confidence, wed.Warnings)
	}
	if len(mon.Warnings) != 0 || mon.Confidence == nil || *mon.Confidence != grid.Rows[7].Days[0].Confidence {
		t.Errorf("Monday = %v %q, want the color's confidence and no warning", mon.Confidence, mon.Warnings)
	}
}

func TestMergeFlagsColumnsAndColors(t *testing.T) {
	read := recorded(t)
	grid := synthGrid(read)
	grid.Rows[7].Days[2].Confidence = 0.2 // German, Wednesday
	grid.Columns = grid.Columns[:8]
	other := *read
	other.Days = slices.Clone(read.Days)
	other.Days[2] = "Feriado"

	res := review.Merge(grid, &other, review.Catalog{}, schedule.DefaultRules())
	for _, want := range []string{"columnas de día", "La columna 3 dice «Feriado»"} {
		if !slices.ContainsFunc(res.Warnings, func(w string) bool { return strings.Contains(w, want) }) {
			t.Errorf("warnings = %q, want %q", res.Warnings, want)
		}
	}
	german := findRow(t, res.Rows, "Zona 2", "German")
	if !slices.ContainsFunc(german.Cells[2].Warnings, func(w string) bool { return strings.Contains(w, "Color dudoso") }) {
		t.Errorf("German miércoles warnings = %q", german.Cells[2].Warnings)
	}
	if len(german.Cells[0].Warnings) != 0 {
		t.Errorf("German lunes warnings = %q", german.Cells[0].Warnings)
	}
}

func ptr(v int64) *int64 { return &v }

func TestMergeMatchesNames(t *testing.T) {
	read := recorded(t)
	cat := review.Catalog{
		Zones: []review.Zone{
			{ID: 1, Name: "Zona 2", Active: true},
			{ID: 3, Name: "Óptica", Active: true},
			{ID: 4, Name: "Telefonia", Active: true},
		},
		Employees: []review.Employee{
			{ID: 10, ZoneID: 1, Name: "Ángel", Active: true},
			{ID: 11, ZoneID: 3, Name: "Ángel", Active: true},
			{ID: 12, ZoneID: 1, Name: "Emmanuel", Aliases: []string{"Emmanuel O"}, Active: true},
			{ID: 13, ZoneID: 1, Name: "German", Active: true},
			{ID: 14, ZoneID: 1, Name: "Andrea", Aliases: []string{"ANDREA.V"}, Active: true},
			{ID: 15, ZoneID: 1, Name: "Ángel Orozco", Active: true},
			{ID: 16, ZoneID: 4, Name: "Ricardo", Active: true},
		},
	}
	res := review.Merge(synthGrid(read), read, cat, schedule.DefaultRules())

	cases := []struct {
		zone, name string
		want       *int64
		proposal   string
	}{
		{"Zona 2", "Ángel", ptr(10), ""},
		{"Óptica", "Ángel", ptr(11), ""},
		{"Zona 2", "Emmanuel. O", ptr(12), ""},
		{"Zona 2", "Andrea. V", ptr(14), ""},
		{"Zona 2", "German", ptr(13), ""},
		{"Zona 2", "Ángel Orozco", ptr(15), ""},
		{"Telefonia", "Ricardo", ptr(16), ""},
		{"Zona 2", "Gustavo", nil, review.ProposeEmployee},
		// Zona 1 is not in the catalog: its Ricardo is not the Telefonia one.
		{"Zona 1", "Ricardo", nil, review.ProposeEmployee},
	}
	for _, c := range cases {
		r := findRow(t, res.Rows, c.zone, c.name)
		switch {
		case c.want == nil && r.EmployeeID != nil, c.want != nil && (r.EmployeeID == nil || *r.EmployeeID != *c.want):
			t.Errorf("%s/%s: employee = %v, want %v", c.zone, c.name, r.EmployeeID, c.want)
		case r.Proposal != c.proposal:
			t.Errorf("%s/%s: proposal = %q, want %q", c.zone, c.name, r.Proposal, c.proposal)
		}
		if c.proposal == review.ProposeEmployee &&
			!slices.ContainsFunc(r.Warnings, func(w string) bool { return strings.Contains(w, "Colaborador nuevo: «"+c.name+"»") }) {
			t.Errorf("%s/%s: warnings = %q", c.zone, c.name, r.Warnings)
		}
	}

	zones := map[string]review.Row{}
	for _, r := range res.Rows {
		if r.Kind == review.KindZone {
			zones[r.RawName] = r
		}
	}
	if z := zones["Optica"]; z.ZoneID == nil || *z.ZoneID != 3 || z.ZoneName != "Óptica" || z.Proposal != "" {
		t.Errorf("Optica row = %+v", z)
	}
	if z := zones["Zona 1"]; z.ZoneID != nil || z.Proposal != review.ProposeZone || len(z.Warnings) == 0 {
		t.Errorf("Zona 1 row = %+v", z)
	}

	// Conflicts use the catalog names.
	got := zoneConflicts(res, "Zona 2")
	if len(got) != 9 || !strings.Contains(got[0], "Andrea 2:30-3:30 y Fernando 2:30") {
		t.Errorf("Zona 2 conflicts = %q", got)
	}
	for _, c := range res.Conflicts {
		if c.Zone == "Zona 2" && (c.ZoneID == nil || *c.ZoneID != 1) {
			t.Errorf("conflict %+v without the zone id", c)
		}
	}
}

func TestMergeKeepsUntrustedText(t *testing.T) {
	const xss = "<img src=x onerror=alert(1)>"
	const sqlish = "'; DROP TABLE upload_rows; --"
	read := &vision.Result{
		Days: []string{"Lunes", "Martes", "Miércoles", "Jueves", "Viernes", "Sabado", "Domingo"},
		Rows: []vision.Row{
			{Kind: vision.KindZone, Name: "Zona 2", Cells: make([]string, 7)},
			{Kind: vision.KindEmployee, Name: xss, Cells: []string{"D", sqlish, "<script>alert(1)</script>", "1-2", "D", "1-2", "1-2"}},
			{Kind: vision.KindEmployee, Name: "Ana\x00\u202e", Cells: []string{"D", "D", "D", "D", "D", "D", "D"}},
		},
	}
	res := review.Merge(synthGrid(read), read, review.Catalog{}, schedule.DefaultRules())

	r := res.Rows[1]
	if r.RawName != xss || r.Proposal != review.ProposeEmployee {
		t.Errorf("row = %q proposal %q, want the name kept literally and proposed", r.RawName, r.Proposal)
	}
	if !slices.ContainsFunc(r.Warnings, func(w string) bool { return strings.Contains(w, xss) }) {
		t.Errorf("warnings = %q, want the literal name in the proposal", r.Warnings)
	}
	for _, d := range []int{1, 2} {
		c := r.Cells[d]
		if c.RawText != read.Rows[1].Cells[d] || c.ParseError == "" || c.Draft != nil {
			t.Errorf("cell %d = %+v, want the text kept and a parse error", d, c)
		}
	}
	if d := r.Cells[3].Draft; d == nil || d.Lunch == nil {
		t.Errorf("cell 1-2 = %+v", r.Cells[3])
	}

	ana := res.Rows[2]
	if ana.RawName != "Ana" {
		t.Errorf("control characters: name = %q", ana.RawName)
	}
	if !slices.ContainsFunc(ana.Warnings, func(w string) bool { return strings.Contains(w, "caracteres de control") }) {
		t.Errorf("warnings = %q", ana.Warnings)
	}
}
