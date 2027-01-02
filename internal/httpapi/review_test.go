package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/jobs"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/workflow"
)

const reviewWeek = "2026-12-14"

// reviewEnv is an admin session over an upload already extracted and in
// review (German and Andrea of Zona 2, optionally a newcomer the extraction
// proposed to create), with the workers running. hook receives every
// published version.
type reviewEnv struct {
	*uploadEnv
	up     store.Upload
	zone   store.Zone
	german store.Employee
	andrea store.Employee
	hook   chan store.Schedule
}

// bodyCase is a request body and the status it must get.
type bodyCase struct {
	name string
	body string
	want int
}

func cellsOf(texts ...string) []store.UploadCell {
	out := make([]store.UploadCell, len(texts))
	for i, s := range texts {
		out[i] = store.UploadCell{Day: i + 1, RawText: s}
	}
	return out
}

// newReviewEnv seeds the review as the extract job leaves it. With the
// default rules there is no conflict in the draft.
func newReviewEnv(t *testing.T, newcomer bool) *reviewEnv {
	t.Helper()
	return newReviewEnvWith(t, newcomer, nil)
}

// newReviewEnvWith also lets the test change the jobs configuration (the
// renderer and sender of the deliveries, say).
func newReviewEnvWith(t *testing.T, newcomer bool, mod func(*jobs.Config)) *reviewEnv {
	t.Helper()
	hook := make(chan store.Schedule, 8)
	cfg := jobs.Config{
		AfterPublish: func(_ context.Context, s store.Schedule) error {
			hook <- s
			return nil
		},
	}
	if mod != nil {
		mod(&cfg)
	}
	env := newUploadEnvWith(t, mexicoCity(t, 2026, time.December, 13, 17), nil, cfg, true)
	ctx := context.Background()

	zones, err := env.st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var zone store.Zone
	for _, z := range zones {
		if z.Name == "Zona 2" {
			zone = z
		}
	}
	if zone.ID == 0 {
		t.Fatal("Zona 2 is not seeded")
	}
	german, err := env.st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone.ID, DisplayName: "German", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	andrea, err := env.st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone.ID, DisplayName: "Andrea", Active: true})
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256([]byte("review"))
	now := time.Now()
	up, err := env.st.CreateUpload(ctx, store.Upload{
		Source: "web", UploadedAt: now, FilePath: "uploads/0123456789abcdef0123456789abcdef.png",
		ContentType: "image/png", SizeBytes: 10, Width: 2, Height: 2, SHA256: sum[:],
		WeekStart: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
	}, now.Add(-time.Hour), func(context.Context, pgx.Tx, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := env.st.TransitionUpload(ctx, up.ID, []string{store.UploadQueued}, store.UploadExtracting, ""); err != nil {
		t.Fatal(err)
	}

	zid := zone.ID
	ex := store.Extraction{Warnings: []string{}, Rows: []store.UploadRow{
		{Index: 0, Kind: "zone", RawName: "Zona 2", ZoneName: zone.Name, ZoneID: &zid},
		{
			Index: 1, Kind: "employee", RawName: "German", ZoneName: zone.Name, ZoneID: &zid, EmployeeID: &german.ID,
			Cells: cellsOf("1:30-2:30", "12:30-2:00", "D", "1-2", "1-2", "D", "4-5"),
		},
		{
			Index: 2, Kind: "employee", RawName: "Andrea", ZoneName: zone.Name, ZoneID: &zid, EmployeeID: &andrea.ID,
			Cells: cellsOf("3-4", "3-4", "D", "2-3", "3-4", "4-5", "D"),
		},
	}}
	if newcomer {
		ex.Rows = append(ex.Rows, store.UploadRow{
			Index: 3, Kind: "employee", RawName: "Nuevo", ZoneName: zone.Name, ZoneID: &zid, Proposal: "new_employee",
			Cells: cellsOf("5-6", "5-6", "5-6", "5-6", "5-6", "5-6", "5-6"),
		})
	}
	rules, err := env.st.LoadRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	emps, err := env.st.Employees(ctx, store.EmployeeFilter{})
	if err != nil {
		t.Fatal(err)
	}
	workflow.Redraft(&ex, workflow.Catalog{Employees: emps}, rules)
	if err := env.st.CompleteExtraction(ctx, up.ID, ex); err != nil {
		t.Fatal(err)
	}
	return &reviewEnv{uploadEnv: env, up: up, zone: zone, german: german, andrea: andrea, hook: hook}
}

func (e *reviewEnv) path(suffix string) string {
	return uploadsPath + "/" + strconv.FormatInt(e.up.ID, 10) + suffix
}

// api calls an admin route, expects the status want and decodes the JSON
// answer.
func (e *reviewEnv) api(method, path, body string, want int) map[string]any {
	e.t.Helper()
	rec := e.admin(method, path, body)
	e.want(rec, want)
	return decodeBody[map[string]any](e.t, rec)
}

// published waits for the next publication, and for its job to finish, so
// the next publish of the same upload is not taken for a double click.
func (e *reviewEnv) published() store.Schedule {
	e.t.Helper()
	var s store.Schedule
	select {
	case s = <-e.hook:
	case <-time.After(30 * time.Second):
		e.t.Fatal("the upload was not published")
	}
	for deadline := time.Now().Add(10 * time.Second); e.count("SELECT count(*) FROM river_job WHERE kind = 'publish' AND state <> 'completed'") > 0; {
		if time.Now().After(deadline) {
			e.t.Fatal("the publish job did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return s
}

// dig walks a decoded JSON value: string keys into objects, ints into arrays.
func dig(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("%v is not an object (looking for %q)", v, k)
			}
			v = m[k]
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				t.Fatalf("%v has no element %d", v, k)
			}
			v = a[k]
		}
	}
	return v
}

