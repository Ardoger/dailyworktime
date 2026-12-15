package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

const (
	msgWeekInvalid     = "week debe ser current o next"
	msgNoScheduleForMe = "todavía no hay un horario publicado para esa semana"
)

// meAPI serves /api/me: the schedule of the person signed in. The identity
// comes only from the session; no parameter names another person.
type meAPI struct {
	st      *store.Store
	auth    *auth.Service
	renders *rendersAPI
	now     func() time.Time
}

func (a *meAPI) routes(r chi.Router) {
	r.Get("/schedule", a.schedule)
	if a.renders != nil {
		r.Get("/schedule.png", a.png)
	}
}

type meDayJSON struct {
	Day            int     `json:"day"`
	Date           string  `json:"date"`
	Kind           string  `json:"kind"`
	Status         string  `json:"status"`
	Entry          *string `json:"entry"`
	LunchStart     *string `json:"lunch_start"`
	LunchEnd       *string `json:"lunch_end"`
	LunchTentative bool    `json:"lunch_tentative"`
	Mutator        string  `json:"mutator"`
	Note           string  `json:"note"`
}

type meScheduleJSON struct {
	Name      string      `json:"name"`
	Zone      string      `json:"zone"`
	Timezone  string      `json:"timezone"`
	WeekStart string      `json:"week_start"`
	WeekEnd   string      `json:"week_end"`
	Version   int         `json:"version"`
	UpdatedAt *time.Time  `json:"updated_at"`
	Days      []meDayJSON `json:"days"`
}

// kindNone marks a day the published version has no row for.
const kindNone = "none"

// employee returns the active employee of the session, answering the request
// itself when there is none.
func (a *meAPI) employee(w http.ResponseWriter, r *http.Request) (store.Employee, bool) {
	sess, ok := sessionFrom(r)
	if !ok || sess.Subject != store.SubjectEmployee {
		writeError(w, http.StatusForbidden, msgForbidden)
		return store.Employee{}, false
	}
	e, err := a.auth.ActiveEmployee(r.Context(), sess.SubjectID)
	switch {
	case err == nil:
		return e, true
	case errors.Is(err, auth.ErrEmployeeInactive):
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
	default:
		writeInternalError(w, r, err)
	}
	return store.Employee{}, false
}

// weekFor resolves ?week=current|next with the time zone and weekly cutoff
// of the settings (PLAN 2.6), answering a bad value itself. The Monday comes
// back as a UTC date, as the store and the renders use it.
func (a *meAPI) weekFor(w http.ResponseWriter, r *http.Request) (time.Time, *time.Location, bool) {
	which := r.URL.Query().Get("week")
	if which == "" {
		which = "current"
	}
	if which != "current" && which != "next" {
		badRequest(w, msgWeekInvalid)
		return time.Time{}, nil, false
	}
	st, err := a.st.Settings(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return time.Time{}, nil, false
	}
	rules := schedule.Rules{Timezone: st.Timezone, WeekCutoff: st.WeekCutoff}
	wk, err := schedule.WeekFor(a.now(), rules)
	if err != nil {
		writeInternalError(w, r, err)
		return time.Time{}, nil, false
	}
	loc, _ := rules.Location() // WeekFor just resolved it
	y, m, d := wk.Start.Date()
	if which == "next" {
		d += 7
	}
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), loc, true
}

func (a *meAPI) schedule(w http.ResponseWriter, r *http.Request) {
	emp, ok := a.employee(w, r)
	if !ok {
		return
	}
	week, loc, ok := a.weekFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	d, err := a.st.PublishedDetail(ctx, week)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, msgNoScheduleForMe)
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	var mine []store.ScheduleDay
	var zoneID int64
	for _, sd := range d.Days {
		if sd.EmployeeID == emp.ID {
			mine = append(mine, sd)
			zoneID = sd.ZoneID
		}
	}
	if len(mine) == 0 {
		writeError(w, http.StatusNotFound, msgNoScheduleForMe)
		return
	}
	zones, err := a.st.Zones(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := meScheduleJSON{
		Name: emp.DisplayName, Timezone: loc.String(), Version: d.Version, Days: make([]meDayJSON, 7),
		WeekStart: week.Format(time.DateOnly), WeekEnd: week.AddDate(0, 0, 6).Format(time.DateOnly),
	}
	for _, z := range zones {
		if z.ID == zoneID {
			out.Zone = z.Name
		}
	}
	if d.PublishedAt != nil {
		t := d.PublishedAt.In(loc)
		out.UpdatedAt = &t
	}
	for i := range out.Days {
		date := week.AddDate(0, 0, i)
		out.Days[i] = meDayJSON{Day: i + 1, Date: date.Format(time.DateOnly), Kind: kindNone}
	}
	for _, sd := range mine {
		y, m, dd := sd.Date.Date()
		i := int(time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Sub(week).Hours() / 24)
		if i < 0 || i >= len(out.Days) {
			continue
		}
		out.Days[i] = meDayJSON{
			Day: i + 1, Date: week.AddDate(0, 0, i).Format(time.DateOnly), Kind: sd.Kind, Status: sd.StatusCode,
			Entry: optClock(sd.Entry), LunchStart: optClock(sd.LunchStart), LunchEnd: optClock(sd.LunchEnd),
			LunchTentative: sd.LunchTentative, Mutator: sd.MutatorCode, Note: sd.Note,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *meAPI) png(w http.ResponseWriter, r *http.Request) {
	emp, ok := a.employee(w, r)
	if !ok {
		return
	}
	week, _, ok := a.weekFor(w, r)
	if !ok {
		return
	}
	a.renders.servePNG(w, r, week, emp.ID)
}
