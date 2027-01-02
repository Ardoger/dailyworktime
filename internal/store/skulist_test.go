package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func TestLatestSKUEntries(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	// The microseconds decide some positions below.
	base := time.Date(2026, time.December, 10, 10, 0, 0, 123457000, time.UTC)
	create := func(sku string, at time.Time) store.SKUEntry {
		t.Helper()
		e, err := st.CreateSKUEntry(ctx, nil, store.SKUEntry{SKU: sku, Price: "1", PhotoPath: "skus/x.jpg", SavedBy: "Andrea", CreatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	page := func(before *store.SKUCursor, limit int) []store.SKUEntry {
		t.Helper()
		out, err := st.LatestSKUEntries(ctx, store.SKUFilter{}, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	if got := page(nil, 3); len(got) != 0 {
		t.Errorf("empty table = %+v", got)
	}

	// 1 and 2 also have older captures; 2, 3 and 4 tie, so the id decides.
	one := create("1", base.Add(time.Hour))
	create("2", base)
	two := create("2", base)
	three := create("3", base)
	four := create("4", base)
	five := create("5", base.Add(-time.Microsecond))
	create("1", base.Add(-time.Hour))
	create("2", base.Add(-time.Hour))
	want := []store.SKUEntry{one, four, three, two, five}

	for limit := 1; limit <= len(want)+1; limit++ {
		var got []store.SKUEntry
		var before *store.SKUCursor
		for p := page(nil, limit); len(p) > 0 && len(got) <= len(want); p = page(before, limit) {
			got = append(got, p...)
			last := p[len(p)-1]
			before = &store.SKUCursor{CreatedAt: last.CreatedAt, ID: last.ID}
		}
		if len(got) != len(want) {
			t.Fatalf("limit %d: %d entries, want %d", limit, len(got), len(want))
		}
		for i := range want {
			if got[i].ID != want[i].ID {
				t.Errorf("limit %d: entry %d is SKU %s (id %d), want %s (id %d)", limit, i, got[i].SKU, got[i].ID, want[i].SKU, want[i].ID)
			}
		}
	}
}
