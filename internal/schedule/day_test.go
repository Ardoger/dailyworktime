package schedule_test

import (
	"errors"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

type dayCase struct {
	name    string
	day     schedule.Day
	text    string
	mutator string
	kind    schedule.Kind
	entry   string // "" when the person does not work
	lunch   string // Lunch.Text(), "" when none
	note    string
}

func checkDay(t *testing.T, rules schedule.Rules, tc dayCase) {
	t.Helper()
	r, err := schedule.Evaluate(tc.day, schedule.CellInput{Text: tc.text, MutatorCode: tc.mutator}, rules)
	if err != nil {
		t.Fatalf("Evaluate(%s, %q, %q): %v", tc.day, tc.text, tc.mutator, err)
	}
	entry, lunch := "", ""
	if r.Entry != nil {
		entry = r.Entry.String()
	}
	if r.Lunch != nil {
		lunch = r.Lunch.Text()
	}
	if r.Day != tc.day || r.Kind != tc.kind || entry != tc.entry || lunch != tc.lunch || r.Note != tc.note {
		t.Errorf("got day=%s kind=%s entry=%q lunch=%q note=%q; want day=%s kind=%s entry=%q lunch=%q note=%q",
			r.Day, r.Kind, entry, lunch, r.Note, tc.day, tc.kind, tc.entry, tc.lunch, tc.note)
	}
}

// German (Zona 2) from PLAN 2.7.
func TestGermanGolden(t *testing.T) {
	rules := schedule.DefaultRules()
	for _, tc := range []dayCase{
		{day: schedule.Monday, text: "1:30-2:30", kind: schedule.KindWork, entry: "9:00", lunch: "1:30-2:30"},
		{day: schedule.Tuesday, text: "12:30-2:00", mutator: "descarga", kind: schedule.KindWork, entry: "8:30", lunch: "12:30-2:00", note: "Descarga"},
		{day: schedule.Wednesday, text: "3:00-3:30", kind: schedule.KindWork, entry: "10:30", lunch: "3:00-3:30", note: "Media hora de comida"},
		{day: schedule.Thursday, text: "D", kind: schedule.KindRest, note: "Descanso (D)"},
		{day: schedule.Friday, text: "D", kind: schedule.KindRest, note: "Descanso (D)"},
		{day: schedule.Saturday, text: "3:30-4:00", kind: schedule.KindWork, entry: "10:30", lunch: "3:30-4:00", note: "Media hora de comida"},
		{day: schedule.Sunday, text: "4:00-5:00", kind: schedule.KindWork, entry: "10:30", lunch: "4:00-5:00"},
	} {
		t.Run(tc.day.String(), func(t *testing.T) { checkDay(t, rules, tc) })
	}
}

func TestEvaluateRules(t *testing.T) {
	rules := schedule.DefaultRules()
	for _, tc := range []dayCase{
		{name: "D with color ignores mutator", day: schedule.Monday, text: "D", mutator: "inventario", kind: schedule.KindRest, note: "Descanso (D)"},
		{name: "V vacation", day: schedule.Monday, text: "v", mutator: "descarga", kind: schedule.KindStatus, note: "Vacaciones (V)"},
		{name: "Pase with short lunch", day: schedule.Tuesday, text: "3:00-3:30", mutator: "pase", kind: schedule.KindWork, entry: "10:30", lunch: "3:00-3:30", note: "Pase"},
		{name: "short lunch plus Descarga", day: schedule.Tuesday, text: "3:00-3:30", mutator: "descarga", kind: schedule.KindWork, entry: "10:00", lunch: "3:00-3:30", note: "Descarga"},
		{name: "Optica 1/2", day: schedule.Friday, text: "1/2", kind: schedule.KindWork, entry: "9:00", lunch: "1:00-2:00"},
		{name: "Jessica 2-4", day: schedule.Wednesday, text: "2-4", kind: schedule.KindWork, entry: "9:00", lunch: "2:00-4:00"},
		{name: "Fernando Inventario", day: schedule.Tuesday, text: "1-2", mutator: "inventario", kind: schedule.KindWork, entry: "8:00", lunch: "1:00-2:00", note: "Inventario"},
		{name: "Etiquetas", day: schedule.Tuesday, text: "2:00-3:30", mutator: "etiquetas", kind: schedule.KindWork, entry: "8:30", lunch: "2:00-3:30", note: "Etiquetas"},
		{name: "Fondos", day: schedule.Monday, text: "2:30-3:30", mutator: "Fondos", kind: schedule.KindWork, entry: "9:00", lunch: "2:30-3:30", note: "Fondos"},
		{name: "tentative uses normal entry", day: schedule.Monday, text: "2:30", kind: schedule.KindWork, entry: "9:00", lunch: "2:30"},
		{name: "tentative of short length still normal", day: schedule.Monday, text: "3", kind: schedule.KindWork, entry: "9:00", lunch: "3:00"},
		{name: "Sunday normal", day: schedule.Sunday, text: "12:00-1:00", kind: schedule.KindWork, entry: "10:30", lunch: "12:00-1:00"},
		{name: "Sunday short", day: schedule.Sunday, text: "3:00-3:30", kind: schedule.KindWork, entry: "11:30", lunch: "3:00-3:30", note: "Media hora de comida"},
		{name: "Sunday short plus Inventario", day: schedule.Sunday, text: "3:00-3:30", mutator: "inventario", kind: schedule.KindWork, entry: "10:30", lunch: "3:00-3:30", note: "Inventario"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkDay(t, rules, tc) })
	}
}

