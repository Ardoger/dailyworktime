package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Schedule statuses.
const (
	ScheduleDraft     = "draft"
	SchedulePublished = "published"
)

// scheduleLockBase plus the day number of a week serializes the versions of
// that week (pg_advisory_xact_lock), so two publications never take the same
// version number.
const scheduleLockBase int64 = 0x6477_7473_6300_0000

// weekLockKey is the advisory lock of the week starting at the date of t.
func weekLockKey(t time.Time) int64 {
	y, m, d := t.Date()
	return scheduleLockBase + time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()/86400
}

// Schedule is one row of schedules: a version of the schedule of a week.
type Schedule struct {
	ID        int64
	WeekStart time.Time
	UploadID  *int64
	Version   int
	Status    string
	// Rules is the copy of the rules the version was computed with.
	Rules       json.RawMessage
	CreatedAt   time.Time
	CreatedBy   *int64
	PublishedAt *time.Time
	PublishedBy *int64
	// ChangedEmployeeIDs are the employees whose days differ from the
	// previous published version of the week; all of them in the first one.
	ChangedEmployeeIDs []int64
}

// ScheduleDay is one row of schedule_days. Times are minutes since midnight.
type ScheduleDay struct {
	EmployeeID     int64
	ZoneID         int64
	Position       int
	Date           time.Time
	Kind           string
	StatusID       *int64
	StatusCode     string
	Entry          *int
	LunchStart     *int
	LunchEnd       *int
	LunchTentative bool
	MutatorID      *int64
	MutatorCode    string
	Note           string
	RawText        string
}

// ScheduleConflict is one row of conflicts.
type ScheduleConflict struct {
	ZoneID      *int64
	ZoneName    string
	Date        time.Time
	Kind        string
	EmployeeIDs []int64
	Possible    bool
	Detail      string
}

// ScheduleDetail is a version with its days and conflicts.
type ScheduleDetail struct {
	Schedule
	Days      []ScheduleDay
	Conflicts []ScheduleConflict
}

// NewSchedule is a version to save. Publish makes it a published version
// (and its upload published); otherwise it is a draft that leaves the
// published ones alone. JobID, when set, makes saving idempotent.
type NewSchedule struct {
	WeekStart time.Time
	UploadID  *int64
	Publish   bool
	AdminID   *int64
	JobID     *int64
	Rules     json.RawMessage
	Days      []ScheduleDay
	Conflicts []ScheduleConflict
}

// WeekSummary is one week in the list of weeks.
type WeekSummary struct {
	WeekStart        time.Time
	Versions         int
	PublishedVersion *int
	PublishedAt      *time.Time
	// DraftVersion is the newest draft, if any.
	DraftVersion *int
}

const scheduleColumns = "id, week_start, upload_id, version, status, rules_snapshot, created_at, created_by, published_at, published_by, changed_employee_ids"

func scanSchedule(row pgx.Row) (Schedule, error) {
	var s Schedule
	err := row.Scan(&s.ID, &s.WeekStart, &s.UploadID, &s.Version, &s.Status, &s.Rules, &s.CreatedAt, &s.CreatedBy,
		&s.PublishedAt, &s.PublishedBy, &s.ChangedEmployeeIDs)
	if s.ChangedEmployeeIDs == nil {
		s.ChangedEmployeeIDs = []int64{}
	}
	return s, err
}

