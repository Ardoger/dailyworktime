package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func TestPublishedDetailAndRenders(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zone := zones[0].ID
	g, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zone, DisplayName: "German", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	rules := []byte(`{"Timezone":"America/Mexico_City"}`)

	// A week with only a draft has nothing published.
	if _, err := st.SaveSchedule(ctx, store.NewSchedule{WeekStart: testWeek, Rules: rules, Days: weekOf(g.ID, zone, 540)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PublishedDetail(ctx, testWeek); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("PublishedDetail of a draft-only week = %v, want ErrNotFound", err)
	}
	pub, err := st.SaveSchedule(ctx, store.NewSchedule{WeekStart: testWeek, Publish: true, Rules: rules, Days: weekOf(g.ID, zone, 540)})
	if err != nil {
		t.Fatal(err)
	}
	// A newer draft does not hide the published version.
	if _, err := st.SaveSchedule(ctx, store.NewSchedule{WeekStart: testWeek, Rules: rules, Days: weekOf(g.ID, zone, 600)}); err != nil {
		t.Fatal(err)
	}
	d, err := st.PublishedDetail(ctx, testWeek)
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != pub.ID || len(d.Days) != 7 || *d.Days[0].Entry != 540 {
		t.Fatalf("PublishedDetail = version %d with %d days, want version %d", d.Version, len(d.Days), pub.Version)
	}

	if _, err := st.Render(ctx, testWeek, g.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Render before saving = %v, want ErrNotFound", err)
	}
	first := store.Render{
		WeekStart: testWeek, EmployeeID: g.ID, ScheduleID: pub.ID,
		ContentHash: strings.Repeat("a", 64), FileName: strings.Repeat("1", 32) + ".png",
	}
	if prev, err := st.SaveRender(ctx, first); err != nil || prev != "" {
		t.Fatalf("first SaveRender = %q, %v", prev, err)
	}
	second := first
	second.ContentHash, second.FileName = strings.Repeat("b", 64), strings.Repeat("2", 32)+".png"
	prev, err := st.SaveRender(ctx, second)
	if err != nil || prev != first.FileName {
		t.Fatalf("second SaveRender = %q, %v; want the first file back", prev, err)
	}
	got, err := st.Render(ctx, testWeek, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentHash != second.ContentHash || got.FileName != second.FileName || got.ScheduleID != pub.ID {
		t.Fatalf("Render = %+v", got)
	}

	// The table only takes server-generated names.
	bad := second
	bad.FileName = "../German.png"
	if _, err := st.SaveRender(ctx, bad); err == nil {
		t.Fatal("SaveRender accepted a file name with a path")
	}
}
