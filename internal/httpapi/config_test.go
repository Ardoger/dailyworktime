package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

type cfgEnv struct {
	*authEnv
	st    *store.Store
	token string
}

func newCfgEnv(t *testing.T) *cfgEnv {
	t.Helper()
	st := store.New(storetest.Pool(t))
	env := newAuthEnv(t, false, st, func(d *Deps) { d.Config = st; d.LoginLimit = 100 })
	return &cfgEnv{authEnv: env, st: st, token: env.login()}
}

// call sends a JSON request as the signed-in admin (token "" = no session).
func (e *cfgEnv) call(method, path, token, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := e.req(method, path, token, token != "")
	if body != "" {
		r.Body = io.NopCloser(strings.NewReader(body))
		r.ContentLength = int64(len(body))
		r.Header.Set("Content-Type", "application/json")
	}
	return do(e.t, e.h, r)
}

func (e *cfgEnv) admin(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.call(method, path, e.token, body)
}

func (e *cfgEnv) want(rec *httptest.ResponseRecorder, code int) {
	e.t.Helper()
	if rec.Code != code {
		e.t.Fatalf("status = %d, want %d: %s", rec.Code, code, rec.Body.String())
	}
}

func idOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var v struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.ID == 0 {
		t.Fatalf("no id in %s (%v)", rec.Body.String(), err)
	}
	return strconv.FormatInt(v.ID, 10)
}

func TestConfigRoutesNeedAnAdminSession(t *testing.T) {
	env := newCfgEnv(t)
	routes := []string{
		"GET /api/admin/config/day-rules", "PUT /api/admin/config/day-rules",
		"GET /api/admin/config/settings", "PUT /api/admin/config/settings",
		"GET /api/admin/config/mutators", "POST /api/admin/config/mutators",
		"GET /api/admin/config/mutators/1", "PUT /api/admin/config/mutators/1", "DELETE /api/admin/config/mutators/1",
		"GET /api/admin/config/statuses", "POST /api/admin/config/statuses",
		"GET /api/admin/config/statuses/1", "PUT /api/admin/config/statuses/1", "DELETE /api/admin/config/statuses/1",
		"GET /api/admin/zones", "POST /api/admin/zones", "GET /api/admin/zones/1", "PUT /api/admin/zones/1", "DELETE /api/admin/zones/1",
		"GET /api/admin/employees", "POST /api/admin/employees", "GET /api/admin/employees/1", "PUT /api/admin/employees/1", "DELETE /api/admin/employees/1",
	}
	for _, rt := range routes {
		method, path, _ := strings.Cut(rt, " ")
		if got := env.call(method, path, "", `{}`).Code; got != http.StatusUnauthorized {
			t.Errorf("%s without session = %d, want 401", rt, got)
		}
	}
	if n := len(auditActions(t, env)); n != 0 {
		t.Errorf("rejected requests left %d audit rows", n)
	}
}

