package review_test

import (
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

func TestMergeFlagsDoubtfulDaysAndLegend(t *testing.T) {
	read := recorded(t)
	read.DayConfidence = []float64{0.9, 0.9, 0.2, 0.9, 0.9, 0.9, 0.9}
	sure, doubt := 0.9, 0.3
	read.Legend = []vision.LegendItem{{Label: "Descarga", Confidence: &doubt}, {Label: "Fondos", Confidence: &sure}}

	res := review.Merge(synthGrid(read), read, review.Catalog{}, schedule.DefaultRules())
	var days, legend int
	for _, w := range res.Warnings {
		if strings.Contains(w, "Día dudoso") && strings.Contains(w, "0.20") {
			days++
		}
		if strings.Contains(w, "Leyenda dudosa") && strings.Contains(w, "0.30") && strings.Contains(w, "Descarga") {
			legend++
		}
	}
	if days != 1 || legend != 1 {
		t.Errorf("warnings = %q, want one for the day and one for the legend", res.Warnings)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "Fondos") {
			t.Errorf("a sure legend label was flagged: %q", w)
		}
	}
}
