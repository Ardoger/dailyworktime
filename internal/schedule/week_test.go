package schedule_test

import (
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

func TestWeekFor(t *testing.T) {
	rules := schedule.DefaultRules()
	mx, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		at         time.Time
		start, end string
	}{
		{"Sunday 17:00", time.Date(2026, 12, 13, 17, 0, 0, 0, mx), "2026-12-07", "2026-12-13"},
		{"Sunday 19:59", time.Date(2026, 12, 13, 19, 59, 59, 0, mx), "2026-12-07", "2026-12-13"},
		{"Sunday 20:00", time.Date(2026, 12, 13, 20, 0, 0, 0, mx), "2026-12-14", "2026-12-20"},
		{"Monday", time.Date(2026, 12, 14, 0, 0, 0, 0, mx), "2026-12-14", "2026-12-20"},
		{"Tuesday", time.Date(2026, 12, 15, 9, 0, 0, 0, mx), "2026-12-14", "2026-12-20"},
		{"Saturday late", time.Date(2026, 12, 19, 23, 59, 0, 0, mx), "2026-12-14", "2026-12-20"},
		// 02:30 UTC on Monday 14 is still Sunday 13 at 20:30 in Mexico City.
		{"UTC input after cutoff", time.Date(2026, 12, 14, 2, 30, 0, 0, time.UTC), "2026-12-14", "2026-12-20"},
		// 01:00 UTC on Monday 14 is Sunday 13 at 19:00 in Mexico City.
		{"UTC input before cutoff", time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC), "2026-12-07", "2026-12-13"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, err := schedule.WeekFor(tc.at, rules)
			if err != nil {
				t.Fatal(err)
			}
			if got := w.Start.Format(time.DateOnly); got != tc.start {
				t.Errorf("start = %s, want %s", got, tc.start)
			}
			if got := w.End().Format(time.DateOnly); got != tc.end {
				t.Errorf("end = %s, want %s", got, tc.end)
			}
			if w.Start.Location().String() != "America/Mexico_City" || w.Start.Hour() != 0 {
				t.Errorf("start = %v", w.Start)
			}
		})
	}
}

func TestWeekForConfigurable(t *testing.T) {
	rules := schedule.DefaultRules()
	rules.WeekCutoff = schedule.At(12, 0)
	rules.Timezone = "UTC"
	w, err := schedule.WeekFor(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC), rules)
	if err != nil || w.Start.Format(time.DateOnly) != "2026-12-14" {
		t.Errorf("cutoff 12:00 = %v, %v", w.Start, err)
	}
	if w.Date(schedule.Wednesday).Format(time.DateOnly) != "2026-12-16" {
		t.Errorf("Wednesday = %v", w.Date(schedule.Wednesday))
	}
	rules.Timezone = "Nowhere/Invalid"
	if _, err := schedule.WeekFor(time.Now(), rules); err == nil {
		t.Error("invalid time zone accepted")
	}
}
