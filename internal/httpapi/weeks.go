package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/workflow"
)

const (
	listedWeeks = 52

	msgNoSource       = "esa semana no tiene una imagen de origen para recalcular"
	msgVersionInvalid = "version debe ser un número entero desde 1"
	msgRecalcIssues   = "la imagen de origen tiene pendientes que impiden recalcular"
)

// weeksAPI serves the published schedules under /api/admin/weeks.
type weeksAPI struct {
	st *store.Store
}

func (a *weeksAPI) routes(r chi.Router) {
	r.Get("/weeks", a.list)
	r.Get("/weeks/{start}", a.get)
	r.Post("/weeks/{start}/recalculate", a.recalculate)
	r.Get("/weeks/{start}/deliveries", a.deliveries)
}

type weekSummaryJSON struct {
	WeekStart        string     `json:"week_start"`
	WeekEnd          string     `json:"week_end"`
	Versions         int        `json:"versions"`
	PublishedVersion *int       `json:"published_version"`
	PublishedAt      *time.Time `json:"published_at"`
	DraftVersion     *int       `json:"draft_version"`
}

func (a *weeksAPI) list(w http.ResponseWriter, r *http.Request) {
	weeks, err := a.st.Weeks(r.Context(), listedWeeks)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]weekSummaryJSON, len(weeks))
	for i, x := range weeks {
		out[i] = weekSummaryJSON{
			WeekStart: x.WeekStart.Format(time.DateOnly), WeekEnd: x.WeekStart.AddDate(0, 0, 6).Format(time.DateOnly),
			Versions: x.Versions, PublishedVersion: x.PublishedVersion, PublishedAt: x.PublishedAt, DraftVersion: x.DraftVersion,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"weeks": out})
}

type versionJSON struct {
	Version     int        `json:"version"`
	Status      string     `json:"status"`
	UploadID    *int64     `json:"upload_id"`
	CreatedAt   time.Time  `json:"created_at"`
	PublishedAt *time.Time `json:"published_at"`
	PublishedBy *int64     `json:"published_by"`
}

type dayJSON struct {
	Day            int     `json:"day"`
	Date           string  `json:"date"`
	Kind           string  `json:"kind"`
	StatusCode     string  `json:"status_code"`
	Entry          *string `json:"entry"`
	LunchStart     *string `json:"lunch_start"`
	LunchEnd       *string `json:"lunch_end"`
	LunchText      string  `json:"lunch_text"`
	LunchTentative bool    `json:"lunch_tentative"`
	Mutator        string  `json:"mutator"`
	Note           string  `json:"note"`
	RawText        string  `json:"raw_text"`
	// Conflict marks a day with a conflict in the person's zone (the ⚠).
	Conflict bool `json:"conflict"`
}

type weekEmployeeJSON struct {
	ID   int64     `json:"id"`
	Name string    `json:"name"`
	Days []dayJSON `json:"days"`
}

type weekConflictJSON struct {
	Day         int     `json:"day"`
	Date        string  `json:"date"`
	Kind        string  `json:"kind"`
	Label       string  `json:"label"`
	Possible    bool    `json:"possible"`
	Detail      string  `json:"detail"`
	EmployeeIDs []int64 `json:"employee_ids"`
}

type weekZoneJSON struct {
	ID           int64              `json:"id"`
	Name         string             `json:"name"`
	Employees    []weekEmployeeJSON `json:"employees"`
	Conflicts    []weekConflictJSON `json:"conflicts"`
	ConflictDays []int              `json:"conflict_days"`
}

type weekJSON struct {
	WeekStart          string         `json:"week_start"`
	WeekEnd            string         `json:"week_end"`
	Version            int            `json:"version"`
	Status             string         `json:"status"`
	UploadID           *int64         `json:"upload_id"`
	CreatedAt          time.Time      `json:"created_at"`
	PublishedAt        *time.Time     `json:"published_at"`
	PublishedBy        *int64         `json:"published_by"`
	ChangedEmployeeIDs []int64        `json:"changed_employee_ids"`
	Versions           []versionJSON  `json:"versions"`
	Zones              []weekZoneJSON `json:"zones"`
}

