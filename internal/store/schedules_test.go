package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

var testWeek = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

// weekOf returns seven days of one employee, all with the given entry.
func weekOf(emp, zone int64, entry int) []store.ScheduleDay {
	out := make([]store.ScheduleDay, 7)
	for i := range out {
		e := entry
		out[i] = store.ScheduleDay{
			EmployeeID: emp, ZoneID: zone, Position: int(emp), Date: testWeek.AddDate(0, 0, i), Kind: "work", Entry: &e, RawText: "1-2",
		}
	}
	return out
}

func TestSaveScheduleVersionsAndChangedEmployees(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zone := zones[0].ID
	a, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone, DisplayName: "Andrea", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone, DisplayName: "German", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	rules := []byte(`{"ShortLunchMinutes":30}`)
	days := append(weekOf(a.ID, zone, 540), weekOf(g.ID, zone, 540)...)
	save := func(publish bool, days []store.ScheduleDay, job *int64) store.Schedule {
		t.Helper()
		s, err := st.SaveSchedule(ctx, store.NewSchedule{
			WeekStart: testWeek, Publish: publish, JobID: job, Rules: rules, Days: days,
			Conflicts: []store.ScheduleConflict{{ZoneID: &zone, ZoneName: "Zona 2", Date: testWeek, Kind: "rest_limit", EmployeeIDs: []int64{a.ID}, Detail: "x"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// A draft takes a version number but is not published and notifies nobody.
	draft := save(false, days, nil)
	if draft.Version != 1 || draft.Status != store.ScheduleDraft || draft.PublishedAt != nil || len(draft.ChangedEmployeeIDs) != 0 {
		t.Fatalf("draft = %+v", draft)
	}
	first := save(true, days, nil)
	if first.Version != 2 || first.Status != store.SchedulePublished || first.PublishedAt == nil ||
		!reflect.DeepEqual(first.ChangedEmployeeIDs, []int64{a.ID, g.ID}) {
		t.Fatalf("first published = %+v", first)
	}
	// Same days: nobody changed. One day of German differs: only German.
	if same := save(true, days, nil); same.Version != 3 || len(same.ChangedEmployeeIDs) != 0 {
		t.Fatalf("same = %+v", same)
	}
	changed := append(weekOf(a.ID, zone, 540), weekOf(g.ID, zone, 540)...)
	later := 570
	changed[7+3].Entry = &later
	if third := save(true, changed, nil); third.Version != 4 || !reflect.DeepEqual(third.ChangedEmployeeIDs, []int64{g.ID}) {
		t.Fatalf("third = %+v", third)
	}
	// Whoever leaves the week is not listed; whoever joins it counts as changed.
	if fourth := save(true, weekOf(a.ID, zone, 540), nil); fourth.Version != 5 || len(fourth.ChangedEmployeeIDs) != 0 {
		t.Fatalf("fourth = %+v", fourth)
	}
	if fifth := save(true, changed, nil); fifth.Version != 6 || !reflect.DeepEqual(fifth.ChangedEmployeeIDs, []int64{g.ID}) {
		t.Fatalf("fifth = %+v", fifth)
	}

	// A job that saved its version gets it back instead of saving another.
	job := int64(77)
	one := save(true, days, &job)
	if again := save(true, days, &job); again.ID != one.ID || again.Version != one.Version {
		t.Errorf("retried job saved %+v after %+v", again, one)
	}

	d, err := st.ScheduleDetail(ctx, testWeek, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != one.ID || len(d.Days) != 14 || len(d.Conflicts) != 1 || !reflect.DeepEqual(d.Conflicts[0].EmployeeIDs, []int64{a.ID}) ||
		d.Days[0].Entry == nil || *d.Days[0].Entry != 540 {
		t.Errorf("newest published detail = %+v", d.Schedule)
	}
	var snapshot map[string]int
	if err := json.Unmarshal(d.Rules, &snapshot); err != nil || snapshot["ShortLunchMinutes"] != 30 {
		t.Errorf("rules snapshot = %s (%v)", d.Rules, err)
	}
	if v1, err := st.ScheduleDetail(ctx, testWeek, 1); err != nil || v1.Status != store.ScheduleDraft {
		t.Errorf("version 1 = %+v, %v", v1.Schedule, err)
	}
	if _, err := st.ScheduleDetail(ctx, testWeek, 99); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown version: %v, want ErrNotFound", err)
	}
	weeks, err := st.Weeks(ctx, 10)
	if err != nil || len(weeks) != 1 || weeks[0].Versions != 7 || weeks[0].PublishedVersion == nil || *weeks[0].PublishedVersion != 7 ||
		weeks[0].DraftVersion == nil || *weeks[0].DraftVersion != 1 {
		t.Errorf("weeks = %+v, %v", weeks, err)
	}
}

func TestSaveSchedulePublishesItsUpload(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	up := extractingUpload(t, st, "publish")
	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zone := zones[0].ID
	e, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone, DisplayName: "German", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	in := store.NewSchedule{
		WeekStart: testWeek, UploadID: &up.ID, Publish: true, Rules: []byte(`{}`), Days: weekOf(e.ID, zone, 540),
	}

	// Still extracting: nothing is saved.
	if _, err := st.SaveSchedule(ctx, in); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("publishing an upload that is extracting: %v, want ErrNotFound", err)
	}
	if weeks, err := st.Weeks(ctx, 10); err != nil || len(weeks) != 0 {
		t.Fatalf("weeks after the refused publication = %+v, %v", weeks, err)
	}

	if err := st.CompleteExtraction(ctx, up.ID, store.Extraction{}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSchedule(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := st.Upload(ctx, up.ID)
	if err != nil || got.Status != store.UploadPublished {
		t.Errorf("upload = %+v, %v", got, err)
	}
	// A draft of the same upload leaves it as it is.
	in.Publish = false
	if _, err := st.SaveSchedule(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Upload(ctx, up.ID); got.Status != store.UploadPublished {
		t.Errorf("upload status after a draft = %q", got.Status)
	}
}

func TestEditUploadNeedsReviewAndRollsBack(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	up := extractingUpload(t, st, "edit")
	touch := func(context.Context, *store.UploadEdit) (any, error) { return nil, nil }

	if err := st.EditUpload(ctx, up.ID, nil, "test.edit", touch); !errors.Is(err, store.ErrBadState) {
		t.Fatalf("editing an upload that is extracting: %v, want ErrBadState", err)
	}
	if err := st.EditUpload(ctx, 99999, nil, "test.edit", touch); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("editing an unknown upload: %v, want ErrNotFound", err)
	}
	if err := st.CompleteExtraction(ctx, up.ID, store.Extraction{Warnings: []string{"w"}}); err != nil {
		t.Fatal(err)
	}

	// A failed correction leaves no trace; a good one is stored with its audit entry.
	boom := errors.New("boom")
	err := st.EditUpload(ctx, up.ID, nil, "test.edit", func(_ context.Context, e *store.UploadEdit) (any, error) {
		e.Extraction.Warnings = []string{"changed"}
		e.Upload.WeekStart = testWeek.AddDate(0, 0, 7)
		return nil, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("edit error = %v", err)
	}
	ex, err := st.UploadExtraction(ctx, up.ID)
	if err != nil || !reflect.DeepEqual(ex.Warnings, []string{"w"}) {
		t.Fatalf("extraction after the failed edit = %+v, %v", ex, err)
	}

	err = st.EditUpload(ctx, up.ID, nil, "test.edit", func(_ context.Context, e *store.UploadEdit) (any, error) {
		e.Extraction.Warnings = []string{"changed"}
		e.Upload.WeekStart = testWeek.AddDate(0, 0, 7)
		return map[string]any{"ok": true}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ex, err = st.UploadExtraction(ctx, up.ID)
	if err != nil || !reflect.DeepEqual(ex.Warnings, []string{"changed"}) {
		t.Fatalf("extraction after the edit = %+v, %v", ex, err)
	}
	got, err := st.Upload(ctx, up.ID)
	if err != nil || !got.WeekStart.Equal(testWeek.AddDate(0, 0, 7)) {
		t.Errorf("week after the edit = %v, %v", got.WeekStart, err)
	}
}
