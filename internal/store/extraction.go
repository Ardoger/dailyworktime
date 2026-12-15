package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Extraction is what the extract job leaves for the review of one upload:
// the merged rows with their cells and draft, the draft conflicts and the
// warnings of the whole upload. Text fields hold what was read from the
// image, as data.
type Extraction struct {
	Warnings  []string
	Rows      []UploadRow
	Conflicts []UploadConflict
}

// UploadRow is one row of upload_rows with its cells.
type UploadRow struct {
	Index      int
	Kind       string
	RawName    string
	ZoneName   string
	ZoneID     *int64
	EmployeeID *int64
	Proposal   string
	Warnings   []string
	Cells      []UploadCell
}

// UploadCell is one row of upload_cells. MutatorCode maps to mutator_id;
// the draft fields are empty when ParseError is set.
type UploadCell struct {
	Day              int
	RawText          string
	ColorHex         string
	MutatorCode      string
	Confidence       *float64
	CorrectedByAdmin bool
	DraftKind        string
	StatusCode       string
	Entry            *int
	LunchStart       *int
	LunchEnd         *int
	LunchTentative   bool
	Note             string
	ParseError       string
	Warnings         []string
}

// UploadConflict is one row of upload_conflicts.
type UploadConflict struct {
	ZoneName  string
	ZoneID    *int64
	Day       int
	Kind      string
	Employees []string
	Possible  bool
	Detail    string
}

// CompleteExtraction stores ex for the upload id and moves it from
// extracting to review, in one transaction. A retry replaces what an earlier
// attempt stored. ErrNotFound means the upload does not exist or is no longer
// extracting; ErrInvalidRef that a zone, employee or mutator just vanished.
func (s *Store) CompleteExtraction(ctx context.Context, id int64, ex Extraction) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			"UPDATE uploads SET status = $2, error = '', updated_at = now() WHERE id = $1 AND status = $3",
			id, UploadReview, UploadExtracting)
		if err != nil {
			return fmt.Errorf("update upload %d: %w", id, err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return replaceExtraction(ctx, tx, id, ex)
	})
	return mapPgErr(err)
}

// loadExtraction reads the stored warnings, rows, cells and conflicts of an
// upload with q.
func loadExtraction(ctx context.Context, q queryer, id int64) (Extraction, error) {
	var ex Extraction
	if err := q.QueryRow(ctx, "SELECT warnings FROM uploads WHERE id = $1", id).Scan(&ex.Warnings); err != nil {
		return Extraction{}, notFoundOr(err, "read upload warnings")
	}
	var err error
	if ex.Rows, err = loadUploadRows(ctx, q, id); err != nil {
		return Extraction{}, err
	}
	if ex.Conflicts, err = loadUploadConflicts(ctx, q, id); err != nil {
		return Extraction{}, err
	}
	return ex, nil
}

// replaceExtraction stores ex as the whole extraction of the upload inside
// tx, replacing what was there.
func replaceExtraction(ctx context.Context, tx pgx.Tx, id int64, ex Extraction) error {
	{
		if _, err := tx.Exec(ctx, "UPDATE uploads SET warnings = $2 WHERE id = $1", id, nonNil(ex.Warnings)); err != nil {
			return fmt.Errorf("update upload warnings: %w", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM upload_conflicts WHERE upload_id = $1", id); err != nil {
			return fmt.Errorf("clear conflicts: %w", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM upload_rows WHERE upload_id = $1", id); err != nil {
			return fmt.Errorf("clear rows: %w", err)
		}
		mutators, err := mutatorIDs(ctx, tx)
		if err != nil {
			return err
		}

		rows := make([][]any, 0, len(ex.Rows))
		var cells [][]any
		for _, r := range ex.Rows {
			rows = append(rows, []any{id, r.Index, r.Kind, r.RawName, r.ZoneName, r.ZoneID, r.EmployeeID, r.Proposal, nonNil(r.Warnings)})
			for _, c := range r.Cells {
				var mutatorID *int64
				if c.MutatorCode != "" {
					mid, ok := mutators[strings.ToLower(c.MutatorCode)]
					if !ok {
						return fmt.Errorf("row %d day %d: %w", r.Index, c.Day, ErrInvalidRef)
					}
					mutatorID = &mid
				}
				cells = append(cells, []any{
					id, r.Index, c.Day, c.RawText, c.ColorHex, mutatorID, c.Confidence, c.CorrectedByAdmin,
					c.DraftKind, c.StatusCode, c.Entry, c.LunchStart, c.LunchEnd, c.LunchTentative, c.Note, c.ParseError,
					nonNil(c.Warnings),
				})
			}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"upload_rows"},
			[]string{"upload_id", "row_index", "kind", "raw_name", "zone_name", "zone_id", "employee_id", "proposal", "warnings"},
			pgx.CopyFromRows(rows)); err != nil {
			return fmt.Errorf("insert upload rows: %w", err)
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"upload_cells"},
			[]string{"upload_id", "row_index", "day", "raw_text", "color_hex", "mutator_id", "confidence", "corrected_by_admin",
				"draft_kind", "status_code", "entry_min", "lunch_start", "lunch_end", "lunch_tentative", "note", "parse_error", "warnings"},
			pgx.CopyFromRows(cells)); err != nil {
			return fmt.Errorf("insert upload cells: %w", err)
		}

		conflicts := make([][]any, len(ex.Conflicts))
		for i, c := range ex.Conflicts {
			conflicts[i] = []any{id, i, c.ZoneName, c.ZoneID, c.Day, c.Kind, nonNil(c.Employees), c.Possible, c.Detail}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"upload_conflicts"},
			[]string{"upload_id", "position", "zone_name", "zone_id", "day", "kind", "employees", "possible", "detail"},
			pgx.CopyFromRows(conflicts)); err != nil {
			return fmt.Errorf("insert upload conflicts: %w", err)
		}
		return nil
	}
}

