package schedule_test

import (
	"errors"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

func TestParseCell(t *testing.T) {
	rules := schedule.DefaultRules()
	tests := []struct {
		raw       string
		kind      schedule.Kind
		status    string
		start     string
		end       string
		tentative bool
	}{
		{raw: "D", kind: schedule.KindRest, status: "D"},
		{raw: "d ", kind: schedule.KindRest, status: "D"},
		{raw: "  d", kind: schedule.KindRest, status: "D"},
		{raw: "V", kind: schedule.KindStatus, status: "V"},
		{raw: "v", kind: schedule.KindStatus, status: "V"},
		{raw: "1-2", kind: schedule.KindWork, start: "13:00", end: "14:00"},
		{raw: "1/2", kind: schedule.KindWork, start: "13:00", end: "14:00"},
		{raw: "1 – 2", kind: schedule.KindWork, start: "13:00", end: "14:00"},
		{raw: "1—2", kind: schedule.KindWork, start: "13:00", end: "14:00"},
		{raw: "2-4", kind: schedule.KindWork, start: "14:00", end: "16:00"},
		{raw: "2:30", kind: schedule.KindWork, start: "14:30", end: "15:30", tentative: true},
		{raw: "1", kind: schedule.KindWork, start: "13:00", end: "14:00", tentative: true},
		{raw: "11-12:30", kind: schedule.KindWork, start: "11:00", end: "12:30"},
		{raw: "12-1:30", kind: schedule.KindWork, start: "12:00", end: "13:30"},
		{raw: "3:30-4:00", kind: schedule.KindWork, start: "15:30", end: "16:00"},
		{raw: " 12:30 - 2:00 ", kind: schedule.KindWork, start: "12:30", end: "14:00"},
		{raw: "7-8", kind: schedule.KindWork, start: "7:00", end: "8:00"},
		{raw: "6:00-6:30", kind: schedule.KindWork, start: "18:00", end: "18:30"},
		{raw: "13:00-14:00", kind: schedule.KindWork, start: "13:00", end: "14:00"},
	}
	for _, tc := range tests {
		t.Run(tc.raw, func(t *testing.T) {
			c, err := schedule.ParseCell(tc.raw, rules)
			if err != nil {
				t.Fatalf("ParseCell(%q): %v", tc.raw, err)
			}
			if c.Kind != tc.kind || c.Status.Code != tc.status {
				t.Fatalf("kind/status = %s/%q, want %s/%q", c.Kind, c.Status.Code, tc.kind, tc.status)
			}
			if tc.kind != schedule.KindWork {
				if c.Lunch != nil {
					t.Fatalf("status has lunch %+v", *c.Lunch)
				}
				return
			}
			if c.Lunch == nil {
				t.Fatal("no lunch")
			}
			if c.Lunch.Start.String() != tc.start || c.Lunch.End.String() != tc.end || c.Lunch.Tentative != tc.tentative {
				t.Errorf("lunch = %s-%s tentative=%v, want %s-%s tentative=%v",
					c.Lunch.Start, c.Lunch.End, c.Lunch.Tentative, tc.start, tc.end, tc.tentative)
			}
		})
	}
}

func TestParseCellInvalid(t *testing.T) {
	rules := schedule.DefaultRules()
	for _, raw := range []string{
		"", "   ", "4-3", "2-1", "3:30-3:30", "6-7", "1:75-2", "0-1", "25-26", "x", "1-2-3", "abc 1-2", "D 1-2", "1:5-2", "12:30-",
	} {
		t.Run(raw, func(t *testing.T) {
			_, err := schedule.ParseCell(raw, rules)
			var ce *schedule.CellError
			if !errors.As(err, &ce) {
				t.Fatalf("ParseCell(%q) err = %v, want *CellError", raw, err)
			}
			if ce.Raw != raw || ce.Reason == "" {
				t.Errorf("CellError = %+v", ce)
			}
		})
	}
}

func TestParseCellAMRange(t *testing.T) {
	rules := schedule.DefaultRules()
	rules.AMTo = 10 // 11 becomes afternoon
	c, err := schedule.ParseCell("11-12", rules)
	if err == nil {
		t.Fatalf("11-12 with AMTo=10 = %+v, want end-before-start error", c.Lunch)
	}
	c, err = schedule.ParseCell("10-11", rules)
	if err != nil || c.Lunch.Start.String() != "10:00" || c.Lunch.End.String() != "23:00" {
		t.Fatalf("10-11 = %+v, %v", c.Lunch, err)
	}
}

func TestParseCellCustomStatus(t *testing.T) {
	rules := schedule.DefaultRules()
	rules.Statuses = append(rules.Statuses,
		schedule.Status{Code: "INC", Name: "Incapacidad", CountsAsRest: true, Active: true},
		schedule.Status{Code: "C", Name: "Capacitación", HasLunch: true, Active: true},
		schedule.Status{Code: "X", Name: "Inactivo", Active: false},
	)
	c, err := schedule.ParseCell("inc", rules)
	if err != nil || c.Kind != schedule.KindRest || c.Status.Code != "INC" {
		t.Fatalf("inc = %+v, %v", c, err)
	}
	c, err = schedule.ParseCell("c 1-2", rules)
	if err != nil || c.Kind != schedule.KindStatus || c.Lunch == nil || c.Lunch.Start.String() != "13:00" {
		t.Fatalf("c 1-2 = %+v, %v", c, err)
	}
	if _, err := schedule.ParseCell("x", rules); err == nil {
		t.Fatal("inactive status x parsed")
	}
}

func TestClock(t *testing.T) {
	c, err := schedule.ParseClock("13:05")
	if err != nil || c != schedule.At(13, 5) || c.Short() != "1:05" || c.String() != "13:05" {
		t.Fatalf("ParseClock = %v %v", c, err)
	}
	if schedule.At(0, 0).Short() != "12:00" || schedule.At(12, 30).Short() != "12:30" {
		t.Error("Short at midnight/noon")
	}
	for _, s := range []string{"24:00", "9", "9:5", "a:00", "9:60"} {
		if _, err := schedule.ParseClock(s); err == nil {
			t.Errorf("ParseClock(%q) accepted", s)
		}
	}
	var back schedule.Clock
	b, _ := schedule.At(8, 30).MarshalText()
	if err := back.UnmarshalText(b); err != nil || back != schedule.At(8, 30) {
		t.Errorf("text round trip = %v %v", back, err)
	}
}
