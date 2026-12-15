package httpapi

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

// meEnv is a router over a real database with two employees and three
// published weeks (Dec 7, 14 and 21, 2026). German enters at 09:00 + the
// week's offset and Andrea 2 hours later; Dec 21 has only German.
type meEnv struct {
	*authEnv
	st      *store.Store
	capt    *pngCapturer
	german  store.Employee
	andrea  store.Employee
	zone    store.Zone
	adminTk string
}

func newMeEnv(t *testing.T, at time.Time) *meEnv {
	t.Helper()
	ctx := context.Background()
	st := store.New(storetest.Pool(t))
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	capt := &pngCapturer{}
	svc := render.NewService(st, capt, root, quietLogger)
	env := &meEnv{st: st, capt: capt}
	env.authEnv = newAuthEnv(t, false, st, func(d *Deps) {
		d.Config, d.Renders, d.LoginLimit = st, svc, 100
	})
	env.clock.t = at
	env.adminTk = env.login()

	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range zones {
		if z.Name == "Zona 2" {
			env.zone = z
		}
	}
	if env.zone.ID == 0 {
		t.Fatal("Zona 2 is not seeded")
	}
	if env.german, err = st.CreateEmployee(ctx, nil, store.Employee{ZoneID: env.zone.ID, DisplayName: "German", Active: true}); err != nil {
		t.Fatal(err)
	}
	if env.andrea, err = st.CreateEmployee(ctx, nil, store.Employee{ZoneID: env.zone.ID, DisplayName: "Andrea", Active: true}); err != nil {
		t.Fatal(err)
	}
	env.publish(t, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), 540, true)
	env.publish(t, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), 600, true)
	env.publish(t, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), 660, false)
	return env
}

// publish saves a published version of the week: German enters at entry
// minutes every day but Sunday (a rest day); Andrea, if with, two hours later.
func (e *meEnv) publish(t *testing.T, week time.Time, entry int, withAndrea bool) {
	t.Helper()
	var days []store.ScheduleDay
	people := []store.Employee{e.german}
	if withAndrea {
		people = append(people, e.andrea)
	}
	for pos, p := range people {
		for i := range 7 {
			sd := store.ScheduleDay{EmployeeID: p.ID, ZoneID: p.ZoneID, Position: pos, Date: week.AddDate(0, 0, i), Kind: "work", Note: p.DisplayName}
			if i == 6 {
				sd.Kind, sd.StatusCode = "rest", "D"
			} else {
				m, ls, le := entry+pos*120, 780, 840
				sd.Entry, sd.LunchStart, sd.LunchEnd = &m, &ls, &le
			}
			days = append(days, sd)
		}
	}
	_, err := e.st.SaveSchedule(context.Background(), store.NewSchedule{WeekStart: week, Publish: true, Rules: []byte(`{}`), Days: days})
	if err != nil {
		t.Fatal(err)
	}
}

// session opens an employee session at the current fake time.
func (e *meEnv) session(t *testing.T, emp store.Employee) string {
	t.Helper()
	tok, _, err := e.svc.CreateEmployeeSession(context.Background(), emp.ID)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (e *meEnv) get(t *testing.T, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, e.h, e.req(http.MethodGet, path, token, false))
}