func (e *reviewEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func quote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// A review that pointed at a deleted employee or zone keeps loading: the row
// loses the reference and the problems ask to assign it again.
func TestReviewSurvivesDeletingWhatItReferenced(t *testing.T) {
	env := newReviewEnv(t, true)
	ctx := context.Background()

	// Employee: Andrea has no published history, so she can be deleted.
	env.want(env.admin(http.MethodDelete, "/api/admin/employees/"+strconv.FormatInt(env.andrea.ID, 10), ""), http.StatusNoContent)
	out := env.api(http.MethodGet, env.path(""), "", http.StatusOK)
	if dig(t, out, "rows", 2, "employee_id") != nil {
		t.Errorf("row of the deleted employee = %v, want no employee_id", dig(t, out, "rows", 2))
	}
	if !hasRowProblem(dig(t, out, "problems").([]any), 2) {
		t.Errorf("problems = %v, want the one of row 3 asking to assign an employee", dig(t, out, "problems"))
	}

	// Zone: a zone without employees is assigned to the newcomer row, then deleted.
	zone, err := env.st.CreateZone(ctx, nil, store.Zone{Name: "Zona temporal", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	zid := strconv.FormatInt(zone.ID, 10)
	env.api(http.MethodPut, env.path("/rows"), `{"rows":[{"row":3,"zone_id":`+zid+`}]}`, http.StatusOK)
	env.want(env.admin(http.MethodDelete, "/api/admin/zones/"+zid, ""), http.StatusNoContent)
	out = env.api(http.MethodGet, env.path(""), "", http.StatusOK)
	if dig(t, out, "rows", 3, "zone_id") != nil {
		t.Errorf("row of the deleted zone = %v, want no zone_id", dig(t, out, "rows", 3))
	}
	if !hasRowProblem(dig(t, out, "problems").([]any), 3) {
		t.Errorf("problems = %v, want the one of row 4 asking to assign an employee", dig(t, out, "problems"))
	}
}

// hasRowProblem reports whether problems holds the one of the row at index
// (from 0) that asks to assign an employee: "Fila N («…»): asigna un colaborador…".
func hasRowProblem(problems []any, index int) bool {
	prefix := "Fila " + strconv.Itoa(index+1) + " ("
	for _, p := range problems {
		if s, _ := p.(string); strings.HasPrefix(s, prefix) && strings.Contains(s, "asigna un colaborador") {
			return true
		}
	}
	return false
}

func truncate(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

func TestReviewRoutesNeedAnAdminSession(t *testing.T) {
	env := newReviewEnv(t, false)
	for _, rt := range []string{
		"PUT " + env.path("/cells"), "PUT " + env.path("/rows"), "PUT " + env.path("/week"), "POST " + env.path("/publish"),
		"GET /api/admin/weeks", "GET /api/admin/weeks/" + reviewWeek, "POST /api/admin/weeks/" + reviewWeek + "/recalculate",
	} {
		method, path, _ := strings.Cut(rt, " ")
		if got := env.call(method, path, "", `{}`); got.Code != http.StatusUnauthorized {
			t.Errorf("%s without session = %d, want 401", rt, got.Code)
		}
	}
	if n := env.count("SELECT count(*) FROM schedules"); n != 0 {
		t.Errorf("%d schedules saved without a session", n)
	}
}

func TestCorrectingACellRecalculatesEntryAndConflicts(t *testing.T) {
	env := newReviewEnv(t, false)

	before := env.api(http.MethodGet, env.path(""), "", http.StatusOK)
	if n := len(dig(t, before, "rows").([]any)); n != 3 {
		t.Fatalf("rows = %d, want 3", n)
	}
	if c := dig(t, before, "conflicts").([]any); len(c) != 0 {
		t.Fatalf("conflicts before = %v", c)
	}
	if p := dig(t, before, "problems").([]any); len(p) != 0 {
		t.Fatalf("problems before = %v", p)
	}
	if got := dig(t, before, "rows", 1, "cells", 1, "entry"); got != "09:00" {
		t.Fatalf("German martes entry = %v, want 09:00", got)
	}

	// The color was read wrong: German's Tuesday is Descarga (-30 min).
	out := env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":1,"day":2,"mutator":"descarga"}]}`, http.StatusOK)
	cell := dig(t, out, "rows", 1, "cells", 1)
	if dig(t, cell, "entry") != "08:30" || dig(t, cell, "note") != "Descarga" || dig(t, cell, "mutator") != "descarga" ||
		dig(t, cell, "corrected_by_admin") != true {
		t.Errorf("German martes after the correction = %v", cell)
	}

	// Andrea's Tuesday lunch now overlaps German's (12:30-2:00).
	out = env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":2,"day":2,"text":"1-2"}]}`, http.StatusOK)
	conflicts := dig(t, out, "conflicts").([]any)
	if len(conflicts) != 1 || dig(t, conflicts[0], "kind") != "lunch_overlap" || dig(t, conflicts[0], "day") != float64(2) {
		t.Fatalf("conflicts = %v, want one lunch overlap on Tuesday", conflicts)
	}
	if d := dig(t, conflicts[0], "detail").(string); !strings.Contains(d, "Andrea") || !strings.Contains(d, "German") {
		t.Errorf("conflict detail = %q", d)
	}
	if got := dig(t, out, "rows", 2, "cells", 1, "entry"); got != "09:00" {
		t.Errorf("Andrea martes entry = %v, want 09:00", got)
	}

	// Fixing it again clears the conflict.
	out = env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":2,"day":2,"text":"3-4"}]}`, http.StatusOK)
	if c := dig(t, out, "conflicts").([]any); len(c) != 0 {
		t.Errorf("conflicts after fixing = %v", c)
	}
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'upload.cells.update' AND target = $1", "upload:"+strconv.FormatInt(env.up.ID, 10)); n != 3 {
		t.Errorf("audited corrections = %d, want 3", n)
	}
}

func TestCellCorrectionsAreValidatedStrictly(t *testing.T) {
	env := newReviewEnv(t, false)
	huge := `{"cells":[{"row":1,"day":1,"text":"` + strings.Repeat("a", 2<<20) + `"}]}`
	many := `{"cells":[` + strings.Repeat(`{"row":1,"day":1,"text":"D"},`, 300) + `{"row":1,"day":1,"text":"D"}]}`
	for _, tc := range []bodyCase{
		{"empty object", `{}`, http.StatusBadRequest},
		{"no cells", `{"cells":[]}`, http.StatusBadRequest},
		{"unknown field", `{"cells":[{"row":1,"day":2,"text":"D","x":1}]}`, http.StatusBadRequest},
		{"unknown top field", `{"cells":[{"row":1,"day":2,"text":"D"}],"x":1}`, http.StatusBadRequest},
		{"day 8", `{"cells":[{"row":1,"day":8,"text":"D"}]}`, http.StatusBadRequest},
		{"day 0", `{"cells":[{"row":1,"day":0,"text":"D"}]}`, http.StatusBadRequest},
		{"negative row", `{"cells":[{"row":-1,"day":1,"text":"D"}]}`, http.StatusBadRequest},
		{"missing row", `{"cells":[{"day":1,"text":"D"}]}`, http.StatusBadRequest},
		{"nothing to set", `{"cells":[{"row":1,"day":1}]}`, http.StatusBadRequest},
		{"wrong type", `{"cells":[{"row":"1","day":1,"text":"D"}]}`, http.StatusBadRequest},
		{"zone row", `{"cells":[{"row":0,"day":1,"text":"D"}]}`, http.StatusBadRequest},
		{"row out of range", `{"cells":[{"row":99,"day":1,"text":"D"}]}`, http.StatusBadRequest},
		{"unknown mutator", `{"cells":[{"row":1,"day":1,"mutator":"nope"}]}`, http.StatusBadRequest},
		{"control characters", `{"cells":[{"row":1,"day":1,"text":"a\u0000b"}]}`, http.StatusBadRequest},
		{"long text", `{"cells":[{"row":1,"day":1,"text":"` + strings.Repeat("a", 201) + `"}]}`, http.StatusBadRequest},
		{"too many cells", many, http.StatusBadRequest},
		{"huge body", huge, http.StatusRequestEntityTooLarge},
	} {
		if got := env.admin(http.MethodPut, env.path("/cells"), tc.body); got.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, got.Code, tc.want, truncate(got.Body.String()))
		}
	}
	for _, path := range []string{uploadsPath + "/99999/cells", uploadsPath + "/abc/cells"} {
		if got := env.admin(http.MethodPut, path, `{"cells":[{"row":1,"day":1,"text":"D"}]}`); got.Code != http.StatusNotFound {
			t.Errorf("PUT %s = %d, want 404", path, got.Code)
		}
	}
	if n := env.count("SELECT count(*) FROM upload_cells WHERE corrected_by_admin"); n != 0 {
		t.Errorf("%d cells marked as corrected by rejected requests", n)
	}

	// Text typed by the admin is data, whatever it looks like.
	for _, text := range []string{"' OR 1=1 --", "'; DROP TABLE uploads; --", "<img src=x onerror=alert(1)>"} {
		out := env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":1,"day":1,"text":`+quote(text)+`}]}`, http.StatusOK)
		cell := dig(t, out, "rows", 1, "cells", 0)
		if dig(t, cell, "raw_text") != text || dig(t, cell, "parse_error") == "" || dig(t, cell, "entry") != nil {
			t.Errorf("text %q stored as %v", text, cell)
		}
		if p := dig(t, out, "problems").([]any); len(p) == 0 {
			t.Errorf("an unreadable cell must keep the upload from being published")
		}
	}
	if n := env.count("SELECT count(*) FROM uploads"); n != 1 {
		t.Errorf("uploads = %d, want 1", n)
	}
}

func TestPublishCreatesVersionOneWithTheRulesSnapshot(t *testing.T) {
	env := newReviewEnv(t, false)
	env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":1,"day":2,"mutator":"descarga"},{"row":2,"day":2,"text":"1-2"}]}`, http.StatusOK)

	out := env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	if dig(t, out, "id") != float64(env.up.ID) {
		t.Errorf("publish answered %v", out)
	}
	saved := env.published()
	if saved.Version != 1 || saved.Status != store.SchedulePublished || saved.PublishedAt == nil || saved.PublishedBy == nil {
		t.Fatalf("saved = %+v", saved)
	}
	if *saved.PublishedBy != env.authEnv.admin.ID {
		t.Errorf("published_by = %d, want the admin %d", *saved.PublishedBy, env.authEnv.admin.ID)
	}
	if len(saved.ChangedEmployeeIDs) != 2 {
		t.Errorf("first version changed = %v, want both employees", saved.ChangedEmployeeIDs)
	}
	if got := env.api(http.MethodGet, env.path(""), "", http.StatusOK); dig(t, got, "status") != "published" {
		t.Errorf("upload status = %v, want published", dig(t, got, "status"))
	}

	var normal, minutes, code string
	if err := env.pool.QueryRow(context.Background(),
		"SELECT rules_snapshot #>> '{Entries,0,Normal}', rules_snapshot #>> '{ShortLunchMinutes}', rules_snapshot #>> '{Mutators,0,Code}' "+
			"FROM schedules WHERE week_start = $1 AND version = 1", reviewWeek).Scan(&normal, &minutes, &code); err != nil {
		t.Fatal(err)
	}
	if normal != "9:00" || minutes != "30" || code != "descarga" {
		t.Errorf("snapshot = %q, %q, %q", normal, minutes, code)
	}

	list := env.api(http.MethodGet, "/api/admin/weeks", "", http.StatusOK)
	if dig(t, list, "weeks", 0, "week_start") != reviewWeek || dig(t, list, "weeks", 0, "week_end") != "2026-12-20" ||
		dig(t, list, "weeks", 0, "published_version") != float64(1) || dig(t, list, "weeks", 0, "draft_version") != nil {
		t.Errorf("weeks = %v", list)
	}

	week := env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek, "", http.StatusOK)
	if dig(t, week, "version") != float64(1) || dig(t, week, "status") != "published" || dig(t, week, "upload_id") != float64(env.up.ID) {
		t.Fatalf("week = %v", week)
	}
	zone := dig(t, week, "zones", 0)
	if dig(t, zone, "name") != "Zona 2" || len(dig(t, zone, "employees").([]any)) != 2 {
		t.Fatalf("zone = %v", zone)
	}
	german := dig(t, zone, "employees", 0)
	if dig(t, german, "name") != "German" || len(dig(t, german, "days").([]any)) != 7 {
		t.Fatalf("German = %v", german)
	}
	tue := dig(t, german, "days", 1)
	if dig(t, tue, "date") != "2026-12-15" || dig(t, tue, "entry") != "08:30" || dig(t, tue, "lunch_text") != "12:30-2:00" ||
		dig(t, tue, "mutator") != "descarga" || dig(t, tue, "note") != "Descarga" || dig(t, tue, "conflict") != true {
		t.Errorf("German martes = %v", tue)
	}
	if wed := dig(t, german, "days", 2); dig(t, wed, "kind") != "rest" || dig(t, wed, "entry") != nil || dig(t, wed, "note") != "Descanso (D)" {
		t.Errorf("German miércoles = %v", wed)
	}
	conflicts := dig(t, zone, "conflicts").([]any)
	if len(conflicts) != 1 || dig(t, conflicts[0], "label") != "Comida" || dig(t, conflicts[0], "day") != float64(2) ||
		len(dig(t, conflicts[0], "employee_ids").([]any)) != 2 || dig(t, zone, "conflict_days", 0) != float64(2) {
		t.Errorf("conflicts = %v", conflicts)
	}
	if n := env.count("SELECT count(*) FROM audit_log WHERE action IN ('upload.publish.request', 'schedule.publish')"); n != 2 {
		t.Errorf("audited publication entries = %d, want 2", n)
	}
}

