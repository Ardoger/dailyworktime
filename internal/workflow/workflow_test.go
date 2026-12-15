package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

var monday = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

func catalog() Catalog {
	return Catalog{
		Zones: []store.Zone{{ID: 1, Name: "Zona 2", Active: true}},
		Employees: []store.Employee{
			{ID: 10, ZoneID: 1, DisplayName: "German", Active: true},
			{ID: 11, ZoneID: 1, DisplayName: "Andrea", Active: true},
			{ID: 12, ZoneID: 1, DisplayName: "Baja", Active: false},
		},
		Mutators: []store.Mutator{{ID: 5, Code: "descarga", Name: "Descarga", Active: true}},
		Statuses: []store.CellStatus{{ID: 1, Code: "D", Name: "Descanso", Active: true}},
	}
}

func cells(texts ...string) []store.UploadCell {
	out := make([]store.UploadCell, len(texts))
	for i, s := range texts {
		out[i] = store.UploadCell{Day: i + 1, RawText: s}
	}
	return out
}

func employeeRow(index int, id int64, name string, cs []store.UploadCell) store.UploadRow {
	return store.UploadRow{Index: index, Kind: "employee", RawName: name, EmployeeID: &id, Cells: cs}
}

// germanWeek is the reference week of PLAN 2.7: the Tuesday is orange.
func germanWeek() []store.UploadCell {
	cs := cells("1:30-2:30", "12:30-2:00", "3:00-3:30", "D", "D", "3:30-4:00", "4:00-5:00")
	cs[1].MutatorCode = "descarga"
	return cs
}

func TestBuildGermanWeekWithTheCurrentRules(t *testing.T) {
	ex := store.Extraction{Rows: []store.UploadRow{{Index: 0, Kind: "zone"}, employeeRow(1, 10, "German", germanWeek())}}
	upload := int64(7)
	rules := schedule.DefaultRules()
	ns, problems, err := Build(monday, &upload, ex, catalog(), rules)
	if err != nil || len(problems) != 0 {
		t.Fatalf("Build = %v, %v", problems, err)
	}
	if ns.UploadID == nil || *ns.UploadID != 7 || !ns.WeekStart.Equal(monday) || len(ns.Days) != 7 || len(ns.Conflicts) != 0 {
		t.Fatalf("schedule = %+v", ns)
	}
	want := []struct {
		entry *int
		note  string
	}{
		{new(540), ""}, {new(510), "Descarga"}, {new(630), "Media hora de comida"}, {nil, "Descanso (D)"},
		{nil, "Descanso (D)"}, {new(630), "Media hora de comida"}, {new(630), ""},
	}
	for i, w := range want {
		d := ns.Days[i]
		if d.EmployeeID != 10 || d.ZoneID != 1 || !d.Date.Equal(monday.AddDate(0, 0, i)) || d.Note != w.note {
			t.Errorf("day %d = %+v", i+1, d)
		}
		if (d.Entry == nil) != (w.entry == nil) || (d.Entry != nil && *d.Entry != *w.entry) {
			t.Errorf("day %d entry = %v, want %v", i+1, d.Entry, w.entry)
		}
	}
	if d := ns.Days[1]; d.MutatorID == nil || *d.MutatorID != 5 || d.MutatorCode != "descarga" || d.RawText != "12:30-2:00" {
		t.Errorf("Tuesday = %+v", d)
	}
	if d := ns.Days[3]; d.Kind != "rest" || d.StatusID == nil || *d.StatusID != 1 || d.StatusCode != "D" || d.LunchStart != nil {
		t.Errorf("Thursday = %+v", d)
	}

	// The copy of the rules reads back as the rules it was made from.
	var back schedule.Rules
	if err := json.Unmarshal(ns.Rules, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, rules) {
		t.Errorf("snapshot differs from the rules:\n got %+v\nwant %+v", back, rules)
	}
}

func TestBuildFindsTheConflictsOfEachZone(t *testing.T) {
	ex := store.Extraction{Rows: []store.UploadRow{
		employeeRow(1, 10, "German", cells("1:30-2:30", "D", "D", "D", "D", "D", "D")),
		employeeRow(2, 11, "Andrea", cells("2-3", "D", "D", "D", "D", "D", "D")),
	}}
	ns, problems, err := Build(monday, nil, ex, catalog(), schedule.DefaultRules())
	if err != nil || len(problems) != 0 {
		t.Fatalf("Build = %v, %v", problems, err)
	}
	if len(ns.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want the Monday overlap", ns.Conflicts)
	}
	c := ns.Conflicts[0]
	if c.ZoneID == nil || *c.ZoneID != 1 || c.ZoneName != "Zona 2" || c.Kind != "lunch_overlap" || c.Possible ||
		!c.Date.Equal(monday) || !reflect.DeepEqual(c.EmployeeIDs, []int64{11, 10}) {
		t.Errorf("conflict = %+v", c)
	}
}