// SaveSchedule stores a new version of the week in one transaction: the next
// version number, its days and conflicts, and for a published one who changed
// since the previous published version, the upload marked published and the
// audit entry. A job that already saved its version gets that version back.
// ErrNotFound means the upload to publish is gone or not in review or
// published; ErrInvalidRef that an employee, zone or mutator vanished.
func (s *Store) SaveSchedule(ctx context.Context, in NewSchedule) (Schedule, error) {
	var out Schedule
	week := in.WeekStart.Format(time.DateOnly)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", weekLockKey(in.WeekStart)); err != nil {
			return fmt.Errorf("lock week: %w", err)
		}
		if in.JobID != nil {
			prev, err := scanSchedule(tx.QueryRow(ctx, "SELECT "+scheduleColumns+" FROM schedules WHERE job_id = $1", *in.JobID))
			switch {
			case err == nil:
				out = prev
				return nil
			case !errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("read job schedule: %w", err)
			}
		}

		var version int
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) + 1 FROM schedules WHERE week_start = $1", week).Scan(&version); err != nil {
			return fmt.Errorf("next version: %w", err)
		}
		status, changed := ScheduleDraft, []int64{}
		if in.Publish {
			status = SchedulePublished
			prev, err := publishedDays(ctx, tx, week)
			if err != nil {
				return err
			}
			changed = changedEmployees(prev, in.Days)
		}

		var err error
		out, err = scanSchedule(tx.QueryRow(ctx,
			"INSERT INTO schedules (week_start, upload_id, version, status, rules_snapshot, created_by, published_at, published_by, changed_employee_ids, job_id) "+
				"VALUES ($1, $2, $3, $4, $5, $6::bigint, CASE WHEN $4::text = 'published' THEN now() END, CASE WHEN $4::text = 'published' THEN $6::bigint END, $7, $8) "+
				"RETURNING "+scheduleColumns,
			week, in.UploadID, version, status, in.Rules, in.AdminID, changed, in.JobID))
		if err != nil {
			return fmt.Errorf("insert schedule: %w", err)
		}

		days := make([][]any, len(in.Days))
		for i, d := range in.Days {
			days[i] = []any{out.ID, d.EmployeeID, d.ZoneID, d.Position, d.Date, d.Kind, d.StatusID, d.StatusCode, d.Entry,
				d.LunchStart, d.LunchEnd, d.LunchTentative, d.MutatorID, d.MutatorCode, d.Note, d.RawText}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"schedule_days"},
			[]string{"schedule_id", "employee_id", "zone_id", "position", "date", "kind", "status_id", "status_code", "entry_min",
				"lunch_start", "lunch_end", "lunch_tentative", "mutator_id", "mutator_code", "note", "raw_text"},
			pgx.CopyFromRows(days)); err != nil {
			return fmt.Errorf("insert schedule days: %w", err)
		}
		conflicts := make([][]any, len(in.Conflicts))
		for i, c := range in.Conflicts {
			conflicts[i] = []any{out.ID, i, c.ZoneID, c.ZoneName, c.Date, c.Kind, nonNilIDs(c.EmployeeIDs), c.Possible, c.Detail}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"conflicts"},
			[]string{"schedule_id", "position", "zone_id", "zone_name", "date", "kind", "employee_ids", "possible", "detail"},
			pgx.CopyFromRows(conflicts)); err != nil {
			return fmt.Errorf("insert conflicts: %w", err)
		}

		action := "schedule.recalculate"
		if in.Publish {
			action = "schedule.publish"
			if in.UploadID != nil {
				tag, err := tx.Exec(ctx,
					"UPDATE uploads SET status = $2, error = '', updated_at = now() WHERE id = $1 AND status = ANY($3)",
					*in.UploadID, UploadPublished, []string{UploadReview, UploadPublished})
				if err != nil {
					return fmt.Errorf("mark upload published: %w", err)
				}
				if tag.RowsAffected() == 0 {
					return ErrNotFound
				}
			}
		}
		return insertAudit(ctx, tx, AuditEntry{
			AdminID: in.AdminID, Action: action, Target: target("schedule", out.ID),
			Detail: map[string]any{
				"week_start": week, "version": version, "upload_id": in.UploadID,
				"employees": employeeCount(in.Days), "conflicts": len(in.Conflicts), "changed_employees": len(changed),
			},
		})
	})
	if err != nil {
		return Schedule{}, mapPgErr(err)
	}
	return out, nil
}

