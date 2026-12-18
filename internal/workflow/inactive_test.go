package workflow

import (
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// withInactiveZone adds an inactive zone with two employees to the catalog.
func withInactiveZone() Catalog {
	cat := catalog()
	cat.Zones = append(cat.Zones, store.Zone{ID: 2, Name: "Optica", Active: false})
	cat.Employees = append(cat.Employees,
		store.Employee{ID: 20, ZoneID: 2, DisplayName: "Luis", Active: true},
		store.Employee{ID: 21, ZoneID: 2, DisplayName: "Rosa", Active: true},
	)
	return cat
}

// inZone places the row under the zone, as the review does.
func inZone(zone int64, name string, r store.UploadRow) store.UploadRow {
	r.ZoneID, r.ZoneName = &zone, name
	return r
}

func TestBuildIgnoresTheRowsOfInactiveZones(t *testing.T) {
	good := cells("D", "D", "D", "D", "D", "D", "D")
	ex := store.Extraction{Rows: []store.UploadRow{
		inZone(1, "Zona 2", employeeRow(1, 10, "German", good)),
		// Unassigned and unreadable rows of the inactive zone raise nothing.
		inZone(2, "Optica", store.UploadRow{Index: 3, Kind: "employee", RawName: "Nuevo", Cells: good}),
		inZone(2, "Optica", employeeRow(4, 20, "Luis", cells("D", "hola", "D", "D", "D", "D", "D"))),
	}}

	cat := withInactiveZone()
	ns, problems, err := Build(monday, nil, ex, cat, schedule.DefaultRules())
	if err != nil || len(problems) != 0 {
		t.Fatalf("Build = %v, %v", problems, err)
	}
	if len(ns.Days) != 7 || ns.Days[0].EmployeeID != 10 {
		t.Errorf("only the active zone is published, got %d days", len(ns.Days))
	}

	cat.IncludeInactiveZones = true
	_, problems, err = Build(monday, nil, ex, cat, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(problems, "\n"); !strings.Contains(got, "Fila 4 («Nuevo»): asigna") || !strings.Contains(got, "Martes") {
		t.Errorf("with inactive zones included the rows must resolve, problems = %q", problems)
	}

	// The zone is evaluated with the catalog of the moment: once active, its rows count.
	cat.IncludeInactiveZones = false
	cat.Zones[1].Active = true
	if _, problems, _ = Build(monday, nil, ex, cat, schedule.DefaultRules()); len(problems) == 0 {
		t.Error("the rows of a zone that became active must count again")
	}
}

func TestBuildWithOnlyIgnoredRowsHasNothingToPublish(t *testing.T) {
	ex := store.Extraction{Rows: []store.UploadRow{
		inZone(2, "Optica", store.UploadRow{Index: 1, Kind: "employee", RawName: "Nuevo", Cells: cells("D", "D", "D", "D", "D", "D", "D")}),
	}}
	_, problems, err := Build(monday, nil, ex, withInactiveZone(), schedule.DefaultRules())
	if err != nil || len(problems) != 1 || !strings.Contains(problems[0], "no tiene colaboradores") {
		t.Errorf("Build = %q, %v", problems, err)
	}
}

func TestBuildStillBlocksUnknownZonesAndRowsWithoutZone(t *testing.T) {
	good := cells("D", "D", "D", "D", "D", "D", "D")
	for name, row := range map[string]store.UploadRow{
		"no zone":      {Index: 1, Kind: "employee", RawName: "Nuevo", Cells: good},
		"unknown zone": inZone(99, "Nueva", store.UploadRow{Index: 1, Kind: "employee", RawName: "Nuevo", Cells: good}),
	} {
		_, problems, err := Build(monday, nil, store.Extraction{Rows: []store.UploadRow{row}}, withInactiveZone(), schedule.DefaultRules())
		if err != nil || len(problems) == 0 || !strings.Contains(problems[0], "asigna") {
			t.Errorf("%s: problems = %q, %v", name, problems, err)
		}
	}
}

func TestInactiveZoneRowsAreLeftOutOfTheConflicts(t *testing.T) {
	cat := withInactiveZone()
	overlap := func(index int, zone int64, name string, a, b int64) []store.UploadRow {
		return []store.UploadRow{
			inZone(zone, name, employeeRow(index, a, "A", cells("1:30-2:30", "D", "D", "D", "D", "D", "D"))),
			inZone(zone, name, employeeRow(index+1, b, "B", cells("2-3", "D", "D", "D", "D", "D", "D"))),
		}
	}
	ex := store.Extraction{Rows: append(overlap(1, 2, "Optica", 20, 21), overlap(3, 1, "Zona 2", 10, 11)...)}

	ns, problems, err := Build(monday, nil, ex, cat, schedule.DefaultRules())
	if err != nil || len(problems) != 0 {
		t.Fatalf("Build = %v, %v", problems, err)
	}
	if len(ns.Conflicts) != 1 || ns.Conflicts[0].ZoneName != "Zona 2" {
		t.Errorf("only the active zone has conflicts, got %+v", ns.Conflicts)
	}

	Redraft(&ex, cat, schedule.DefaultRules())
	if len(ex.Conflicts) != 1 || ex.Conflicts[0].ZoneName != "Zona 2" {
		t.Errorf("redraft conflicts = %+v", ex.Conflicts)
	}

	cat.IncludeInactiveZones = true
	Redraft(&ex, cat, schedule.DefaultRules())
	if len(ex.Conflicts) != 2 {
		t.Errorf("with inactive zones included both zones conflict, got %+v", ex.Conflicts)
	}
	if ns, _, _ = Build(monday, nil, ex, cat, schedule.DefaultRules()); len(ns.Conflicts) != 2 {
		t.Errorf("build conflicts = %+v", ns.Conflicts)
	}
}
