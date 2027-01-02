package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
	"github.com/Ardoger/dailyworktime/migrations"
)

// zoneCases covers the three rules and their limits.
var zoneCases = map[string]string{
	"5717553":               "5",
	"1369742":               "1",
	"9123456":               "9", // 7 digits
	"0":                     "0",
	"0000000":               "0",
	"00000000":              "ropa",
	"12345678":              "ropa", // 8 digits
	"756234010":             "ropa",
	"91234567":              "udi", // 8 digits
	"19999999":              "ropa",
	strings.Repeat("9", 32): "udi",
}

func TestSKUProductsMigrationFillsExistingSKUs(t *testing.T) {
	pool := storetest.Pool(t)
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 15); err != nil {
		t.Fatalf("down to 15: %v", err)
	}
	for sku := range zoneCases {
		if _, err := pool.Exec(ctx,
			"INSERT INTO sku_entries (sku, price, photo_path, saved_by) SELECT $1::text, n, 'skus/x.jpg', 'Andrea' FROM generate_series(1, 2) n", sku); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate with data: %v", err)
	}

	var products int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM sku_products").Scan(&products); err != nil || products != len(zoneCases) {
		t.Errorf("%d products, %v; want %d", products, err, len(zoneCases))
	}
	st := store.New(pool)
	for sku, zone := range zoneCases {
		e, err := st.LatestSKUEntry(ctx, sku)
		if err != nil || e.Price != "2.00" || e.Zone != zone || e.Description != "" || e.ComTitle != "" {
			t.Errorf("%s = %+v, %v; want zone %s", sku, e, err, zone)
		}
	}
	zones, err := st.SKUZones(ctx)
	want := []store.SKUZoneCount{{Zone: "0", Total: 2}, {Zone: "1", Total: 1}, {Zone: "5", Total: 1}, {Zone: "9", Total: 1}, {Zone: "ropa", Total: 4}, {Zone: "udi", Total: 2}}
	if err != nil || !slices.Equal(zones, want) {
		t.Errorf("zones = %v, %v; want %v", zones, err, want)
	}
}

func TestSKUTexts(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	capture := func(sku, description string) store.SKUEntry {
		t.Helper()
		e, err := st.CreateSKUEntry(ctx, nil, store.SKUEntry{
			SKU: sku, Price: "1", PhotoPath: "skus/x.jpg", SavedBy: "Andrea", CreatedAt: time.Now(), Description: description,
		})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}

	if _, err := st.UpdateSKUTexts(ctx, nil, "5717553", "a", "b"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("texts of a missing sku: %v, want ErrNotFound", err)
	}
	if e := capture("5717553", ""); e.Description != "" || e.ComTitle != "" || e.Zone != "5" {
		t.Errorf("first capture = %+v", e)
	}
	p, err := st.UpdateSKUTexts(ctx, nil, "5717553", "Carro", "Montable Eléctrico")
	if want := (store.SKUProduct{SKU: "5717553", Description: "Carro", ComTitle: "Montable Eléctrico", Zone: "5"}); err != nil || p != want {
		t.Errorf("updated = %+v, %v", p, err)
	}
	if e := capture("5717553", ""); e.Description != "Carro" || e.ComTitle != "Montable Eléctrico" {
		t.Errorf("capture without description = %+v", e)
	}
	if e := capture("5717553", "Camión rojo"); e.Description != "Camión rojo" || e.ComTitle != "Montable Eléctrico" {
		t.Errorf("capture with description = %+v", e)
	}
	// The search follows the new description and forgets the old one.
	for text, want := range map[string]int{"camion": 1, "carro": 0} {
		if got, err := st.LatestSKUEntries(ctx, store.SKUFilter{Text: text}, nil, 9); err != nil || len(got) != want {
			t.Errorf("search %q = %d entries, %v; want %d", text, len(got), err, want)
		}
	}
}

func TestSKUSearchText(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	for _, p := range []store.SKUProduct{
		{SKU: "1", Description: "Carro rojo", ComTitle: "Montable Eléctrico Ñandú"},
		{SKU: "2", Description: "MONTABLE azul", ComTitle: ""},
		{SKU: "3", Description: "Crema 100% natural", ComTitle: `a_b c\d`},
		{SKU: "4", Description: "Crema 1000 natural", ComTitle: "axb c/d"},
		{SKU: "5", Description: "Cafe\xcc\x81 pingüino", ComTitle: "Façade"}, // decomposed accent
		{SKU: "6"},
	} {
		if _, err := st.CreateSKUEntry(ctx, nil, store.SKUEntry{SKU: p.SKU, Price: "1", PhotoPath: "skus/x.jpg", SavedBy: "Andrea", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateSKUTexts(ctx, nil, p.SKU, p.Description, p.ComTitle); err != nil {
			t.Fatal(err)
		}
	}
	for text, want := range map[string]string{
		"":                   "1,2,3,4,5,6",
		"  ":                 "1,2,3,4,5,6",
		"montable":           "1,2",
		"ontabl":             "1,2",
		"electrico":          "1",
		"ELÉCTRICO":          "1",
		"ele\xcc\x81ctrico":  "1", // decomposed accent
		"nandu":              "1",
		"electrico rojo":     "1", // one word in each text, in any order
		"  rojo   montable ": "1",
		"montable verde":     "",
		"rojomontable":       "", // not across the two texts
		"cafe":               "5",
		"café pinguino":      "5",
		"facade":             "5",
		"100%":               "3",
		"%":                  "3",
		"_":                  "3",
		"a_b":                "3",
		`c\d`:                "3",
		`\`:                  "3",
		"' OR 1=1 --":        "",
	} {
		got, err := st.LatestSKUEntries(ctx, store.SKUFilter{Text: text}, nil, 50)
		if err != nil {
			t.Errorf("search %q: %v", text, err)
			continue
		}
		var skus []string
		for _, e := range got {
			skus = append(skus, e.SKU)
		}
		slices.Sort(skus)
		if s := strings.Join(skus, ","); s != want {
			t.Errorf("search %q = %s, want %s", text, s, want)
		}
	}
}