func auditActions(t *testing.T, env *cfgEnv) []string {
	t.Helper()
	log, err := env.st.AuditLog(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range log {
		out = append(out, e.Action)
	}
	return out
}

func TestConfigDayRulesAndSettings(t *testing.T) {
	env := newCfgEnv(t)

	rec := env.admin(http.MethodGet, "/api/admin/config/day-rules", "")
	env.want(rec, 200)
	got := decodeBody[map[string][]map[string]any](t, rec)["days"]
	if len(got) != 7 || got[0]["entry_normal"] != "09:00" || got[6]["entry_short_lunch"] != "11:30" {
		t.Errorf("day rules = %v", got)
	}

	day := func(d int, normal, short string) string {
		return `{"day":` + strconv.Itoa(d) + `,"entry_normal":"` + normal + `","entry_short_lunch":"` + short + `"}`
	}
	full := func(first string) string {
		parts := []string{first}
		for d := 2; d <= 7; d++ {
			parts = append(parts, day(d, "09:00", "10:30"))
		}
		return `{"days":[` + strings.Join(parts, ",") + `]}`
	}
	bad := map[string]string{
		"hour out of range":   full(day(1, "24:00", "10:30")),
		"not HH:MM":           full(day(1, "9", "10:30")),
		"minute out of range": full(day(1, "09:60", "10:30")),
		"repeated day":        full(day(2, "09:00", "10:30")),
		"day 8":               full(day(8, "09:00", "10:30")),
		"six days":            `{"days":[` + day(1, "09:00", "10:30") + `]}`,
		"extra field":         strings.Replace(full(day(1, "09:00", "10:30")), `"days"`, `"extra":1,"days"`, 1),
		"wrong type":          full(`{"day":"1","entry_normal":"09:00","entry_short_lunch":"10:30"}`),
	}
	for name, body := range bad {
		if rec := env.admin(http.MethodPut, "/api/admin/config/day-rules", body); rec.Code != 400 {
			t.Errorf("%s: status %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	env.want(env.admin(http.MethodPut, "/api/admin/config/day-rules", full(day(1, "08:45", "10:00"))), 200)
	rules, err := env.st.LoadRules(context.Background())
	if err != nil || rules.Entries[0].Normal.HHMM() != "08:45" {
		t.Errorf("rules after PUT: %v, %v", rules.Entries[0], err)
	}

	settings := func(mod string) string {
		s := `{"timezone":"America/Mexico_City","week_cutoff":"20:00","short_lunch_minutes":30,"tentative_lunch_minutes":60,"rest_limit":2,"am_from":7,"am_to":11}`
		for _, kv := range strings.Split(mod, ";") {
			if k, v, ok := strings.Cut(kv, "="); ok {
				i := strings.Index(s, `"`+k+`":`)
				j := i + len(k) + 3
				end := strings.IndexAny(s[j:], ",}") + j
				s = s[:j] + v + s[end:]
			}
		}
		return s
	}
	env.want(env.admin(http.MethodGet, "/api/admin/config/settings", ""), 200)
	for name, mod := range map[string]string{
		"unknown zone":   `timezone="Marte/Olimpo"`,
		"Local zone":     `timezone="Local"`,
		"empty zone":     `timezone=""`,
		"bad cutoff":     `week_cutoff="8pm"`,
		"zero lunch":     `short_lunch_minutes=0`,
		"huge lunch":     `tentative_lunch_minutes=100000`,
		"negative rest":  `rest_limit=-1`,
		"am_from 0":      `am_from=0`,
		"am_to 12":       `am_to=12`,
		"from after to":  `am_from=9;am_to=8`,
		"string for int": `rest_limit="2"`,
		"float for int":  `rest_limit=2.5`,
	} {
		if rec := env.admin(http.MethodPut, "/api/admin/config/settings", settings(mod)); rec.Code != 400 {
			t.Errorf("%s: status %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	if rec := env.admin(http.MethodPut, "/api/admin/config/settings", `{"timezone":"America/Mexico_City"}`); rec.Code != 400 {
		t.Errorf("missing fields = %d", rec.Code)
	}
	rec = env.admin(http.MethodPut, "/api/admin/config/settings", settings(`timezone="America/Monterrey";rest_limit=3;week_cutoff="21:30"`))
	env.want(rec, 200)
	if s := decodeBody[settingsBody](t, rec); *s.Timezone != "America/Monterrey" || *s.RestLimit != 3 || *s.WeekCutoff != "21:30" {
		t.Errorf("settings = %s", rec.Body.String())
	}

	actions := strings.Join(auditActions(t, env), ",")
	if !strings.Contains(actions, "config.settings.update") || !strings.Contains(actions, "config.day_rules.update") {
		t.Errorf("audit = %s", actions)
	}
}

func TestConfigMutatorsAndStatuses(t *testing.T) {
	env := newCfgEnv(t)
	const mp = "/api/admin/config/mutators"

	rec := env.admin(http.MethodGet, mp, "")
	env.want(rec, 200)
	if list := decodeBody[map[string][]store.Mutator](t, rec)["mutators"]; len(list) != 5 || list[0].Code != "descarga" {
		t.Errorf("mutators = %+v", list)
	}

	for name, body := range map[string]string{
		"no color":       `{"code":"nuevo","name":"Nuevo"}`,
		"short color":    `{"code":"nuevo","name":"Nuevo","color_hex":"#FFF"}`,
		"named color":    `{"code":"nuevo","name":"Nuevo","color_hex":"red"}`,
		"offset too big": `{"code":"nuevo","name":"Nuevo","color_hex":"#FFFFFF","entry_offset_min":721}`,
		"bad code":       `{"code":"1 nuevo","name":"Nuevo","color_hex":"#FFFFFF"}`,
		"long name":      `{"code":"nuevo","name":"` + strings.Repeat("x", 41) + `","color_hex":"#FFFFFF"}`,
		"control char":   `{"code":"nuevo","name":"a\u0000b","color_hex":"#FFFFFF"}`,
		"duplicate":      `{"code":"DESCARGA","name":"Otra","color_hex":"#FFFFFF"}`,
		"unknown field":  `{"code":"nuevo","name":"Nuevo","color_hex":"#FFFFFF","admin":true}`,
		"string offset":  `{"code":"nuevo","name":"Nuevo","color_hex":"#FFFFFF","entry_offset_min":"5"}`,
		"trailing data":  `{"code":"nuevo","name":"Nuevo","color_hex":"#FFFFFF"} {}`,
	} {
		if rec := env.admin(http.MethodPost, mp, body); rec.Code != 400 {
			t.Errorf("%s: status %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	if rec := env.admin(http.MethodPost, mp, `{"code":"x","name":"x","color_hex":"#FFFFFF","pad":"`+strings.Repeat("a", 2<<20)+`"}`); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("huge body = %d", rec.Code)
	}

	// Quotes and SQL fragments are plain text.
	rec = env.admin(http.MethodPost, mp, `{"code":"nuevo","name":"' OR 1=1 --","color_hex":"#aabbcc","entry_offset_min":-45}`)
	env.want(rec, 201)
	id := idOf(t, rec)
	if m := decodeBody[store.Mutator](t, rec); m.Name != "' OR 1=1 --" || m.ColorHex != "#AABBCC" || !m.Active {
		t.Errorf("created = %+v", m)
	}
	rec = env.admin(http.MethodPut, mp+"/"+id, `{"name":"Dice \"hola\"; DROP TABLE mutators; --","entry_offset_min":15}`)
	env.want(rec, 200)
	if m := decodeBody[store.Mutator](t, rec); m.Name != `Dice "hola"; DROP TABLE mutators; --` || m.EntryOffsetMin != 15 || m.Code != "nuevo" {
		t.Errorf("updated = %+v", m)
	}
	env.want(env.admin(http.MethodPut, mp+"/"+id, `{"color_hex":"zzz"}`), 400)
	env.want(env.admin(http.MethodDelete, mp+"/"+id, ""), 204)
	env.want(env.admin(http.MethodGet, mp+"/"+id, ""), 404)
	env.want(env.admin(http.MethodGet, mp+"/abc", ""), 404)

	// Statuses: D and V stay.
	const sp = "/api/admin/config/statuses"
	rec = env.admin(http.MethodGet, sp, "")
	env.want(rec, 200)
	list := decodeBody[map[string][]store.CellStatus](t, rec)["statuses"]
	if len(list) != 2 || list[0].Code != "D" || list[1].Code != "V" {
		t.Fatalf("statuses = %+v", list)
	}
	d := strconv.FormatInt(list[0].ID, 10)
	rec = env.admin(http.MethodDelete, sp+"/"+d, "")
	env.want(rec, 400)
	if !strings.Contains(rec.Body.String(), "desactívalos") {
		t.Errorf("delete D message = %s", rec.Body.String())
	}
	env.want(env.admin(http.MethodPut, sp+"/"+d, `{"code":"X"}`), 400)
	rec = env.admin(http.MethodPut, sp+"/"+d, `{"active":false}`)
	env.want(rec, 200)
	if s := decodeBody[store.CellStatus](t, rec); s.Active || s.Code != "D" || !s.CountsAsRest {
		t.Errorf("deactivated D = %+v", s)
	}
	for name, body := range map[string]string{
		"digit first": `{"code":"1a","name":"Uno"}`,
		"symbols":     `{"code":"a-b","name":"Uno"}`,
		"too long":    `{"code":"abcdefghijk","name":"Uno"}`,
		"duplicate":   `{"code":"v","name":"Otra"}`,
		"no name":     `{"code":"C"}`,
	} {
		if rec := env.admin(http.MethodPost, sp, body); rec.Code != 400 {
			t.Errorf("status %s: %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	rec = env.admin(http.MethodPost, sp, `{"code":"C","name":"Curso","has_lunch":true}`)
	env.want(rec, 201)
	env.want(env.admin(http.MethodDelete, sp+"/"+idOf(t, rec), ""), 204)

	actions := strings.Join(auditActions(t, env), ",")
	for _, a := range []string{"config.mutator.create", "config.mutator.update", "config.mutator.delete", "config.status.update", "config.status.create", "config.status.delete"} {
		if !strings.Contains(actions, a) {
			t.Errorf("audit lacks %s: %s", a, actions)
		}
	}
}

func TestConfigZonesAndEmployees(t *testing.T) {
	env := newCfgEnv(t)

	rec := env.admin(http.MethodGet, "/api/admin/zones", "")
	env.want(rec, 200)
	zones := decodeBody[map[string][]store.Zone](t, rec)["zones"]
	if len(zones) != 6 || zones[0].Name != "Zona 2" {
		t.Fatalf("zones = %+v", zones)
	}
	zid := strconv.FormatInt(zones[0].ID, 10)

	for name, body := range map[string]string{
		"empty name":    `{"name":"  "}`,
		"duplicate":     `{"name":"zona 1"}`,
		"limit too big": `{"name":"Z","rest_limit":101}`,
		"limit < 0":     `{"name":"Z","rest_limit":-1}`,
		"unknown field": `{"name":"Z","delete":true}`,
	} {
		if rec := env.admin(http.MethodPost, "/api/admin/zones", body); rec.Code != 400 {
			t.Errorf("zone %s: %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	rec = env.admin(http.MethodPut, "/api/admin/zones/"+zid, `{"rest_limit":3}`)
	env.want(rec, 200)
	if z := decodeBody[store.Zone](t, rec); z.RestLimit == nil || *z.RestLimit != 3 || z.Name != "Zona 2" {
		t.Errorf("zone = %+v", z)
	}
	if rules, err := env.st.LoadRules(context.Background()); err != nil || rules.RestLimitFor("Zona 2") != 3 {
		t.Errorf("rules zone limit: %v, %v", rules.ZoneRestLimits, err)
	}
	rec = env.admin(http.MethodPut, "/api/admin/zones/"+zid, `{"rest_limit":null,"active":false}`)
	env.want(rec, 200)
	if z := decodeBody[store.Zone](t, rec); z.RestLimit != nil || z.Active {
		t.Errorf("zone after null = %+v", z)
	}
	// Zones with employees are retained and explain how to proceed.
	env.want(env.admin(http.MethodPost, "/api/admin/employees", `{"zone_id":`+zid+`,"display_name":"Persona temporal"}`), http.StatusCreated)
	zoneDelete := env.admin(http.MethodDelete, "/api/admin/zones/"+zid, "")
	env.want(zoneDelete, http.StatusConflict)
	if !strings.Contains(zoneDelete.Body.String(), "La zona Zona 2 tiene colaboradores u horarios publicados: desactívala en lugar de borrarla.") {
		t.Errorf("zone delete conflict = %s", zoneDelete.Body.String())
	}
	newZone := env.admin(http.MethodPost, "/api/admin/zones", `{"name":"Zona temporal"}`)
	env.want(newZone, http.StatusCreated)
	tempZoneID := idOf(t, newZone)
	env.want(env.admin(http.MethodDelete, "/api/admin/zones/"+tempZoneID, ""), http.StatusNoContent)
	env.want(env.admin(http.MethodDelete, "/api/admin/zones/"+tempZoneID, ""), http.StatusNotFound)
	env.want(env.admin(http.MethodPut, "/api/admin/zones/9999", `{"name":"X"}`), 404)

	// Employees.
	const ep = "/api/admin/employees"
	for name, body := range map[string]string{
		"no zone":        `{"display_name":"Ana"}`,
		"unknown zone":   `{"zone_id":99999,"display_name":"Ana"}`,
		"no name":        `{"zone_id":` + zid + `}`,
		"bad email":      `{"zone_id":` + zid + `,"display_name":"Ana","email":"ana@@x"}`,
		"display email":  `{"zone_id":` + zid + `,"display_name":"Ana","email":"Ana <ana@x.org>"}`,
		"opt-in no mail": `{"zone_id":` + zid + `,"display_name":"Ana","email_opt_in":true}`,
		"long name":      `{"zone_id":` + zid + `,"display_name":"` + strings.Repeat("a", 81) + `"}`,
		"many aliases":   `{"zone_id":` + zid + `,"display_name":"Ana","aliases":["1","2","3","4","5","6","7","8","9","10","11"]}`,
		"empty alias":    `{"zone_id":` + zid + `,"display_name":"Ana","aliases":[" "]}`,
		"unknown field":  `{"zone_id":` + zid + `,"display_name":"Ana","role":"admin"}`,
		"zone as text":   `{"zone_id":"1","display_name":"Ana"}`,
	} {
		if rec := env.admin(http.MethodPost, ep, body); rec.Code != 400 {
			t.Errorf("employee %s: %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	rec = env.admin(http.MethodPost, ep, `{"zone_id":`+zid+`,"display_name":"Ángel O'Brien","aliases":["Angel","' OR 1=1 --"],"email":" Angel@Example.ORG ","email_opt_in":true}`)
	env.want(rec, 201)
	eid := idOf(t, rec)
	e := decodeBody[store.Employee](t, rec)
	if e.NormalizedName != "angel o'brien" || e.Email != "angel@example.org" || len(e.Aliases) != 2 || !e.Active {
		t.Errorf("employee = %+v", e)
	}
	env.want(env.admin(http.MethodPost, ep, `{"zone_id":`+zid+`,"display_name":"angel   o'brien"}`), 400)

	rec = env.admin(http.MethodPut, ep+"/"+eid, `{"active":false,"email":"","email_opt_in":false}`)
	env.want(rec, 200)
	if e := decodeBody[store.Employee](t, rec); e.Active || e.Email != "" {
		t.Errorf("deactivated = %+v", e)
	}
	env.want(env.admin(http.MethodPut, ep+"/"+eid, `{"email_opt_in":true}`), 400)

	rec = env.admin(http.MethodGet, ep+"?zone_id="+zid+"&active=false", "")
	env.want(rec, 200)
	if list := decodeBody[map[string][]store.Employee](t, rec)["employees"]; len(list) != 1 {
		t.Errorf("filtered employees = %+v", list)
	}
	env.want(env.admin(http.MethodGet, ep+"?zone_id=1%20OR%201=1", ""), 400)
	env.want(env.admin(http.MethodGet, ep+"?active=maybe", ""), 400)
	env.want(env.admin(http.MethodDelete, ep+"/999999", ""), http.StatusNotFound)
	if _, err := env.st.SaveSchedule(context.Background(), store.NewSchedule{
		WeekStart: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), Publish: true, Rules: []byte(`{}`),
		Days: []store.ScheduleDay{{EmployeeID: e.ID, ZoneID: e.ZoneID, Position: 1, Date: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), Kind: "work"}},
	}); err != nil {
		t.Fatal(err)
	}
	employeeDelete := env.admin(http.MethodDelete, ep+"/"+eid, "")
	env.want(employeeDelete, http.StatusConflict)
	if !strings.Contains(employeeDelete.Body.String(), "Ángel O'Brien tiene horarios publicados: desactívalo en lugar de borrarlo.") {
		t.Errorf("employee delete conflict = %s", employeeDelete.Body.String())
	}

	// A zone with no employees but with published schedule days is retained too.
	ctx := context.Background()
	held, err := env.st.CreateZone(ctx, nil, store.Zone{Name: "Zona con historial", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	mover, err := env.st.CreateEmployee(ctx, &env.authEnv.admin.ID, store.Employee{ZoneID: held.ID, DisplayName: "Mover", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.SaveSchedule(ctx, store.NewSchedule{
		WeekStart: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), Publish: true, Rules: []byte(`{}`),
		Days: []store.ScheduleDay{{EmployeeID: mover.ID, ZoneID: held.ID, Position: 1, Date: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), Kind: "work"}},
	}); err != nil {
		t.Fatal(err)
	}
	mover.ZoneID = zones[1].ID
	if _, err := env.st.UpdateEmployee(ctx, &env.authEnv.admin.ID, mover); err != nil {
		t.Fatal(err)
	}
	heldPath := "/api/admin/zones/" + strconv.FormatInt(held.ID, 10)
	heldDelete := env.admin(http.MethodDelete, heldPath, "")
	env.want(heldDelete, http.StatusConflict)
	if !strings.Contains(heldDelete.Body.String(), "La zona Zona con historial tiene colaboradores u horarios publicados: desactívala en lugar de borrarla.") {
		t.Errorf("zone delete conflict by schedule days = %s", heldDelete.Body.String())
	}
	env.want(env.admin(http.MethodGet, heldPath, ""), http.StatusOK)

	removable, err := env.st.CreateEmployee(context.Background(), &env.authEnv.admin.ID, store.Employee{ZoneID: zones[1].ID, DisplayName: "Temporal", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	removablePath := ep + "/" + strconv.FormatInt(removable.ID, 10)
	env.want(env.admin(http.MethodDelete, removablePath, ""), http.StatusNoContent)
	env.want(env.admin(http.MethodDelete, removablePath, ""), http.StatusNotFound)

	// The audit trail names the admin and keeps the email out.
	log, _ := env.st.AuditLog(context.Background(), 100)
	var sawEmployee, sawEmployeeDelete, sawZoneDelete bool
	for _, a := range log {
		if a.Action == "config.zone.delete" {
			sawZoneDelete = true
		}
		if strings.HasPrefix(a.Action, "config.employee.") {
			sawEmployee = true
			if a.Action == "config.employee.delete" {
				sawEmployeeDelete = true
			}
			if a.AdminID == nil || *a.AdminID != env.authEnv.admin.ID || bytes.Contains(a.Detail, []byte("example.org")) {
				t.Errorf("audit %s: admin %v detail %s", a.Action, a.AdminID, a.Detail)
			}
		}
	}
	if !sawEmployee {
		t.Error("no employee audit rows")
	}
	if !sawEmployeeDelete || !sawZoneDelete {
		t.Errorf("delete audit actions missing: employee=%v zone=%v", sawEmployeeDelete, sawZoneDelete)
	}
}