func TestChangingTheRulesDoesNotAlterAPublishedVersion(t *testing.T) {
	env := newReviewEnv(t, false)
	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	env.published()

	var days []string
	for d := 1; d <= 7; d++ {
		days = append(days, `{"day":`+strconv.Itoa(d)+`,"entry_normal":"10:00","entry_short_lunch":"11:30"}`)
	}
	env.api(http.MethodPut, "/api/admin/config/day-rules", `{"days":[`+strings.Join(days, ",")+`]}`, http.StatusOK)

	mon := func(week map[string]any) any { return dig(t, week, "zones", 0, "employees", 0, "days", 0, "entry") }
	week := env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek, "", http.StatusOK)
	if dig(t, week, "version") != float64(1) || mon(week) != "09:00" {
		t.Errorf("published version after the rules changed: version %v, Monday entry %v", dig(t, week, "version"), mon(week))
	}
	var normal string
	if err := env.pool.QueryRow(context.Background(),
		"SELECT rules_snapshot #>> '{Entries,0,Normal}' FROM schedules WHERE version = 1").Scan(&normal); err != nil || normal != "9:00" {
		t.Errorf("snapshot Monday entry = %q (%v), want 9:00", normal, err)
	}

	// Recalculating applies the new rules in a new draft version.
	draft := env.api(http.MethodPost, "/api/admin/weeks/"+reviewWeek+"/recalculate", "", http.StatusCreated)
	if dig(t, draft, "version") != float64(2) || dig(t, draft, "status") != "draft" || mon(draft) != "10:00" ||
		dig(t, draft, "published_at") != nil {
		t.Fatalf("recalculated = version %v, status %v, Monday entry %v", dig(t, draft, "version"), dig(t, draft, "status"), mon(draft))
	}
	if n := len(dig(t, draft, "versions").([]any)); n != 2 {
		t.Errorf("versions = %d, want 2", n)
	}

	week = env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek, "", http.StatusOK)
	if dig(t, week, "version") != float64(1) || dig(t, week, "status") != "published" || mon(week) != "09:00" {
		t.Errorf("the default view must stay on the published version: %v %v", dig(t, week, "version"), mon(week))
	}
	week = env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek+"?version=2", "", http.StatusOK)
	if dig(t, week, "status") != "draft" || mon(week) != "10:00" {
		t.Errorf("version 2 = %v, Monday entry %v", dig(t, week, "status"), mon(week))
	}
	list := env.api(http.MethodGet, "/api/admin/weeks", "", http.StatusOK)
	if dig(t, list, "weeks", 0, "published_version") != float64(1) || dig(t, list, "weeks", 0, "draft_version") != float64(2) {
		t.Errorf("weeks = %v", list)
	}
	if got := env.count("SELECT count(*) FROM schedules WHERE status = 'published'"); got != 1 {
		t.Errorf("published versions = %d, want 1", got)
	}
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'schedule.recalculate'"); n != 1 {
		t.Errorf("audited recalculations = %d, want 1", n)
	}

	for _, tc := range []bodyCase{
		{"POST /api/admin/weeks/2026-01-05/recalculate", "", http.StatusNotFound},
		{"POST /api/admin/weeks/2026-12-15/recalculate", "", http.StatusNotFound},
		{"GET /api/admin/weeks/2026-12-15", "", http.StatusNotFound},
		{"GET /api/admin/weeks/hola", "", http.StatusNotFound},
		{"GET /api/admin/weeks/2026-01-05", "", http.StatusNotFound},
		{"GET /api/admin/weeks/" + reviewWeek + "?version=0", "", http.StatusBadRequest},
		{"GET /api/admin/weeks/" + reviewWeek + "?version=x", "", http.StatusBadRequest},
		{"GET /api/admin/weeks/" + reviewWeek + "?version=9", "", http.StatusNotFound},
	} {
		method, path, _ := strings.Cut(tc.name, " ")
		if got := env.admin(method, path, tc.body); got.Code != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, got.Code, tc.want)
		}
	}
}