func TestMeScheduleCurrentAndNext(t *testing.T) {
	sunday := func(hour int) time.Time { return mexicoCity(t, 2026, time.December, 13, hour) }
	tests := []struct {
		name          string
		at            time.Time
		cur, nextWeek string
		curEntry      string
	}{
		{"sunday before the cutoff", sunday(17), "2026-12-07", "2026-12-14", "09:00"},
		{"sunday at the cutoff", sunday(20), "2026-12-14", "2026-12-21", "10:00"},
		{"monday", mexicoCity(t, 2026, time.December, 14, 8), "2026-12-14", "2026-12-21", "10:00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newMeEnv(t, tt.at)
			tok := env.session(t, env.german)

			rec := env.get(t, "/api/me/schedule?week=current", tok)
			if rec.Code != http.StatusOK {
				t.Fatalf("current = %d %s", rec.Code, rec.Body.String())
			}
			cur := decodeBody[meScheduleJSON](t, rec)
			if cur.WeekStart != tt.cur || cur.Name != "German" || cur.Zone != "Zona 2" || cur.Timezone != "America/Mexico_City" || cur.Version != 1 {
				t.Errorf("current = %+v", cur)
			}
			if len(cur.Days) != 7 || cur.Days[0].Entry == nil || *cur.Days[0].Entry != tt.curEntry {
				t.Errorf("current days = %+v", cur.Days)
			}
			if cur.UpdatedAt == nil {
				t.Error("updated_at is missing")
			}
			if d := cur.Days[6]; d.Kind != "rest" || d.Status != "D" || d.Entry != nil {
				t.Errorf("sunday = %+v", d)
			}
			if d := cur.Days[0]; d.LunchStart == nil || *d.LunchStart != "13:00" || *d.LunchEnd != "14:00" || d.Date != tt.cur {
				t.Errorf("monday = %+v", d)
			}
			if cur.WeekEnd == "" {
				t.Error("week_end is missing")
			}

			// No week means current.
			if got := decodeBody[meScheduleJSON](t, env.get(t, "/api/me/schedule", tok)); got.WeekStart != tt.cur {
				t.Errorf("default week = %s, want %s", got.WeekStart, tt.cur)
			}
			next := env.get(t, "/api/me/schedule?week=next", tok)
			if next.Code != http.StatusOK || decodeBody[meScheduleJSON](t, next).WeekStart != tt.nextWeek {
				t.Errorf("next = %d %s, want week %s", next.Code, next.Body.String(), tt.nextWeek)
			}
		})
	}
}

