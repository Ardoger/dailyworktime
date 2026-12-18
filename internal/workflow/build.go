package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Catalog is the catalog a schedule version is built against.
type Catalog struct {
	Zones     []store.Zone
	Employees []store.Employee
	Mutators  []store.Mutator
	Statuses  []store.CellStatus
	// IncludeInactiveZones is the include_inactive_zones setting: when false,
	// the employee rows of inactive zones are not published.
	IncludeInactiveZones bool
}

// Ignores reports whether the employee rows of the zone id are left out: the
// zone exists in the catalog, is inactive and inactive zones are not included.
// An unknown zone (or none) is never ignored.
func (c Catalog) Ignores(zoneID *int64) bool {
	rc := review.Catalog{IncludeInactiveZones: c.IncludeInactiveZones}
	for _, z := range c.Zones {
		rc.Zones = append(rc.Zones, review.Zone{ID: z.ID, Name: z.Name, Active: z.Active})
	}
	return rc.Ignores(zoneID)
}

// CatalogSource reads the catalog (a *store.Store).
type CatalogSource interface {
	Settings(ctx context.Context) (store.Settings, error)
	Zones(ctx context.Context) ([]store.Zone, error)
	Employees(ctx context.Context, f store.EmployeeFilter) ([]store.Employee, error)
	Mutators(ctx context.Context) ([]store.Mutator, error)
	Statuses(ctx context.Context) ([]store.CellStatus, error)
}

// LoadCatalog reads the whole catalog.
func LoadCatalog(ctx context.Context, src CatalogSource) (Catalog, error) {
	var (
		cat Catalog
		err error
	)
	if cat.Zones, err = src.Zones(ctx); err != nil {
		return Catalog{}, err
	}
	if cat.Employees, err = src.Employees(ctx, store.EmployeeFilter{}); err != nil {
		return Catalog{}, err
	}
	if cat.Mutators, err = src.Mutators(ctx); err != nil {
		return Catalog{}, err
	}
	if cat.Statuses, err = src.Statuses(ctx); err != nil {
		return Catalog{}, err
	}
	st, err := src.Settings(ctx)
	if err != nil {
		return Catalog{}, err
	}
	cat.IncludeInactiveZones = st.IncludeInactiveZones
	return cat, nil
}

const weekDays = 7

// member is an employee row of the upload, ready to be saved.
type member struct {
	emp  store.Employee
	days [weekDays]schedule.DayResult
	raws [weekDays]string
}