func TestRepublishingDetectsTheEmployeesThatChanged(t *testing.T) {
	env := newReviewEnv(t, false)
	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	first := env.published()
	if first.Version != 1 || len(first.ChangedEmployeeIDs) != 2 {
		t.Fatalf("first = %+v", first)
	}

	// The same schedule again: nobody changed.
	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	same := env.published()
	if same.Version != 2 || len(same.ChangedEmployeeIDs) != 0 {
		t.Fatalf("republished without changes = %+v", same)
	}

	// Only Andrea's Saturday changes.
	env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":2,"day":6,"text":"D"}]}`, http.StatusOK)
	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	third := env.published()
	if third.Version != 3 || len(third.ChangedEmployeeIDs) != 1 || third.ChangedEmployeeIDs[0] != env.andrea.ID {
		t.Fatalf("changed = %+v, want only Andrea (%d)", third, env.andrea.ID)
	}
	week := env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek, "", http.StatusOK)
	if dig(t, week, "version") != float64(3) || len(dig(t, week, "changed_employee_ids").([]any)) != 1 {
		t.Errorf("week = %v", week)
	}
	if n := env.count("SELECT count(*) FROM schedules WHERE week_start = $1", reviewWeek); n != 3 {
		t.Errorf("versions = %d, want 3", n)
	}
}