func nonNilIDs(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

func employeeCount(days []ScheduleDay) int {
	seen := map[int64]bool{}
	for _, d := range days {
		seen[d.EmployeeID] = true
	}
	return len(seen)
}

// publishedDays returns the days of the newest published version of the week,
// by employee; nil when the week has none.
func publishedDays(ctx context.Context, q queryer, week string) (map[int64][]ScheduleDay, error) {
	rows, err := q.Query(ctx, "SELECT "+dayColumns+" FROM schedule_days WHERE schedule_id = ("+
		"SELECT id FROM schedules WHERE week_start = $1 AND status = $2 ORDER BY version DESC LIMIT 1) ORDER BY employee_id, date", week, SchedulePublished)
	if err != nil {
		return nil, fmt.Errorf("read previous days: %w", err)
	}
	days, err := collectDays(rows)
	if err != nil {
		return nil, err
	}
	var out map[int64][]ScheduleDay
	for _, d := range days {
		if out == nil {
			out = map[int64][]ScheduleDay{}
		}
		out[d.EmployeeID] = append(out[d.EmployeeID], d)
	}
	return out, nil
}

// changedEmployees lists the employees of next whose days differ from prev:
// every employee when there is no previous version. Employees that left the
// schedule are not listed: there is nothing new to send them.
func changedEmployees(prev map[int64][]ScheduleDay, next []ScheduleDay) []int64 {
	byEmployee := map[int64][]ScheduleDay{}
	var order []int64
	for _, d := range next {
		if _, ok := byEmployee[d.EmployeeID]; !ok {
			order = append(order, d.EmployeeID)
		}
		byEmployee[d.EmployeeID] = append(byEmployee[d.EmployeeID], d)
	}
	out := []int64{}
	for _, id := range order {
		if old, ok := prev[id]; !ok || !sameDays(old, byEmployee[id]) {
			out = append(out, id)
		}
	}
	return out
}

// sameDays compares what a person sees of their week, not how it was typed.
func sameDays(a, b []ScheduleDay) bool {
	if len(a) != len(b) {
		return false
	}
	sorted := func(x []ScheduleDay) []ScheduleDay {
		x = slices.Clone(x)
		slices.SortFunc(x, func(p, q ScheduleDay) int { return p.Date.Compare(q.Date) })
		return x
	}
	a, b = sorted(a), sorted(b)
	for i := range a {
		x, y := a[i], b[i]
		if !x.Date.Equal(y.Date) || x.Kind != y.Kind || x.StatusCode != y.StatusCode || x.MutatorCode != y.MutatorCode ||
			x.Note != y.Note || x.LunchTentative != y.LunchTentative || !equalInt(x.Entry, y.Entry) ||
			!equalInt(x.LunchStart, y.LunchStart) || !equalInt(x.LunchEnd, y.LunchEnd) {
			return false
		}
	}
	return true
}

func equalInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

const dayColumns = "employee_id, zone_id, position, date, kind, status_id, status_code, entry_min, lunch_start, lunch_end, " +
	"lunch_tentative, mutator_id, mutator_code, note, raw_text"

func collectDays(rows pgx.Rows) ([]ScheduleDay, error) {
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ScheduleDay, error) {
		var d ScheduleDay
		err := row.Scan(&d.EmployeeID, &d.ZoneID, &d.Position, &d.Date, &d.Kind, &d.StatusID, &d.StatusCode, &d.Entry,
			&d.LunchStart, &d.LunchEnd, &d.LunchTentative, &d.MutatorID, &d.MutatorCode, &d.Note, &d.RawText)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("read schedule days: %w", err)
	}
	return out, nil
}

