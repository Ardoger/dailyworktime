package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func TestSKUEntries(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	const sku = "7501055300075"

	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	emp, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zones[0].ID, DisplayName: "Andrea", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateAdmin(ctx, "sku@example.org", "$argon2id$test")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.LatestSKUEntry(ctx, sku); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("latest of a missing sku: %v, want ErrNotFound", err)
	}
	if _, err := st.SKUEntry(ctx, 999999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing entry: %v, want ErrNotFound", err)
	}

	older := time.Date(2026, time.December, 10, 10, 0, 0, 0, time.UTC)
	newer := older.AddDate(0, 0, 1)
	create := func(adminID *int64, e store.SKUEntry) store.SKUEntry {
		t.Helper()
		out, err := st.CreateSKUEntry(ctx, adminID, e)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// The newest date wins whatever the insertion order; a tie goes to the last id.
	e1 := create(nil, store.SKUEntry{SKU: sku, Price: "31", PhotoPath: "skus/1.jpg", SavedBy: "Andrea", EmployeeID: &emp.ID, CreatedAt: newer})
	e2 := create(&admin.ID, store.SKUEntry{SKU: sku, Price: "9999999999.99", PhotoPath: "skus/2.jpg", SavedBy: "Admin", CreatedAt: newer})
	e3 := create(nil, store.SKUEntry{SKU: sku, Price: "29.5", PhotoPath: "skus/3.jpg", SavedBy: "Andrea", EmployeeID: &emp.ID, CreatedAt: older})
	create(nil, store.SKUEntry{SKU: "123", Price: "0", PhotoPath: "skus/4.jpg", SavedBy: "Andrea", CreatedAt: newer})
	if e1.Price != "31.00" || e2.Price != "9999999999.99" || e3.Price != "29.50" {
		t.Errorf("prices = %s, %s, %s", e1.Price, e2.Price, e3.Price)
	}

	if latest, err := st.LatestSKUEntry(ctx, sku); err != nil || latest.ID != e2.ID {
		t.Errorf("latest = %+v, %v; want id %d", latest, err, e2.ID)
	}
	if n, err := st.CountSKUEntries(ctx, sku); err != nil || n != 3 {
		t.Errorf("count = %d, %v", n, err)
	}
	if h, err := st.SKUHistory(ctx, sku, 50); err != nil || len(h) != 3 || h[0].ID != e2.ID || h[1].ID != e1.ID || h[2].ID != e3.ID {
		t.Errorf("history = %+v, %v", h, err)
	}
	if h, err := st.SKUHistory(ctx, sku, 2); err != nil || len(h) != 2 {
		t.Errorf("history of 2 = %+v, %v", h, err)
	}

	// Only the admin's entry is audited, with who it was.
	log, err := st.AuditLog(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	var audited int
	for _, a := range log {
		if a.Action == "sku.create" {
			audited++
			if a.AdminID == nil || *a.AdminID != admin.ID {
				t.Errorf("audit = %+v", a)
			}
		}
	}
	if audited != 1 {
		t.Errorf("%d sku.create audits, want 1", audited)
	}

	// Deleting the employee keeps the entries and their author's name.
	if err := st.DeleteEmployee(ctx, nil, emp.ID); err != nil {
		t.Fatal(err)
	}
	if e, err := st.SKUEntry(ctx, e1.ID); err != nil || e.EmployeeID != nil || e.SavedBy != "Andrea" {
		t.Errorf("entry after deleting the employee = %+v, %v", e, err)
	}
}