func TestRowCorrections(t *testing.T) {
	env := newReviewEnv(t, true)
	ctx := context.Background()

	// The newcomer is only a proposal: the upload cannot be published yet.
	rec := env.admin(http.MethodPost, env.path("/publish"), "")
	env.want(rec, http.StatusConflict)
	problems := dig(t, decodeBody[map[string]any](t, rec), "problems").([]any)
	if len(problems) != 1 || !strings.Contains(problems[0].(string), "Fila 4") {
		t.Errorf("problems = %v", problems)
	}
	if n := env.count("SELECT count(*) FROM schedules"); n != 0 {
		t.Errorf("%d schedules saved for an upload with problems", n)
	}

	zones, err := env.st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var zone1 store.Zone
	for _, z := range zones {
		if z.Name == "Zona 1" {
			zone1 = z
		}
	}
	stranger, err := env.st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone1.ID, DisplayName: "Otro", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []bodyCase{
		{"no actions", `{"rows":[{"row":3}]}`, http.StatusBadRequest},
		{"two actions", `{"rows":[{"row":3,"employee_id":1,"accept_proposal":true}]}`, http.StatusBadRequest},
		{"unknown field", `{"rows":[{"row":3,"accept_proposal":true,"x":1}]}`, http.StatusBadRequest},
		{"no rows", `{"rows":[]}`, http.StatusBadRequest},
		{"bad employee", `{"rows":[{"row":3,"employee_id":0}]}`, http.StatusBadRequest},
		{"unknown employee", `{"rows":[{"row":3,"employee_id":99999}]}`, http.StatusBadRequest},
		{"employee of another zone", `{"rows":[{"row":3,"employee_id":` + strconv.FormatInt(stranger.ID, 10) + `}]}`, http.StatusBadRequest},
		{"unknown zone", `{"rows":[{"row":3,"zone_id":99999}]}`, http.StatusBadRequest},
		{"no proposal", `{"rows":[{"row":1,"accept_proposal":true}]}`, http.StatusBadRequest},
		{"employee on a zone row", `{"rows":[{"row":0,"employee_id":` + strconv.FormatInt(env.german.ID, 10) + `}]}`, http.StatusBadRequest},
		{"row out of range", `{"rows":[{"row":42,"accept_proposal":true}]}`, http.StatusBadRequest},
		{"accept false", `{"rows":[{"row":3,"accept_proposal":false}]}`, http.StatusBadRequest},
	} {
		if got := env.admin(http.MethodPut, env.path("/rows"), tc.body); got.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, got.Code, tc.want, truncate(got.Body.String()))
		}
	}
	if n := env.count("SELECT count(*) FROM employees"); n != 3 {
		t.Errorf("employees = %d, want 3: a rejected correction created one", n)
	}

	// Accepting the proposal creates the employee in the row's zone.
	out := env.api(http.MethodPut, env.path("/rows"), `{"rows":[{"row":3,"accept_proposal":true}]}`, http.StatusOK)
	if dig(t, out, "rows", 3, "proposal") != "" || dig(t, out, "rows", 3, "employee_id") == nil || len(dig(t, out, "problems").([]any)) != 0 {
		t.Fatalf("after accepting: %v", dig(t, out, "rows", 3))
	}
	created, err := env.st.Employees(ctx, store.EmployeeFilter{ZoneID: &env.zone.ID})
	if err != nil {
		t.Fatal(err)
	}
	var newcomer store.Employee
	for _, e := range created {
		if e.DisplayName == "Nuevo" {
			newcomer = e
		}
	}
	if newcomer.ID == 0 || !newcomer.Active || dig(t, out, "rows", 3, "employee_id") != float64(newcomer.ID) {
		t.Errorf("created employee = %+v", newcomer)
	}
	// Four employees were created (three by the test) and the correction is audited.
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'config.employee.create'"); n != 4 {
		t.Errorf("audited employee creations = %d, want 4", n)
	}
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'upload.rows.update'"); n != 1 {
		t.Errorf("audited row corrections = %d, want 1", n)
	}

	// The same employee in two rows keeps the upload from being published.
	out = env.api(http.MethodPut, env.path("/rows"), `{"rows":[{"row":3,"employee_id":`+strconv.FormatInt(env.andrea.ID, 10)+`}]}`, http.StatusOK)
	if p := dig(t, out, "problems").([]any); len(p) != 1 || !strings.Contains(p[0].(string), "ya está en la fila 3") {
		t.Errorf("problems = %v", p)
	}
	// Changing the row's zone lets the employee go: it must be chosen again.
	out = env.api(http.MethodPut, env.path("/rows"), `{"rows":[{"row":3,"zone_id":`+strconv.FormatInt(zone1.ID, 10)+`}]}`, http.StatusOK)
	if dig(t, out, "rows", 3, "zone_name") != "Zona 1" || dig(t, out, "rows", 3, "employee_id") != nil {
		t.Errorf("after the zone change: %v", dig(t, out, "rows", 3))
	}
	out = env.api(http.MethodPut, env.path("/rows"), `{"rows":[{"row":3,"employee_id":`+strconv.FormatInt(stranger.ID, 10)+`}]}`, http.StatusOK)
	if p := dig(t, out, "problems").([]any); len(p) != 0 {
		t.Fatalf("problems = %v", p)
	}

	// Published, the three people are in the schedule, each in their zone.
	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	if saved := env.published(); len(saved.ChangedEmployeeIDs) != 3 {
		t.Errorf("changed = %v", saved.ChangedEmployeeIDs)
	}
	week := env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek, "", http.StatusOK)
	if n := len(dig(t, week, "zones").([]any)); n != 2 {
		t.Errorf("zones = %d, want 2: %v", n, week)
	}
}

