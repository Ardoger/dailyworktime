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
// saved it or the employee was deleted; SavedBy stays. Description, ComTitle
// and Zone are those of its product (sku_products), not of the capture.
type SKUEntry struct {
	ID          int64
	SKU         string
	Price       string
	PhotoPath   string
	EmployeeID  *int64
	SavedBy     string
	CreatedAt   time.Time
	Description string
	ComTitle    string
	Zone        string
}

// The queries of entries call e the entry and p its product.
const (
	skuEntryColumns = "e.id, e.sku, e.price::text, e.photo_path, e.employee_id, e.saved_by, e.created_at, " +
		"COALESCE(p.description, ''), COALESCE(p.com_title, ''), COALESCE(p.zone, '')"
	skuProductJoin   = " LEFT JOIN sku_products p ON p.sku = e.sku"
	selectSKUEntries = "SELECT " + skuEntryColumns + " FROM sku_entries e" + skuProductJoin
)

func scanSKUEntry(row pgx.Row) (SKUEntry, error) {
	var e SKUEntry
	err := row.Scan(&e.ID, &e.SKU, &e.Price, &e.PhotoPath, &e.EmployeeID, &e.SavedBy, &e.CreatedAt,
		&e.Description, &e.ComTitle, &e.Zone)
	return e, err
}

// insertSKUEntry inserts e after making sure its product has a row.
func insertSKUEntry(ctx context.Context, tx pgx.Tx, e SKUEntry) (SKUEntry, error) {
	if err := ensureSKUProduct(ctx, tx, e.SKU, e.Description); err != nil {
		return SKUEntry{}, err
	}
	return scanSKUEntry(tx.QueryRow(ctx,
		"WITH e AS (INSERT INTO sku_entries (sku, price, photo_path, employee_id, saved_by, created_at) "+
			"VALUES ($1, $2, $3, $4, $5, $6) RETURNING *) SELECT "+skuEntryColumns+" FROM e"+skuProductJoin,
		e.SKU, e.Price, e.PhotoPath, e.EmployeeID, e.SavedBy, e.CreatedAt))
}

// CreateSKUEntry inserts an entry (ID is ignored); earlier entries of the SKU
// are never touched. The SKU gets its row in sku_products in the same
// transaction: e.Description replaces the product's unless it is empty, and
// ComTitle and Zone are ignored. With adminID it also audits it, since SavedBy
// does not tell which admin it was.
func (s *Store) CreateSKUEntry(ctx context.Context, adminID *int64, e SKUEntry) (SKUEntry, error) {
	var out SKUEntry
	if adminID == nil {
		err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			var err error
			out, err = insertSKUEntry(ctx, tx, e)
			return err
		})
		if err != nil {
			return SKUEntry{}, mapPgErr(fmt.Errorf("create sku entry: %w", err))
		}
		return out, nil
	}
	err := s.audited(ctx, adminID, "sku.create", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = insertSKUEntry(ctx, tx, e)
		detail := map[string]any{"sku": out.SKU, "price": out.Price}
		if e.Description != "" {
			detail["description"] = out.Description
		}
		return target("sku_entry", out.ID), detail, err
	})
	if err != nil {
		return SKUEntry{}, err
	}
	return out, nil
}

// LatestSKUEntry returns the newest entry of sku, or ErrNotFound.
func (s *Store) LatestSKUEntry(ctx context.Context, sku string) (SKUEntry, error) {
	e, err := scanSKUEntry(s.db.QueryRow(ctx,
		selectSKUEntries+" WHERE e.sku = $1 ORDER BY e.created_at DESC, e.id DESC LIMIT 1", sku))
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
		selectSKUEntries+" WHERE e.sku = $1 ORDER BY e.created_at DESC, e.id DESC LIMIT $2", sku, limit)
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

// SKUFilter narrows LatestSKUEntries; its empty fields do not filter.
type SKUFilter struct {
	// Text is words that must all appear, in any order, in the description or
	// the title: whole or part of a word, without regard to case or accents.
	Text string
	Zone string
}

// The line break keeps a word from matching across the two texts. The zone
// has its own query so that the planner can always use its index.
const (
	latestSKUEntries = selectSKUEntries + " WHERE (e.created_at, e.id) < ($1, $2) " +
		"AND e.id = (SELECT n.id FROM sku_entries n WHERE n.sku = e.sku ORDER BY n.created_at DESC, n.id DESC LIMIT 1) " +
		"AND (p.description_norm || E'\\n' || p.com_title_norm) LIKE ALL ($4::text[])"
	latestSKUEntriesPage   = " ORDER BY e.created_at DESC, e.id DESC LIMIT $3"
	latestSKUEntriesAll    = latestSKUEntries + latestSKUEntriesPage
	latestSKUEntriesInZone = latestSKUEntries + " AND p.zone = $5" + latestSKUEntriesPage
)

// LatestSKUEntries returns the newest entry of each SKU that matches f, the
// one LatestSKUEntry gives, newest first and at most limit of them. With
// before it returns only those after that position, so entries captured
// between two pages neither repeat a SKU nor move the others.
func (s *Store) LatestSKUEntries(ctx context.Context, f SKUFilter, before *SKUCursor, limit int) ([]SKUEntry, error) {
	// Everything is before infinity: the first page needs no other query.
	at, id := pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true}, int64(0)
	if before != nil {
		at, id = pgtype.Timestamptz{Time: before.CreatedAt, Valid: true}, before.ID
	}
	query, args := latestSKUEntriesAll, []any{at, id, limit, likePatterns(f.Text)}
	if f.Zone != "" {
		query, args = latestSKUEntriesInZone, append(args, f.Zone)
	}
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("latest sku entries: %w", err)
	}
	return collectSKUEntries(rows, "latest sku entries")
}

// SKUEntry returns one entry by id, or ErrNotFound.
func (s *Store) SKUEntry(ctx context.Context, id int64) (SKUEntry, error) {
	e, err := scanSKUEntry(s.db.QueryRow(ctx, selectSKUEntries+" WHERE e.id = $1", id))
	return e, notFoundOr(err, "get sku entry")
}