// Build computes the schedule version of the week that starts on Monday week
// from the reviewed rows of an upload, with the current rules: every cell is
// evaluated again, so the version reflects the rules at this moment, and a
// copy of them travels with it (rules_snapshot).
//
// problems are the reasons, in Spanish for the admin, why the upload cannot
// be saved yet: rows without an employee, repeated or inactive employees and
// cells that cannot be read. With problems the returned schedule is empty.
// Unless cat.IncludeInactiveZones, the rows of inactive zones are ignored:
// they raise no problems and are not published.
func Build(week time.Time, uploadID *int64, ex store.Extraction, cat Catalog, rules schedule.Rules) (store.NewSchedule, []string, error) {
	var problems []string
	problem := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }

	employees := make(map[int64]store.Employee, len(cat.Employees))
	for _, e := range cat.Employees {
		employees[e.ID] = e
	}

	var members []member
	rowOf := map[int64]int{}
	var positions []int
	for _, r := range ex.Rows {
		if r.Kind != "employee" || cat.Ignores(r.ZoneID) {
			continue
		}
		where := fmt.Sprintf("Fila %d («%s»)", r.Index+1, r.RawName)
		if r.EmployeeID == nil {
			problem("%s: asigna un colaborador existente o acepta el alta propuesta.", where)
			continue
		}
		emp, ok := employees[*r.EmployeeID]
		switch {
		case !ok:
			problem("%s: el colaborador asignado ya no existe.", where)
			continue
		case !emp.Active:
			problem("%s: %s está inactivo.", where, emp.DisplayName)
			continue
		}
		if prev, dup := rowOf[emp.ID]; dup {
			problem("%s: %s ya está en la fila %d.", where, emp.DisplayName, prev+1)
			continue
		}
		rowOf[emp.ID] = r.Index
		if len(r.Cells) != weekDays {
			problem("%s: tiene %d celdas y se esperaban %d.", where, len(r.Cells), weekDays)
			continue
		}
		m := member{emp: emp}
		for i, c := range r.Cells {
			day := schedule.Day(i + 1)
			res, err := schedule.Evaluate(day, schedule.CellInput{Text: c.RawText, MutatorCode: c.MutatorCode}, rules)
			if err != nil {
				problem("%s, %s: %s.", where, day, strings.TrimSuffix(reason(err), "."))
				continue
			}
			m.days[i], m.raws[i] = res, c.RawText
		}
		members = append(members, m)
		positions = append(positions, r.Index)
	}
	if len(members) == 0 && len(problems) == 0 {
		problem("La imagen no tiene colaboradores para publicar.")
	}
	if len(problems) > 0 {
		return store.NewSchedule{}, problems, nil
	}

	snapshot, err := json.Marshal(rules)
	if err != nil {
		return store.NewSchedule{}, nil, fmt.Errorf("encode rules snapshot: %w", err)
	}
	y, m0, d0 := week.Date()
	monday := time.Date(y, m0, d0, 0, 0, 0, 0, time.UTC)
	date := func(d schedule.Day) time.Time { return monday.AddDate(0, 0, int(d)-1) }

	muts := map[string]int64{}
	for _, m := range cat.Mutators {
		muts[strings.ToLower(m.Code)] = m.ID
	}
	statuses := map[string]int64{}
	for _, s := range cat.Statuses {
		statuses[strings.ToLower(s.Code)] = s.ID
	}

	out := store.NewSchedule{WeekStart: monday, UploadID: uploadID, Rules: snapshot}
	byZone := map[int64][]schedule.Row{}
	idOf := map[int64]map[string]int64{}
	for i, m := range members {
		zoneID := m.emp.ZoneID
		row := schedule.Row{Name: m.emp.DisplayName}
		for d, res := range m.days {
			day := schedule.Day(d + 1)
			sd := store.ScheduleDay{
				EmployeeID: m.emp.ID, ZoneID: zoneID, Position: positions[i], Date: date(day), Kind: string(res.Kind),
				StatusCode: res.StatusCode, MutatorCode: res.MutatorCode, Note: res.Note, RawText: m.raws[d],
			}
			if id, ok := statuses[strings.ToLower(res.StatusCode)]; ok && res.StatusCode != "" {
				sd.StatusID = &id
			}
			if id, ok := muts[strings.ToLower(res.MutatorCode)]; ok && res.MutatorCode != "" {
				sd.MutatorID = &id
			}
			if res.Entry != nil {
				sd.Entry = new(int(*res.Entry))
			}
			if res.Lunch != nil {
				sd.LunchStart, sd.LunchEnd, sd.LunchTentative = new(int(res.Lunch.Start)), new(int(res.Lunch.End)), res.Lunch.Tentative
			}
			out.Days = append(out.Days, sd)
			row.Days[d] = res
		}
		byZone[zoneID] = append(byZone[zoneID], row)
		if idOf[zoneID] == nil {
			idOf[zoneID] = map[string]int64{}
		}
		idOf[zoneID][m.emp.DisplayName] = m.emp.ID
	}

	for _, z := range cat.Zones {
		rows := byZone[z.ID]
		for _, c := range schedule.ZoneConflicts(z.Name, rows, rules) {
			zoneID := z.ID
			sc := store.ScheduleConflict{
				ZoneID: &zoneID, ZoneName: z.Name, Date: date(c.Day), Kind: string(c.Kind), Possible: c.Possible, Detail: c.Detail,
			}
			for _, name := range c.Employees {
				if id, ok := idOf[z.ID][name]; ok {
					sc.EmployeeIDs = append(sc.EmployeeIDs, id)
				}
			}
			out.Conflicts = append(out.Conflicts, sc)
		}
	}
	return out, nil, nil
}

func reason(err error) string {
	var ce *schedule.CellError
	if errors.As(err, &ce) {
		return ce.Reason
	}
	return err.Error()
}