// weekResponse lays a version out by zone: the people of each zone with
// their seven days, and the conflicts of the zone. Names come from the
// catalog; everything else is what the version saved, so it does not change
// when the rules do.
func (a *weeksAPI) weekResponse(r *http.Request, d store.ScheduleDetail) (weekJSON, error) {
	ctx := r.Context()
	versions, err := a.st.WeekVersions(ctx, d.WeekStart)
	if err != nil {
		return weekJSON{}, err
	}
	zones, err := a.st.Zones(ctx)
	if err != nil {
		return weekJSON{}, err
	}
	emps, err := a.st.Employees(ctx, store.EmployeeFilter{})
	if err != nil {
		return weekJSON{}, err
	}
	names := workflow.Names(emps)

	out := weekJSON{
		WeekStart: d.WeekStart.Format(time.DateOnly), WeekEnd: d.WeekStart.AddDate(0, 0, 6).Format(time.DateOnly),
		Version: d.Version, Status: d.Status, UploadID: d.UploadID, CreatedAt: d.CreatedAt, PublishedAt: d.PublishedAt,
		PublishedBy: d.PublishedBy, ChangedEmployeeIDs: d.ChangedEmployeeIDs, Versions: make([]versionJSON, len(versions)),
		Zones: []weekZoneJSON{},
	}
	for i, v := range versions {
		out.Versions[i] = versionJSON{
			Version: v.Version, Status: v.Status, UploadID: v.UploadID, CreatedAt: v.CreatedAt,
			PublishedAt: v.PublishedAt, PublishedBy: v.PublishedBy,
		}
	}

	type zoneDay struct {
		zone int64
		date string
	}
	conflictDays := map[zoneDay]bool{}
	for _, c := range d.Conflicts {
		if c.ZoneID != nil {
			conflictDays[zoneDay{*c.ZoneID, c.Date.Format(time.DateOnly)}] = true
		}
	}

	byZone := map[int64]*weekZoneJSON{}
	employeeAt := map[int64]int{}
	for _, z := range zones {
		byZone[z.ID] = &weekZoneJSON{ID: z.ID, Name: z.Name, Employees: []weekEmployeeJSON{}, Conflicts: []weekConflictJSON{}, ConflictDays: []int{}}
	}
	for _, sd := range d.Days {
		zone := byZone[sd.ZoneID]
		if zone == nil {
			continue
		}
		at, seen := employeeAt[sd.EmployeeID]
		if !seen {
			at = len(zone.Employees)
			employeeAt[sd.EmployeeID] = at
			zone.Employees = append(zone.Employees, weekEmployeeJSON{ID: sd.EmployeeID, Name: names[sd.EmployeeID], Days: []dayJSON{}})
		}
		date := sd.Date.Format(time.DateOnly)
		day := dayJSON{
			Day: int(schedule.DayOf(sd.Date.Weekday())), Date: date, Kind: sd.Kind,
			StatusCode: sd.StatusCode, Entry: optClock(sd.Entry), LunchStart: optClock(sd.LunchStart), LunchEnd: optClock(sd.LunchEnd),
			LunchTentative: sd.LunchTentative, Mutator: sd.MutatorCode, Note: sd.Note, RawText: sd.RawText,
			Conflict: conflictDays[zoneDay{sd.ZoneID, date}],
		}
		if sd.LunchStart != nil && sd.LunchEnd != nil {
			lunch := schedule.Lunch{Start: schedule.Clock(*sd.LunchStart), End: schedule.Clock(*sd.LunchEnd), Tentative: sd.LunchTentative}
			day.LunchText = lunch.Text()
		}
		zone.Employees[at].Days = append(zone.Employees[at].Days, day)
	}
	for _, c := range d.Conflicts {
		if c.ZoneID == nil || byZone[*c.ZoneID] == nil {
			continue
		}
		zone := byZone[*c.ZoneID]
		day := int(schedule.DayOf(c.Date.Weekday()))
		ids := c.EmployeeIDs
		if ids == nil {
			ids = []int64{}
		}
		zone.Conflicts = append(zone.Conflicts, weekConflictJSON{
			Day: day, Date: c.Date.Format(time.DateOnly), Kind: c.Kind, Possible: c.Possible, Detail: c.Detail, EmployeeIDs: ids,
			Label: schedule.Conflict{Kind: schedule.ConflictKind(c.Kind), Possible: c.Possible}.Label(),
		})
		if n := len(zone.ConflictDays); n == 0 || zone.ConflictDays[n-1] != day {
			zone.ConflictDays = append(zone.ConflictDays, day)
		}
	}
	for _, z := range zones {
		// Only the zones that have people or conflicts in this version.
		if zone := byZone[z.ID]; len(zone.Employees) > 0 || len(zone.Conflicts) > 0 {
			out.Zones = append(out.Zones, *zone)
		}
	}
	return out, nil
}

// weekParam reads the Monday of the URL; a bad one has already been answered.
func weekParam(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	week, ok := parseWeekStart(chi.URLParam(r, "start"))
	if !ok {
		writeError(w, http.StatusNotFound, msgNotFound)
	}
	return week, ok
}

func (a *weeksAPI) get(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	version := 0
	if raw := r.URL.Query().Get("version"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			badRequest(w, msgVersionInvalid)
			return
		}
		version = v
	}
	d, err := a.st.ScheduleDetail(r.Context(), week, version)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	a.write(w, r, d, http.StatusOK)
}

func (a *weeksAPI) write(w http.ResponseWriter, r *http.Request, d store.ScheduleDetail, status int) {
	out, err := a.weekResponse(r, d)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, status, out)
}

// recalculate saves a new draft version of the week computed with the
// current rules from the reviewed rows of its source image. The published
// versions stay as they are.
func (a *weeksAPI) recalculate(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	src, err := a.st.WeekSource(ctx, week)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	if src.UploadID == nil {
		writeError(w, http.StatusConflict, msgNoSource)
		return
	}
	ex, err := a.st.UploadExtraction(ctx, *src.UploadID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusConflict, msgNoSource)
			return
		}
		writeInternalError(w, r, err)
		return
	}
	rules, err := a.st.LoadRules(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	cat, err := workflow.LoadCatalog(ctx, a.st)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	ns, problems, err := workflow.Build(week, src.UploadID, ex, cat, rules)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if len(problems) > 0 {
		writeJSON(w, http.StatusConflict, problemsJSON{Error: msgRecalcIssues, Problems: problems})
		return
	}
	ns.AdminID = adminID(r)
	saved, err := a.st.SaveSchedule(ctx, ns)
	if err != nil {
		storeFail(w, r, err, storeMsgs{invalidRef: msgRecalcIssues})
		return
	}
	d, err := a.st.ScheduleDetail(ctx, week, saved.Version)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	a.write(w, r, d, http.StatusCreated)
}