func TestBuildReportsWhatKeepsTheUploadFromBeingPublished(t *testing.T) {
	good := cells("D", "D", "D", "D", "D", "D", "D")
	bad := cells("D", "hola", "D", "D", "D", "D", "D")
	for _, tc := range []struct {
		name string
		rows []store.UploadRow
		want string
	}{
		{"no rows", nil, "no tiene colaboradores"},
		{"only a zone", []store.UploadRow{{Index: 0, Kind: "zone"}}, "no tiene colaboradores"},
		{"unassigned", []store.UploadRow{{Index: 2, Kind: "employee", RawName: "Nuevo", Cells: good}}, "Fila 3 («Nuevo»): asigna"},
		{"unknown", []store.UploadRow{employeeRow(0, 99, "X", good)}, "ya no existe"},
		{"inactive", []store.UploadRow{employeeRow(0, 12, "Baja", good)}, "Baja está inactivo"},
		{"duplicate", []store.UploadRow{employeeRow(0, 10, "German", good), employeeRow(1, 10, "German", good)}, "German ya está en la fila 1"},
		{"unreadable", []store.UploadRow{employeeRow(0, 10, "German", bad)}, "Martes"},
		{"missing cells", []store.UploadRow{employeeRow(0, 10, "German", good[:5])}, "tiene 5 celdas"},
		{"unknown mutator", []store.UploadRow{employeeRow(0, 10, "German", withMutator(cells("1-2", "D", "D", "D", "D", "D", "D"), "nope"))}, "mutador"},
	} {
		ns, problems, err := Build(monday, nil, store.Extraction{Rows: tc.rows}, catalog(), schedule.DefaultRules())
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), tc.want) {
			t.Errorf("%s: problems = %q, want one with %q", tc.name, problems, tc.want)
		}
		if len(ns.Days) != 0 {
			t.Errorf("%s: a schedule was built despite the problems", tc.name)
		}
	}
}

func withMutator(cs []store.UploadCell, code string) []store.UploadCell {
	out := append([]store.UploadCell(nil), cs...)
	out[0].MutatorCode = code
	return out
}

func TestRedraftRecomputesTheDraftAndKeepsTheRest(t *testing.T) {
	conf := 0.4
	ex := store.Extraction{
		Warnings: []string{"aviso de la imagen"},
		Rows: []store.UploadRow{
			{Index: 0, Kind: "zone", RawName: "Zona 2", ZoneName: "Zona 2", Warnings: []string{"aviso de fila"}},
			{Index: 1, Kind: "employee", RawName: "german", ZoneName: "Zona 2", EmployeeID: new(int64(10)), Cells: germanWeek()},
			{Index: 2, Kind: "employee", RawName: "Andrea", ZoneName: "Zona 2", EmployeeID: new(int64(11)), Cells: cells("D", "1-2", "D", "D", "D", "D", "D")},
		},
	}
	ex.Rows[1].Cells[1].Confidence = &conf
	ex.Rows[1].Cells[1].CorrectedByAdmin = true
	ex.Rows[1].Cells[1].Warnings = []string{"aviso de celda"}
	ex.Rows[1].Cells[2].RawText = "no es una hora"

	Redraft(&ex, Names(catalog().Employees), schedule.DefaultRules())

	tue := ex.Rows[1].Cells[1]
	if tue.Entry == nil || *tue.Entry != 510 || tue.Note != "Descarga" || tue.DraftKind != "work" || !tue.CorrectedByAdmin ||
		tue.Confidence == nil || *tue.Confidence != conf || !reflect.DeepEqual(tue.Warnings, []string{"aviso de celda"}) {
		t.Errorf("German martes = %+v", tue)
	}
	if wed := ex.Rows[1].Cells[2]; wed.ParseError == "" || wed.Entry != nil || wed.DraftKind != "" {
		t.Errorf("German miércoles = %+v, want a parse error", wed)
	}
	if len(ex.Conflicts) != 1 || ex.Conflicts[0].Day != 2 || ex.Conflicts[0].Kind != "lunch_overlap" ||
		!strings.Contains(ex.Conflicts[0].Detail, "German") || !strings.Contains(ex.Conflicts[0].Detail, "Andrea") {
		t.Errorf("conflicts = %+v", ex.Conflicts)
	}
	if !reflect.DeepEqual(ex.Warnings, []string{"aviso de la imagen"}) || ex.Rows[0].Warnings[0] != "aviso de fila" ||
		ex.Rows[1].RawName != "german" || *ex.Rows[1].EmployeeID != 10 {
		t.Errorf("what the correction does not touch changed: %+v", ex)
	}
}
