package workflow

import (
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

func withWarnings(ex store.Extraction, w ...string) store.Extraction {
	ex.Warnings = w
	return ex
}

// storedFrom maps a merged upload to its stored form, as the extract worker does.
func storedFrom(res review.Result) store.Extraction {
	ex := store.Extraction{Warnings: res.Warnings}
	for _, r := range res.Rows {
		row := store.UploadRow{
			Index: r.Index, Kind: r.Kind, RawName: r.RawName, ZoneName: r.ZoneName,
			ZoneID: r.ZoneID, EmployeeID: r.EmployeeID, Proposal: r.Proposal, Warnings: r.Warnings,
		}
		for _, c := range r.Cells {
			row.Cells = append(row.Cells, store.UploadCell{
				Day: int(c.Day), RawText: c.RawText, ColorHex: c.ColorHex, MutatorCode: c.MutatorCode,
				Confidence: c.Confidence, ParseError: c.ParseError, Warnings: c.Warnings,
			})
		}
		ex.Rows = append(ex.Rows, row)
	}
	return ex
}

// A clean, complete reading that goes through review.Merge is published by
// itself; without the grid (colors and mutators not read) it is not.
func TestAutoPublishableAfterMerge(t *testing.T) {
	cat := Catalog{
		Zones:     []store.Zone{{ID: 1, Name: "Zona 2", Active: true}},
		Employees: []store.Employee{{ID: 5, ZoneID: 1, DisplayName: "German", Active: true}},
	}
	rcat := review.Catalog{
		Zones:     []review.Zone{{ID: 1, Name: "Zona 2", Active: true}},
		Employees: []review.Employee{{ID: 5, ZoneID: 1, Name: "German", Active: true}},
	}
	grid := &extract.Grid{Columns: make([]int, extract.Days+2), Rows: []extract.Row{
		{Kind: extract.RowHeader}, {Kind: extract.RowZone}, {Kind: extract.RowEmployee},
	}}
	for d := range grid.Rows[2].Days {
		grid.Rows[2].Days[d].Confidence, grid.Rows[2].Days[d].HasText = 1, true
	}
	var days []string
	for d := 1; d <= extract.Days; d++ {
		days = append(days, schedule.Day(d).String())
	}
	read := &vision.Result{Days: days, Rows: []vision.Row{
		{Kind: vision.KindZone, Name: "Zona 2", Cells: make([]string, 7)},
		{Kind: vision.KindEmployee, Name: "German", Cells: []string{"D", "D", "D", "D", "D", "D", "D"}},
	}}
	week := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	rules := schedule.DefaultRules()

	res := review.Merge(grid, read, rcat, rules)
	if got, err := AutoPublishable(week, 1, storedFrom(res), cat, rules); err != nil || !got {
		t.Errorf("clean reading: AutoPublishable = %v, %v (warnings %q); want true", got, err, res.Warnings)
	}

	res = review.Merge(nil, read, rcat, rules)
	if got, err := AutoPublishable(week, 1, storedFrom(res), cat, rules); err != nil || got {
		t.Errorf("no grid: AutoPublishable = %v, %v; want false", got, err)
	}
}

// The web marks "Baja confianza" under LOW_CONFIDENCE (uploads.service.ts); the
// auto-publish check must use the same threshold.
func TestAutoPublishUsesTheWebLowConfidenceThreshold(t *testing.T) {
	if review.LowConfidence != 0.5 {
		t.Errorf("review.LowConfidence = %v, want 0.5 like LOW_CONFIDENCE in the web", review.LowConfidence)
	}
}

func TestAutoPublishable(t *testing.T) {
	zone := int64(1)
	emp := int64(5)
	cat := Catalog{
		Zones:     []store.Zone{{ID: zone, Name: "Zona 2", Active: true}, {ID: 2, Name: "Vieja"}},
		Employees: []store.Employee{{ID: emp, ZoneID: zone, DisplayName: "German", Active: true}},
	}
	full := 1.0
	cells := func() []store.UploadCell {
		var out []store.UploadCell
		for d := 1; d <= 7; d++ {
			out = append(out, store.UploadCell{Day: d, RawText: "D", Confidence: &full})
		}
		return out
	}
	row := func(mutate func(*store.UploadRow)) store.Extraction {
		r := store.UploadRow{Index: 1, Kind: "employee", RawName: "German", ZoneID: &zone, EmployeeID: &emp, Cells: cells()}
		if mutate != nil {
			mutate(&r)
		}
		return store.Extraction{Rows: []store.UploadRow{r}}
	}
	low := 0.3
	week := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		ex   store.Extraction
		want bool
	}{
		{"clean", row(nil), true},
		{"doubtful name", row(func(r *store.UploadRow) { r.Warnings = []string{review.NameDoubtWarning + " (lectura)"} }), false},
		{"row missing in the grid", row(func(r *store.UploadRow) { r.Warnings = []string{review.MissingInGridWarning + ": sin colores"} }), false},
		{"row missing in the text", row(func(r *store.UploadRow) { r.Warnings = []string{review.MissingInTextWarning + ": sin texto"} }), false},
		{"other row warnings do not count", row(func(r *store.UploadRow) { r.Warnings = []string{"Otra cosa"} }), true},
		{"cell warning", row(func(r *store.UploadRow) {
			r.Cells[4].Warnings = []string{"La celda tiene texto en la imagen pero no se leyó."}
		}), false},
		{"cell without confidence", row(func(r *store.UploadRow) { r.Cells[1].Confidence = nil }), false},
		{"cell without confidence corrected by the admin", row(func(r *store.UploadRow) {
			r.Cells[1].Confidence, r.Cells[1].CorrectedByAdmin = nil, true
		}), true},
		{"upload warning", withWarnings(row(nil), "Algo raro"), false},
		{"upload warning: no grid", withWarnings(row(nil), "No se detectó la cuadrícula de la imagen"), false},
		{"doubtful legend is informative", withWarnings(row(nil), review.LegendDoubtWarning+" (lectura con confianza 0.30): «X»."), true},
		{"doubtful legend with another warning", withWarnings(row(nil), review.LegendDoubtWarning+" (x)", "Otro"), false},
		{"proposal", row(func(r *store.UploadRow) { r.Proposal = review.ProposeEmployee }), false},
		{"low confidence", row(func(r *store.UploadRow) { r.Cells[2].Confidence = &low }), false},
		{"low confidence corrected by the admin", row(func(r *store.UploadRow) {
			r.Cells[2].Confidence, r.Cells[2].CorrectedByAdmin = &low, true
		}), true},
		{"parse error", row(func(r *store.UploadRow) { r.Cells[2].ParseError = "no se entiende" }), false},
		{"problem: no employee", row(func(r *store.UploadRow) { r.EmployeeID = nil }), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := AutoPublishable(week, 1, tc.ex, cat, schedule.DefaultRules())
			if err != nil || got != tc.want {
				t.Errorf("AutoPublishable = %v, %v; want %v", got, err, tc.want)
			}
		})
	}

	t.Run("rows of an inactive zone are ignored", func(t *testing.T) {
		ex := row(nil)
		old := int64(2)
		ex.Rows = append(ex.Rows, store.UploadRow{Index: 2, Kind: "employee", RawName: "Fulano", ZoneID: &old,
			Proposal: review.ProposeEmployee, Warnings: []string{review.NameDoubtWarning}, Cells: []store.UploadCell{{Day: 1, Confidence: &low}}})
		got, err := AutoPublishable(week, 1, ex, cat, schedule.DefaultRules())
		if err != nil || !got {
			t.Errorf("AutoPublishable = %v, %v; want true", got, err)
		}
		cat.IncludeInactiveZones = true
		if got, _ := AutoPublishable(week, 1, ex, cat, schedule.DefaultRules()); got {
			t.Error("with include_inactive_zones the same rows must block it")
		}
	})
}
