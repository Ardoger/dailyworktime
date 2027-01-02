package store_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func TestSeedMatchesDefaultRules(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()

	got, err := st.LoadRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := schedule.DefaultRules(); !reflect.DeepEqual(got, want) {
		t.Errorf("LoadRules after seed =\n%+v\nwant DefaultRules =\n%+v", got, want)
	}

	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, z := range zones {
		names = append(names, z.Name)
		if !z.Active || z.RestLimit != nil {
			t.Errorf("seeded zone %+v", z)
		}
	}
	if !slices.Equal(names, schedule.DefaultZoneNames()) {
		t.Errorf("zones = %v", names)
	}
}

func TestSeedRunsOnce(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()

	muts, _ := st.Mutators(ctx)
	if err := st.DeleteMutator(ctx, nil, muts[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SeedDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := st.Mutators(ctx)
	if len(after) != len(muts)-1 {
		t.Errorf("second seed restored a deleted mutator: %d -> %d", len(muts), len(after))
	}
}

func TestSettingsAndDayRulesRoundTrip(t *testing.T) {
	pool := storetest.Pool(t)
	st := store.New(pool)
	ctx := context.Background()
	admin, err := st.CreateAdmin(ctx, "ana@example.org", "$argon2id$x")
	if err != nil {
		t.Fatal(err)
	}

	want := store.Settings{Timezone: "America/Monterrey", WeekCutoff: schedule.At(18, 30), ShortLunchMinutes: 45,
		TentativeLunchMinutes: 90, RestLimit: 3, AMFrom: 6, AMTo: 10, IncludeInactiveZones: true, AutoPublish: false}
	if err := st.SetSettings(ctx, &admin.ID, want); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Settings(ctx); err != nil || got != want {
		t.Errorf("Settings = %+v, %v", got, err)
	}

	// A database seeded before the setting existed reads it as false.
	if _, err := pool.Exec(ctx, "DELETE FROM settings WHERE key = 'include_inactive_zones'"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Settings(ctx); err != nil || got.IncludeInactiveZones {
		t.Errorf("missing include_inactive_zones = %+v, %v", got, err)
	}

	// auto_publish is also optional and, unlike the others, defaults to true.
	if _, err := pool.Exec(ctx, "DELETE FROM settings WHERE key = 'auto_publish'"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Settings(ctx); err != nil || !got.AutoPublish {
		t.Errorf("missing auto_publish = %+v, %v", got, err)
	}

	days, _ := st.DayRules(ctx)
	if len(days) != 7 {
		t.Fatalf("day rules = %d", len(days))
	}
	days[0].EntryNormal = schedule.At(8, 45)
	if err := st.SetDayRules(ctx, &admin.ID, days); err != nil {
		t.Fatal(err)
	}
	rules, err := st.LoadRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rules.Entries[0].Normal != schedule.At(8, 45) || rules.Timezone != "America/Monterrey" || rules.RestLimit != 3 {
		t.Errorf("rules = %+v", rules)
	}

	log, _ := st.AuditLog(ctx, 10)
	actions := map[string]bool{}
	for _, e := range log {
		actions[e.Action] = true
		if e.AdminID == nil || *e.AdminID != admin.ID {
			t.Errorf("audit %s admin = %v", e.Action, e.AdminID)
		}
	}
	if !actions["config.settings.update"] || !actions["config.day_rules.update"] {
		t.Errorf("audit actions = %v", actions)
	}
}

func TestCatalogCRUD(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()

	// Mutators.
	m, err := st.CreateMutator(ctx, nil, store.Mutator{Code: "x", Name: "X", ColorHex: "#112233", EntryOffsetMin: -15, Active: true})
	if err != nil || m.ID == 0 {
		t.Fatalf("create mutator: %+v, %v", m, err)
	}
	if _, err := st.CreateMutator(ctx, nil, store.Mutator{Code: "x", Name: "Otra", ColorHex: "#112233", Active: true}); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("duplicate mutator code = %v", err)
	}
	m.Name = "Equis"
	if m, err = st.UpdateMutator(ctx, nil, m); err != nil || m.Name != "Equis" {
		t.Errorf("update mutator: %+v, %v", m, err)
	}
	if err := st.DeleteMutator(ctx, nil, m.ID); err != nil {
		t.Error(err)
	}
	if err := st.DeleteMutator(ctx, nil, m.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete twice = %v", err)
	}

	// Statuses: D and V are protected.
	statuses, _ := st.Statuses(ctx)
	for _, s := range statuses {
		if err := st.DeleteStatus(ctx, nil, s.ID); !errors.Is(err, store.ErrProtected) {
			t.Errorf("delete status %s = %v", s.Code, err)
		}
		recoded := s
		recoded.Code = "Z"
		if _, err := st.UpdateStatus(ctx, nil, recoded); !errors.Is(err, store.ErrProtected) {
			t.Errorf("recode status %s = %v", s.Code, err)
		}
		s.Active = false
		if got, err := st.UpdateStatus(ctx, nil, s); err != nil || got.Active {
			t.Errorf("deactivate %s = %+v, %v", s.Code, got, err)
		}
	}
	c, err := st.CreateStatus(ctx, nil, store.CellStatus{Code: "C", Name: "Cursos", HasLunch: true, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteStatus(ctx, nil, c.ID); err != nil {
		t.Errorf("delete custom status: %v", err)
	}

	// Zones and employees.
	z, err := st.CreateZone(ctx, nil, store.Zone{Name: "Nueva", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	limit := 4
	z.RestLimit = &limit
	if z, err = st.UpdateZone(ctx, nil, z); err != nil || z.RestLimit == nil || *z.RestLimit != 4 {
		t.Errorf("update zone: %+v, %v", z, err)
	}
	rules, _ := st.LoadRules(ctx)
	if rules.RestLimitFor("Nueva") != 4 || rules.RestLimitFor("Zona 1") != 2 {
		t.Errorf("zone limits = %v", rules.ZoneRestLimits)
	}

	e, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: z.ID, DisplayName: "Ángel Orozco", Active: true})
	if err != nil || e.NormalizedName != "angel orozco" || e.Aliases == nil {
		t.Fatalf("create employee: %+v, %v", e, err)
	}
	if _, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: z.ID, DisplayName: "ANGEL OROZCO", Active: true}); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("same zone + normalized name = %v", err)
	}
	zones, _ := st.Zones(ctx)
	if _, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zones[len(zones)-1].ID, DisplayName: "Ángel Orozco", Active: true}); err != nil {
		t.Errorf("same name in another zone: %v", err)
	}
	if _, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: 999999, DisplayName: "Nadie", Active: true}); !errors.Is(err, store.ErrInvalidRef) {
		t.Errorf("missing zone = %v", err)
	}
	e.Aliases = []string{"Angelito"}
	e.Active = false
	if e, err = st.UpdateEmployee(ctx, nil, e); err != nil || e.Active || !slices.Equal(e.Aliases, []string{"Angelito"}) {
		t.Errorf("update employee: %+v, %v", e, err)
	}
	active := true
	if list, _ := st.Employees(ctx, store.EmployeeFilter{ZoneID: &z.ID, Active: &active}); len(list) != 0 {
		t.Errorf("active employees of the zone = %+v", list)
	}
}

func TestInjectionTextIsStoredLiterally(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	for _, s := range []string{"' OR 1=1 --", "'; DROP TABLE zones; --", `O'Brien "Q"`} {
		z, err := st.CreateZone(ctx, nil, store.Zone{Name: s, Active: true})
		if err != nil {
			t.Fatalf("zone %q: %v", s, err)
		}
		e, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: z.ID, DisplayName: s, Aliases: []string{s}, Active: true})
		if err != nil {
			t.Fatalf("employee %q: %v", s, err)
		}
		got, err := st.Employee(ctx, e.ID)
		if err != nil || got.DisplayName != s || got.Aliases[0] != s {
			t.Errorf("employee %q stored as %+v, %v", s, got, err)
		}
	}
	zones, err := st.Zones(ctx)
	if err != nil || len(zones) != len(schedule.DefaultZoneNames())+3 {
		t.Errorf("zones = %d, %v", len(zones), err)
	}
}
