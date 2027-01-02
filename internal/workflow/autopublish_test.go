package workflow

import (
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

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
	cells := func() []store.UploadCell {
		var out []store.UploadCell
		for d := 1; d <= 7; d++ {
			out = append(out, store.UploadCell{Day: d, RawText: "D"})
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
		{"other warnings do not count", row(func(r *store.UploadRow) { r.Warnings = []string{"Otra cosa"} }), true},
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
