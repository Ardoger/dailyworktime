package schedule_test

import (
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

func TestNormalizeName(t *testing.T) {
	cases := map[string]string{
		"Emmanuel. O":      "emmanuel o",
		"emmanuel o":       "emmanuel o",
		"EMMANUEL.O":       "emmanuel o",
		"Andrea. V":        "andrea v",
		"  Ángel  Orozco ": "angel orozco",
		"ÁNGEL":            "angel",
		"Ángel O'Brien":    "angel o'brien",
		"Peña, Luis":       "pena luis",
		"...":              "",
	}
	for in, want := range cases {
		if got := schedule.NormalizeName(in); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", in, got, want)
		}
	}
}
