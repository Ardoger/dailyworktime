package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// SKUEntry is one row of sku_entries: a price and photo captured for a SKU.
// Price is a decimal string, never a float. EmployeeID is nil when an admin
// saved it or the employee was deleted; SavedBy stays.
type SKUEntry struct {
	ID         int64
	SKU        string
	Price      string
	PhotoPath  string
	EmployeeID *int64
	SavedBy    string
	CreatedAt  time.Time
}

const skuEntryColumns = "id, sku, price::text, photo_path, employee_id, saved_by, created_at"

func scanSKUEntry(row pgx.Row) (SKUEntry, error) {
	var e SKUEntry
	err := row.Scan(&e.ID, &e.SKU, &e.Price, &e.PhotoPath, &e.EmployeeID, &e.SavedBy, &e.CreatedAt)
	return e, err
}

func insertSKUEntry(ctx context.Context, q queryer, e SKUEntry) (SKUEntry, error) {
	return scanSKUEntry(q.QueryRow(ctx,
		"INSERT INTO sku_entries (sku, price, photo_path, employee_id, saved_by, created_at) "+
			"VALUES ($1, $2, $3, $4, $5, $6) RETURNING "+skuEntryColumns,
		e.SKU, e.Price, e.PhotoPath, e.EmployeeID, e.SavedBy, e.CreatedAt))
}

// CreateSKUEntry inserts an entry (ID is ignored); earlier entries of the SKU
// are never touched. With adminID it also audits it, since SavedBy does not
// tell which admin it was.
func (s *Store) CreateSKUEntry(ctx context.Context, adminID *int64, e SKUEntry) (SKUEntry, error) {
	if adminID == nil {
		out, err := insertSKUEntry(ctx, s.db, e)
		if err != nil {
			return SKUEntry{}, mapPgErr(fmt.Errorf("create sku entry: %w", err))
		}
		return out, nil
	}
	var out SKUEntry
	err := s.audited(ctx, adminID, "sku.create", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = insertSKUEntry(ctx, tx, e)
		return target("sku_entry", out.ID), map[string]any{"sku": out.SKU, "price": out.Price}, err
	})
	if err != nil {
		return SKUEntry{}, err
	}
	return out, nil
}

// LatestSKUEntry returns the newest entry of sku, or ErrNotFound.
func (s *Store) LatestSKUEntry(ctx context.Context, sku string) (SKUEntry, error) {
	e, err := scanSKUEntry(s.db.QueryRow(ctx,
		"SELECT "+skuEntryColumns+" FROM sku_entries WHERE sku = $1 ORDER BY created_at DESC, id DESC LIMIT 1", sku))
	return e, notFoundOr(err, "latest sku entry")
}

// CountSKUEntries returns how many entries sku has.
func (s *Store) CountSKUEntries(ctx context.Context, sku string) (int64, error) {
	var n int64
	if err := s.db.QueryRow(ctx, "SELECT count(*) FROM sku_entries WHERE sku = $1", sku).Scan(&n); err != nil {
		return 0, fmt.Errorf("count sku entries: %w", err)
	}
	return n, nil
}

// SKUHistory returns the newest entries of sku first, at most limit of them.
func (s *Store) SKUHistory(ctx context.Context, sku string, limit int) ([]SKUEntry, error) {
	rows, err := s.db.Query(ctx,
		"SELECT "+skuEntryColumns+" FROM sku_entries WHERE sku = $1 ORDER BY created_at DESC, id DESC LIMIT $2", sku, limit)
	if err != nil {
		return nil, fmt.Errorf("sku history: %w", err)
	}
	return collectSKUEntries(rows, "sku history")
}

func collectSKUEntries(rows pgx.Rows, what string) ([]SKUEntry, error) {
	defer rows.Close()
	var out []SKUEntry
	for rows.Next() {
		e, err := scanSKUEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SKUCursor is the position of an entry in the order of LatestSKUEntries.
type SKUCursor struct {
	CreatedAt time.Time
	ID        int64
}

// LatestSKUEntries returns the newest entry of each SKU, the one
// LatestSKUEntry gives, newest first and at most limit of them. With before it
// returns only those after that position, so entries captured between two
// pages neither repeat a SKU nor move the others.
func (s *Store) LatestSKUEntries(ctx context.Context, before *SKUCursor, limit int) ([]SKUEntry, error) {
	// Everything is before infinity: the first page needs no other query.
	at, id := pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true}, int64(0)
	if before != nil {
		at, id = pgtype.Timestamptz{Time: before.CreatedAt, Valid: true}, before.ID
	}
	rows, err := s.db.Query(ctx,
		"SELECT "+skuEntryColumns+" FROM sku_entries e WHERE (e.created_at, e.id) < ($1, $2) "+
			"AND e.id = (SELECT n.id FROM sku_entries n WHERE n.sku = e.sku ORDER BY n.created_at DESC, n.id DESC LIMIT 1) "+
			"ORDER BY e.created_at DESC, e.id DESC LIMIT $3", at, id, limit)
	if err != nil {
		return nil, fmt.Errorf("latest sku entries: %w", err)
	}
	return collectSKUEntries(rows, "latest sku entries")
}

// SKUEntry returns one entry by id, or ErrNotFound.
func (s *Store) SKUEntry(ctx context.Context, id int64) (SKUEntry, error) {
	e, err := scanSKUEntry(s.db.QueryRow(ctx, "SELECT "+skuEntryColumns+" FROM sku_entries WHERE id = $1", id))
	return e, notFoundOr(err, "get sku entry")
}