func TestMeScheduleIsOnlyTheSessionsOwn(t *testing.T) {
	env := newMeEnv(t, mexicoCity(t, 2026, time.December, 14, 8))
	andrea := env.session(t, env.andrea)

	// Whatever the request names, the answer is Andrea's.
	for _, path := range []string{
		"/api/me/schedule?week=current",
		"/api/me/schedule?week=current&employee_id=1",
		"/api/me/schedule?week=current&id=1&name=German",
	} {
		rec := env.get(t, path, andrea)
		got := decodeBody[meScheduleJSON](t, rec)
		if rec.Code != http.StatusOK || got.Name != "Andrea" || *got.Days[0].Entry != "12:00" || got.Days[0].Note != "Andrea" {
			t.Errorf("GET %s = %d %+v", path, rec.Code, got)
		}
	}
	for _, path := range []string{"/api/me/employees/1/schedule", "/api/me/1/schedule", "/api/me/schedule/1"} {
		if rec := env.get(t, path, andrea); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}

	// Andrea is not in the Dec 21 version: a 404, not German's week.
	rec := env.get(t, "/api/me/schedule?week=next", andrea)
	if rec.Code != http.StatusNotFound || decodeBody[errorBody](t, rec).Error != msgNoScheduleForMe {
		t.Errorf("next for Andrea = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.get(t, "/api/me/schedule.png?week=next", andrea); rec.Code != http.StatusNotFound {
		t.Errorf("png next for Andrea = %d", rec.Code)
	}
}

func TestMeRejectsAnonymousAndAdmin(t *testing.T) {
	env := newMeEnv(t, mexicoCity(t, 2026, time.December, 14, 8))
	for _, path := range []string{"/api/me/schedule", "/api/me/schedule.png", "/api/me/other"} {
		if rec := env.get(t, path, ""); rec.Code != http.StatusUnauthorized || decodeBody[errorBody](t, rec).Error != msgUnauthorized {
			t.Errorf("anonymous GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		if rec := env.get(t, path, env.adminTk); rec.Code != http.StatusForbidden {
			t.Errorf("admin GET %s = %d, want 403", path, rec.Code)
		}
	}
	if env.capt.calls != 0 {
		t.Errorf("%d renders for rejected callers", env.capt.calls)
	}
	// An employee has no way into /api/admin.
	if rec := env.get(t, "/api/admin/weeks", env.session(t, env.german)); rec.Code != http.StatusForbidden {
		t.Errorf("employee on /api/admin = %d, want 403", rec.Code)
	}
}

func TestMeScheduleWeekNotPublished(t *testing.T) {
	// Sunday before the cutoff: next is Dec 28, which has nothing published
	// and then only a draft; both are a 404.
	env := newMeEnv(t, mexicoCity(t, 2026, time.December, 27, 17))
	tok := env.session(t, env.german)
	rec := env.get(t, "/api/me/schedule?week=next", tok)
	if rec.Code != http.StatusNotFound || decodeBody[errorBody](t, rec).Error != msgNoScheduleForMe {
		t.Errorf("unpublished week = %d %s", rec.Code, rec.Body.String())
	}

	draftWeek := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	sd := store.ScheduleDay{EmployeeID: env.german.ID, ZoneID: env.zone.ID, Date: draftWeek, Kind: "work"}
	if _, err := env.st.SaveSchedule(context.Background(), store.NewSchedule{WeekStart: draftWeek, Rules: []byte(`{}`), Days: []store.ScheduleDay{sd}}); err != nil {
		t.Fatal(err)
	}
	if rec := env.get(t, "/api/me/schedule?week=next", tok); rec.Code != http.StatusNotFound {
		t.Errorf("draft-only week = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.get(t, "/api/me/schedule.png?week=next", tok); rec.Code != http.StatusNotFound {
		t.Errorf("png of a draft-only week = %d", rec.Code)
	}
	for _, q := range []string{"week=last", "week=2026-12-14", "week=CURRENT"} {
		if rec := env.get(t, "/api/me/schedule?"+q, tok); rec.Code != http.StatusBadRequest {
			t.Errorf("?%s = %d, want 400", q, rec.Code)
		}
	}
}

func TestMePNG(t *testing.T) {
	env := newMeEnv(t, mexicoCity(t, 2026, time.December, 14, 8))
	tok := env.session(t, env.german)
	rec := env.get(t, "/api/me/schedule.png?week=current", tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("png = %d %s", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "image/png" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", h)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Errorf("body is not a PNG: %v", err)
	}
	// Andrea's image is her own: a separate render, never German's file.
	if rec := env.get(t, "/api/me/schedule.png?week=current&employee_id=1", env.session(t, env.andrea)); rec.Code != http.StatusOK || env.capt.calls != 2 {
		t.Errorf("andrea png = %d after %d renders", rec.Code, env.capt.calls)
	}
}

func TestMeInactiveEmployeeLosesAccess(t *testing.T) {
	env := newMeEnv(t, mexicoCity(t, 2026, time.December, 14, 8))
	tok := env.session(t, env.german)
	if rec := env.get(t, "/api/me/schedule", tok); rec.Code != http.StatusOK {
		t.Fatalf("before = %d", rec.Code)
	}
	off := env.german
	off.Active = false
	if _, err := env.st.UpdateEmployee(context.Background(), nil, off); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/me/schedule", "/api/me/schedule.png"} {
		if rec := env.get(t, path, tok); rec.Code != http.StatusUnauthorized {
			t.Errorf("deactivated employee GET %s = %d, want 401", path, rec.Code)
		}
	}
	if _, _, err := env.svc.CreateEmployeeSession(context.Background(), env.german.ID); err == nil {
		t.Error("a session was created for a deactivated employee")
	}
	if _, _, err := env.svc.CreateEmployeeSession(context.Background(), 987654); err == nil {
		t.Error("a session was created for an unknown employee")
	}
}

func TestAuthMeDistinguishesRoles(t *testing.T) {
	env := newMeEnv(t, mexicoCity(t, 2026, time.December, 14, 8))
	emp := decodeBody[meResponse](t, env.get(t, "/api/auth/me", env.session(t, env.andrea)))
	if emp.Role != store.SubjectEmployee || emp.Name != "Andrea" || emp.ID != env.andrea.ID || emp.Email != "" {
		t.Errorf("employee me = %+v", emp)
	}
	adm := decodeBody[meResponse](t, env.get(t, "/api/auth/me", env.adminTk))
	if adm.Role != store.SubjectAdmin || adm.Email != adminEmail || adm.Name != "" {
		t.Errorf("admin me = %+v", adm)
	}
	if rec := env.get(t, "/api/auth/me", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous me = %d", rec.Code)
	}
}