func TestZoneRowAcceptsTheProposedZone(t *testing.T) {
	env := newReviewEnv(t, false)
	ctx := context.Background()
	seed := func(rows ...store.UploadRow) {
		t.Helper()
		err := env.st.EditUpload(ctx, env.up.ID, nil, "test.seed", func(_ context.Context, e *store.UploadEdit) (any, error) {
			e.Extraction.Rows = append(e.Extraction.Rows, rows...)
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// A zone the catalog does not know, with a person under it.
	seed(
		store.UploadRow{Index: 3, Kind: "zone", RawName: "Zona Nueva", ZoneName: "Zona Nueva", Proposal: "new_zone"},
		store.UploadRow{
			Index: 4, Kind: "employee", RawName: "Lupe", ZoneName: "Zona Nueva", Proposal: "new_employee",
			Cells: cellsOf("D", "D", "D", "D", "D", "D", "D"),
		},
	)

	// The employee cannot be created before its zone exists.
	if got := env.admin(http.MethodPut, env.path("/rows"), `{"rows":[{"row":4,"accept_proposal":true}]}`); got.Code != http.StatusBadRequest {
		t.Errorf("employee without a zone = %d, want 400", got.Code)
	}
	out := env.api(http.MethodPut, env.path("/rows"), `{"rows":[{"row":3,"accept_proposal":true},{"row":4,"accept_proposal":true}]}`, http.StatusOK)
	if dig(t, out, "rows", 3, "zone_id") == nil || dig(t, out, "rows", 4, "zone_id") != dig(t, out, "rows", 3, "zone_id") ||
		dig(t, out, "rows", 4, "employee_id") == nil || dig(t, out, "rows", 4, "zone_name") != "Zona Nueva" {
		t.Errorf("rows after accepting the zone: %v %v", dig(t, out, "rows", 3), dig(t, out, "rows", 4))
	}

	// A proposal whose name already exists is refused: assign the existing one.
	seed(store.UploadRow{Index: 5, Kind: "zone", RawName: "zona nueva", ZoneName: "zona nueva", Proposal: "new_zone"})
	if got := env.admin(http.MethodPut, env.path("/rows"), `{"rows":[{"row":5,"accept_proposal":true}]}`); got.Code != http.StatusBadRequest {
		t.Errorf("duplicate zone = %d, want 400", got.Code)
	}
}

func TestWeekCorrection(t *testing.T) {
	env := newReviewEnv(t, false)
	for _, tc := range []bodyCase{
		{"missing", `{}`, http.StatusBadRequest},
		{"not a date", `{"week_start":"hola"}`, http.StatusBadRequest},
		{"not a monday", `{"week_start":"2026-12-22"}`, http.StatusBadRequest},
		{"unknown field", `{"week_start":"2026-12-21","x":1}`, http.StatusBadRequest},
		{"too far ahead", `{"week_start":"2030-01-07"}`, http.StatusBadRequest},
		{"too far back", `{"week_start":"2020-01-06"}`, http.StatusBadRequest},
		{"wrong type", `{"week_start":20261221}`, http.StatusBadRequest},
	} {
		if got := env.admin(http.MethodPut, env.path("/week"), tc.body); got.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, got.Code, tc.want)
		}
	}
	out := env.api(http.MethodPut, env.path("/week"), `{"week_start":"2026-12-21"}`, http.StatusOK)
	if dig(t, out, "week_start") != "2026-12-21" || dig(t, out, "week_end") != "2026-12-27" {
		t.Errorf("week = %v - %v", dig(t, out, "week_start"), dig(t, out, "week_end"))
	}

	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	if saved := env.published(); saved.WeekStart.Format(time.DateOnly) != "2026-12-21" {
		t.Errorf("published week = %v", saved.WeekStart)
	}
	// Once published, the week is not moved: it is recalculated.
	if got := env.admin(http.MethodPut, env.path("/week"), `{"week_start":"2026-12-14"}`); got.Code != http.StatusConflict {
		t.Errorf("moving a published week = %d, want 409", got.Code)
	}
}

func TestCorrectionsNeedAnUploadInReview(t *testing.T) {
	env := newReviewEnv(t, false)
	body, ct := multipartFile(t, "file", pngOf(t, 4, 4, 9))
	rec := env.uploadEnv.send(body, ct)
	env.want(rec, http.StatusCreated)
	queued := idOf(t, rec)

	for _, rt := range []struct{ method, suffix, body string }{
		{http.MethodPut, "/cells", `{"cells":[{"row":1,"day":1,"text":"D"}]}`},
		{http.MethodPut, "/rows", `{"rows":[{"row":1,"zone_id":1}]}`},
		{http.MethodPut, "/week", `{"week_start":"2026-12-21"}`},
		{http.MethodPost, "/publish", ""},
	} {
		if got := env.admin(rt.method, uploadsPath+"/"+queued+rt.suffix, rt.body); got.Code != http.StatusConflict {
			t.Errorf("%s %s on an upload that is not in review = %d, want 409", rt.method, rt.suffix, got.Code)
		}
	}
	if got := env.admin(http.MethodPost, uploadsPath+"/99999/publish", ""); got.Code != http.StatusNotFound {
		t.Errorf("publish of an unknown upload = %d, want 404", got.Code)
	}
}