func mutatorIDs(ctx context.Context, q queryer) (map[string]int64, error) {
	muts, err := loadMutators(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(muts))
	for _, m := range muts {
		out[strings.ToLower(m.Code)] = m.ID
	}
	return out, nil
}

// nonNil keeps a nil slice from being stored as NULL in a NOT NULL array.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// UploadExtraction returns what CompleteExtraction stored for the upload id,
// in one consistent snapshot. An upload not extracted yet has no rows.
func (s *Store) UploadExtraction(ctx context.Context, id int64) (Extraction, error) {
	var ex Extraction
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		ex, err = loadExtraction(ctx, tx, id)
		return err
	})
	if err != nil {
		return Extraction{}, err
	}
	return ex, nil
}

func loadUploadRows(ctx context.Context, q queryer, id int64) ([]UploadRow, error) {
	rows, err := q.Query(ctx,
		"SELECT row_index, kind, raw_name, zone_name, zone_id, employee_id, proposal, warnings "+
			"FROM upload_rows WHERE upload_id = $1 ORDER BY row_index", id)
	if err != nil {
		return nil, fmt.Errorf("read upload rows: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (UploadRow, error) {
		var r UploadRow
		err := row.Scan(&r.Index, &r.Kind, &r.RawName, &r.ZoneName, &r.ZoneID, &r.EmployeeID, &r.Proposal, &r.Warnings)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("read upload rows: %w", err)
	}

	cells, err := q.Query(ctx,
		"SELECT c.row_index, c.day, c.raw_text, c.color_hex, coalesce(m.code, ''), c.confidence, c.corrected_by_admin, "+
			"c.draft_kind, c.status_code, c.entry_min, c.lunch_start, c.lunch_end, c.lunch_tentative, c.note, c.parse_error, c.warnings "+
			"FROM upload_cells c LEFT JOIN mutators m ON m.id = c.mutator_id "+
			"WHERE c.upload_id = $1 ORDER BY c.row_index, c.day", id)
	if err != nil {
		return nil, fmt.Errorf("read upload cells: %w", err)
	}
	defer cells.Close()
	byIndex := make(map[int]int, len(out))
	for i, r := range out {
		byIndex[r.Index] = i
	}
	for cells.Next() {
		var rowIndex int
		var c UploadCell
		if err := cells.Scan(&rowIndex, &c.Day, &c.RawText, &c.ColorHex, &c.MutatorCode, &c.Confidence, &c.CorrectedByAdmin,
			&c.DraftKind, &c.StatusCode, &c.Entry, &c.LunchStart, &c.LunchEnd, &c.LunchTentative, &c.Note, &c.ParseError,
			&c.Warnings); err != nil {
			return nil, fmt.Errorf("read upload cells: %w", err)
		}
		if i, ok := byIndex[rowIndex]; ok {
			out[i].Cells = append(out[i].Cells, c)
		}
	}
	if err := cells.Err(); err != nil {
		return nil, fmt.Errorf("read upload cells: %w", err)
	}
	return out, nil
}

func loadUploadConflicts(ctx context.Context, q queryer, id int64) ([]UploadConflict, error) {
	rows, err := q.Query(ctx,
		"SELECT zone_name, zone_id, day, kind, employees, possible, detail "+
			"FROM upload_conflicts WHERE upload_id = $1 ORDER BY position", id)
	if err != nil {
		return nil, fmt.Errorf("read upload conflicts: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (UploadConflict, error) {
		var c UploadConflict
		err := row.Scan(&c.ZoneName, &c.ZoneID, &c.Day, &c.Kind, &c.Employees, &c.Possible, &c.Detail)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("read upload conflicts: %w", err)
	}
	return out, nil
}
