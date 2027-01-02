package store

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// SKUProduct is one row of sku_products: the texts of a SKU, shared by all its
// captures. Zone is computed by the database from the SKU.
type SKUProduct struct {
	SKU         string
	Description string
	ComTitle    string
	Zone        string
}

// SKUZoneCount is how many products a zone has.
type SKUZoneCount struct {
	Zone  string
	Total int64
}

// ensureSKUProduct leaves sku with its row. An empty description keeps the one
// it had; the title is never touched.
func ensureSKUProduct(ctx context.Context, tx pgx.Tx, sku, description string) error {
	var err error
	if description == "" {
		_, err = tx.Exec(ctx, "INSERT INTO sku_products (sku) VALUES ($1) ON CONFLICT (sku) DO NOTHING", sku)
	} else {
		_, err = tx.Exec(ctx,
			"INSERT INTO sku_products (sku, description, description_norm) VALUES ($1, $2, $3) "+
				"ON CONFLICT (sku) DO UPDATE SET description = EXCLUDED.description, description_norm = EXCLUDED.description_norm, updated_at = now()",
			sku, description, normalizeSearch(description))
	}
	if err != nil {
		return fmt.Errorf("ensure sku product: %w", err)
	}
	return nil
}

// UpdateSKUTexts replaces both texts of sku, or returns ErrNotFound. With
// adminID it also audits it, as CreateSKUEntry does.
func (s *Store) UpdateSKUTexts(ctx context.Context, adminID *int64, sku, description, comTitle string) (SKUProduct, error) {
	update := func(q queryer) (SKUProduct, error) {
		var p SKUProduct
		err := q.QueryRow(ctx,
			"UPDATE sku_products SET description = $2, com_title = $3, description_norm = $4, com_title_norm = $5, updated_at = now() "+
				"WHERE sku = $1 RETURNING sku, description, com_title, zone",
			sku, description, comTitle, normalizeSearch(description), normalizeSearch(comTitle),
		).Scan(&p.SKU, &p.Description, &p.ComTitle, &p.Zone)
		return p, notFoundOr(err, "update sku texts")
	}
	if adminID == nil {
		return update(s.db)
	}
	var out SKUProduct
	err := s.audited(ctx, adminID, "sku.texts", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = update(tx)
		return "sku_product:" + sku, map[string]any{"description": out.Description, "com_title": out.ComTitle}, err
	})
	return out, err
}

// SKUZones returns the zones that have products: 0 to 9, ropa and udi.
func (s *Store) SKUZones(ctx context.Context) ([]SKUZoneCount, error) {
	rows, err := s.db.Query(ctx, `SELECT zone, count(*) FROM sku_products GROUP BY zone ORDER BY zone COLLATE "C"`)
	if err != nil {
		return nil, fmt.Errorf("sku zones: %w", err)
	}
	defer rows.Close()
	var out []SKUZoneCount
	for rows.Next() {
		var z SKUZoneCount
		if err := rows.Scan(&z.Zone, &z.Total); err != nil {
			return nil, fmt.Errorf("sku zones: %w", err)
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

// searchFold covers the Latin letters schedule.FoldAccents leaves, because
// names of people are stored with its result.
var searchFold = strings.NewReplacer("ã", "a", "å", "a", "õ", "o", "ç", "c", "ý", "y", "ÿ", "y")

// normalizeSearch is how product texts are stored for the search and how the
// searched words are compared: lower case and without accents, whether they
// come in the letter or as a combining mark. Changing it needs the _norm
// columns of sku_products written again.
func normalizeSearch(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, searchFold.Replace(schedule.FoldAccents(s)))
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likePatterns returns a LIKE pattern for each word of text, taken literally.
// It is never nil: as a SQL array, NULL would match nothing.
func likePatterns(text string) []string {
	out := []string{}
	for _, w := range strings.Fields(normalizeSearch(text)) {
		out = append(out, "%"+likeEscaper.Replace(w)+"%")
	}
	return out
}