// Weeks lists the weeks that have a schedule, newest first, at most limit.
func (s *Store) Weeks(ctx context.Context, limit int) ([]WeekSummary, error) {
	rows, err := s.db.Query(ctx,
		"SELECT week_start, count(*), max(version) FILTER (WHERE status = 'published'), max(published_at), "+
			"max(version) FILTER (WHERE status = 'draft') "+
			"FROM schedules GROUP BY week_start ORDER BY week_start DESC LIMIT $1", limit)
	if err != nil {
		return nil, fmt.Errorf("list weeks: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (WeekSummary, error) {
		var w WeekSummary
		err := row.Scan(&w.WeekStart, &w.Versions, &w.PublishedVersion, &w.PublishedAt, &w.DraftVersion)
		return w, err
	})
	if err != nil {
		return nil, fmt.Errorf("list weeks: %w", err)
	}
	return out, nil
}

// WeekVersions lists the versions of a week, newest first, without their
// days.
func (s *Store) WeekVersions(ctx context.Context, week time.Time) ([]Schedule, error) {
	rows, err := s.db.Query(ctx,
		"SELECT "+scheduleColumns+" FROM schedules WHERE week_start = $1 ORDER BY version DESC", week.Format(time.DateOnly))
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Schedule, error) { return scanSchedule(row) })
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return out, nil
}

// ScheduleDetail returns a version of the week with its days and conflicts.
// version 0 asks for the newest published one, or the newest draft if the
// week has none. ErrNotFound means there is no such version.
func (s *Store) ScheduleDetail(ctx context.Context, week time.Time, version int) (ScheduleDetail, error) {
	return s.scheduleDetail(ctx, week, version, false)
}

// PublishedDetail returns the newest published version of the week with its
// days and conflicts. ErrNotFound means the week has no published version.
func (s *Store) PublishedDetail(ctx context.Context, week time.Time) (ScheduleDetail, error) {
	return s.scheduleDetail(ctx, week, 0, true)
}

func (s *Store) scheduleDetail(ctx context.Context, week time.Time, version int, publishedOnly bool) (ScheduleDetail, error) {
	var d ScheduleDetail
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		d.Schedule, err = scanSchedule(tx.QueryRow(ctx,
			"SELECT "+scheduleColumns+" FROM schedules WHERE week_start = $1 AND ($2 = 0 OR version = $2) "+
				"AND (NOT $3 OR status = 'published') "+
				"ORDER BY (status = 'published') DESC, version DESC LIMIT 1", week.Format(time.DateOnly), version, publishedOnly))
		if err != nil {
			return notFoundOr(err, "read schedule")
		}
		rows, err := tx.Query(ctx, "SELECT "+dayColumns+" FROM schedule_days WHERE schedule_id = $1 ORDER BY position, employee_id, date", d.ID)
		if err != nil {
			return fmt.Errorf("read schedule days: %w", err)
		}
		if d.Days, err = collectDays(rows); err != nil {
			return err
		}
		crows, err := tx.Query(ctx,
			"SELECT zone_id, zone_name, date, kind, employee_ids, possible, detail FROM conflicts WHERE schedule_id = $1 ORDER BY position", d.ID)
		if err != nil {
			return fmt.Errorf("read conflicts: %w", err)
		}
		d.Conflicts, err = pgx.CollectRows(crows, func(row pgx.CollectableRow) (ScheduleConflict, error) {
			var c ScheduleConflict
			err := row.Scan(&c.ZoneID, &c.ZoneName, &c.Date, &c.Kind, &c.EmployeeIDs, &c.Possible, &c.Detail)
			return c, err
		})
		if err != nil {
			return fmt.Errorf("read conflicts: %w", err)
		}
		return nil
	})
	if err != nil {
		return ScheduleDetail{}, err
	}
	return d, nil
}

// WeekSource returns the version recalculation starts from: the newest
// published version of the week, or the newest draft if none is published.
func (s *Store) WeekSource(ctx context.Context, week time.Time) (Schedule, error) {
	sc, err := scanSchedule(s.db.QueryRow(ctx,
		"SELECT "+scheduleColumns+" FROM schedules WHERE week_start = $1 ORDER BY (status = 'published') DESC, version DESC LIMIT 1",
		week.Format(time.DateOnly)))
	return sc, notFoundOr(err, "read schedule")
}