func TestEvaluateConfigurable(t *testing.T) {
	rules := schedule.DefaultRules()
	rules.Entries[schedule.Monday-1] = schedule.DayEntry{Normal: schedule.At(8, 0), ShortLunch: schedule.At(9, 15)}
	rules.ShortLunchMinutes = 45
	rules.Mutators[0].EntryOffsetMin = -15
	rules.Mutators = append(rules.Mutators, schedule.Mutator{Code: "nuevo", Name: "Nuevo", ColorHex: "#123456", EntryOffsetMin: 30, Active: true})
	rules.Mutators[3].Active = false // pase
	for _, tc := range []dayCase{
		{name: "custom entries", day: schedule.Monday, text: "1-2", kind: schedule.KindWork, entry: "8:00", lunch: "1:00-2:00"},
		{name: "custom short lunch", day: schedule.Monday, text: "1:00-1:45", kind: schedule.KindWork, entry: "9:15", lunch: "1:00-1:45", note: "Comida corta (45 min)"},
		{name: "30 min no longer short", day: schedule.Monday, text: "1:00-1:30", kind: schedule.KindWork, entry: "8:00", lunch: "1:00-1:30"},
		{name: "custom offset", day: schedule.Monday, text: "1-2", mutator: "descarga", kind: schedule.KindWork, entry: "7:45", lunch: "1:00-2:00", note: "Descarga"},
		{name: "new mutator", day: schedule.Tuesday, text: "1-2", mutator: "nuevo", kind: schedule.KindWork, entry: "9:30", lunch: "1:00-2:00", note: "Nuevo"},
		{name: "inactive mutator ignored", day: schedule.Tuesday, text: "1-2", mutator: "pase", kind: schedule.KindWork, entry: "9:00", lunch: "1:00-2:00"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkDay(t, rules, tc) })
	}
}

func TestEvaluateErrors(t *testing.T) {
	rules := schedule.DefaultRules()
	var ce *schedule.CellError
	if _, err := schedule.Evaluate(schedule.Monday, schedule.CellInput{Text: "1-2", MutatorCode: "verde"}, rules); !errors.As(err, &ce) {
		t.Errorf("unknown mutator err = %v", err)
	}
	if _, err := schedule.Evaluate(schedule.Monday, schedule.CellInput{Text: "4-3"}, rules); !errors.As(err, &ce) {
		t.Errorf("invalid range err = %v", err)
	}
	if _, err := schedule.Evaluate(schedule.Day(8), schedule.CellInput{Text: "1-2"}, rules); err == nil {
		t.Error("day 8 accepted")
	}
}

func TestRulesValidate(t *testing.T) {
	if err := schedule.DefaultRules().Validate(); err != nil {
		t.Fatalf("default rules invalid: %v", err)
	}
	bad := []func(*schedule.Rules){
		func(r *schedule.Rules) { r.ShortLunchMinutes = 0 },
		func(r *schedule.Rules) { r.TentativeLunchMinutes = -1 },
		func(r *schedule.Rules) { r.RestLimit = -1 },
		func(r *schedule.Rules) { r.ZoneRestLimits = map[string]int{"Zona 1": -1} },
		func(r *schedule.Rules) { r.AMFrom, r.AMTo = 9, 8 },
		func(r *schedule.Rules) { r.AMTo = 12 },
		func(r *schedule.Rules) { r.Mutators[1].Code = "DESCARGA" },
		func(r *schedule.Rules) { r.Mutators[0].ColorHex = "naranja" },
		func(r *schedule.Rules) { r.Mutators[0].EntryOffsetMin = 13 * 60 },
		func(r *schedule.Rules) { r.Statuses[1].Code = "d" },
		func(r *schedule.Rules) { r.Statuses[1].Code = "1" },
		func(r *schedule.Rules) { r.Timezone = "Mars/Olympus" },
		func(r *schedule.Rules) { r.WeekCutoff = schedule.At(24, 0) },
		func(r *schedule.Rules) { r.Entries[6].Normal = -1 },
	}
	for i, mutate := range bad {
		r := schedule.DefaultRules()
		mutate(&r)
		if r.Validate() == nil {
			t.Errorf("case %d: invalid rules accepted", i)
		}
	}
}

func TestDefaultRules(t *testing.T) {
	r := schedule.DefaultRules()
	for d := schedule.Monday; d <= schedule.Saturday; d++ {
		if e := r.Entry(d); e.Normal != schedule.At(9, 0) || e.ShortLunch != schedule.At(10, 30) {
			t.Errorf("%s entries = %+v", d, e)
		}
	}
	if e := r.Entry(schedule.Sunday); e.Normal != schedule.At(10, 30) || e.ShortLunch != schedule.At(11, 30) {
		t.Errorf("Sunday entries = %+v", e)
	}
	if r.ShortLunchMinutes != 30 || r.TentativeLunchMinutes != 60 || r.RestLimit != 2 || r.AMFrom != 7 || r.AMTo != 11 ||
		r.Timezone != "America/Mexico_City" || r.WeekCutoff != schedule.At(20, 0) {
		t.Errorf("defaults = %+v", r)
	}
	d, ok := r.Status("D")
	v, okV := r.Status("V")
	if !ok || !d.CountsAsRest || !okV || v.CountsAsRest || v.HasLunch {
		t.Errorf("statuses = %+v", r.Statuses)
	}
	want := map[string]int{"descarga": -30, "etiquetas": -30, "inventario": -60, "pase": 0, "fondos": 0}
	for code, off := range want {
		if m, ok := r.Mutator(code); !ok || m.EntryOffsetMin != off {
			t.Errorf("mutator %s = %+v", code, m)
		}
	}
}
