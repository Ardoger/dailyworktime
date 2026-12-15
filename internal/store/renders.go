package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Render is one row of renders: the PNG of a person's week.
type Render struct {
	WeekStart  time.Time
	EmployeeID int64
	ScheduleID int64
	// ContentHash is the hex SHA-256 of what the file was rendered from.
	ContentHash string
	// FileName is the file under STORAGE_DIR/renders.
	FileName   string
	RenderedAt time.Time
}

// Render returns the PNG saved for the employee's week; ErrNotFound if none.
func (s *Store) Render(ctx context.Context, week time.Time, employeeID int64) (Render, error) {
	var r Render
	var scheduleID *int64
	err := s.db.QueryRow(ctx,
		"SELECT week_start, employee_id, schedule_id, content_hash, file_name, rendered_at FROM renders "+
			"WHERE week_start = $1 AND employee_id = $2", week.Format(time.DateOnly), employeeID).
		Scan(&r.WeekStart, &r.EmployeeID, &scheduleID, &r.ContentHash, &r.FileName, &r.RenderedAt)
	if err != nil {
		return Render{}, notFoundOr(err, "read render")
	}
	if scheduleID != nil {
		r.ScheduleID = *scheduleID
	}
	return r, nil
}

// SaveRender records the PNG of the employee's week and returns the file it
// replaces ("" if none), which the caller deletes. ErrInvalidRef means the
// employee is gone.
func (s *Store) SaveRender(ctx context.Context, r Render) (string, error) {
	var previous string
	week := r.WeekStart.Format(time.DateOnly)
	var scheduleID *int64
	if r.ScheduleID > 0 {
		scheduleID = &r.ScheduleID
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT file_name FROM renders WHERE week_start = $1 AND employee_id = $2 FOR UPDATE",
			week, r.EmployeeID).Scan(&previous)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read render: %w", err)
		}
		_, err = tx.Exec(ctx,
			"INSERT INTO renders (week_start, employee_id, schedule_id, content_hash, file_name, rendered_at) "+
				"VALUES ($1, $2, $3, $4, $5, now()) ON CONFLICT (week_start, employee_id) DO UPDATE SET "+
				"schedule_id = EXCLUDED.schedule_id, content_hash = EXCLUDED.content_hash, "+
				"file_name = EXCLUDED.file_name, rendered_at = EXCLUDED.rendered_at",
			week, r.EmployeeID, scheduleID, r.ContentHash, r.FileName)
		if err != nil {
			return fmt.Errorf("save render: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", mapPgErr(err)
	}
	if previous == r.FileName {
		previous = ""
	}
	return previous, nil
}
