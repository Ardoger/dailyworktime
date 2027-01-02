package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

var (
	// ErrInvalidRef is returned when a row points to one that does not exist.
	ErrInvalidRef = errors.New("referenced row does not exist")
	// ErrProtected is returned when a built-in row (status D or V) may not be removed or recoded.
	ErrProtected = errors.New("protected row")
	// ErrReferenced is returned when a zone or employee still has employees or published schedules.
	ErrReferenced = errors.New("row has published history")
)

// Setting keys of the settings table.
const (
	keyTimezone              = "timezone"
	keyWeekCutoff            = "week_cutoff"
	keyShortLunchMinutes     = "short_lunch_minutes"
	keyTentativeLunchMinutes = "tentative_lunch_minutes"
	keyRestLimit             = "rest_limit"
	keyAMFrom                = "am_from"
	keyAMTo                  = "am_to"
	keyMaxExtractions        = "max_extractions_per_day"
	keyIncludeInactiveZones  = "include_inactive_zones"
	keyAutoPublish           = "auto_publish"
	// keyDefaultsSeeded marks that SeedDefaults already ran, so rows an
	// admin deletes later are not brought back.
	keyDefaultsSeeded = "defaults_seeded"
)

// Settings are the global values of the settings table.
type Settings struct {
	Timezone              string
	WeekCutoff            schedule.Clock
	ShortLunchMinutes     int
	TentativeLunchMinutes int
	RestLimit             int
	AMFrom                int
	AMTo                  int
	// MaxExtractionsPerDay caps the uploads sent to extraction per local
	// day (the cost of the vision calls); 0 stops them.
	MaxExtractionsPerDay int
	// IncludeInactiveZones publishes the rows of inactive zones too, which
	// then have to be assigned; false (the default) ignores them.
	IncludeInactiveZones bool
	// AutoPublish publishes an upload right after its extraction when nothing
	// is pending; a missing key means true.
	AutoPublish bool
}

// DayRule holds the entry times of one day of the week (1 = Monday).
type DayRule struct {
	Day             int
	EntryNormal     schedule.Clock
	EntryShortLunch schedule.Clock
}

// queryer is what the read helpers need; a pool and a transaction both satisfy it.
type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// mapPgErr turns the constraint violations callers care about into sentinels.
func mapPgErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return ErrDuplicate
		case "23503":
			return ErrInvalidRef
		}
	}
	return err
}

// audited runs fn and records its audit entry in one transaction, so a
// change is never stored without its trace. fn returns the audit target and
// detail.
func (s *Store) audited(ctx context.Context, adminID *int64, action string,
	fn func(tx pgx.Tx) (target string, detail any, err error)) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		target, detail, err := fn(tx)
		if err != nil {
			return err
		}
		return insertAudit(ctx, tx, AuditEntry{AdminID: adminID, Action: action, Target: target, Detail: detail})
	})
	return mapPgErr(err)
}

func settingValues(st Settings) map[string]any {
	return map[string]any{
		keyTimezone:              st.Timezone,
		keyWeekCutoff:            st.WeekCutoff.HHMM(),
		keyShortLunchMinutes:     st.ShortLunchMinutes,
		keyTentativeLunchMinutes: st.TentativeLunchMinutes,
		keyRestLimit:             st.RestLimit,
		keyAMFrom:                st.AMFrom,
		keyAMTo:                  st.AMTo,
		keyMaxExtractions:        st.MaxExtractionsPerDay,
		keyIncludeInactiveZones:  st.IncludeInactiveZones,
		keyAutoPublish:           st.AutoPublish,
	}
}

func writeSettings(ctx context.Context, tx pgx.Tx, st Settings) error {
	for key, v := range settingValues(st) {
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("encode setting %s: %w", key, err)
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()",
			key, raw); err != nil {
			return fmt.Errorf("write setting %s: %w", key, err)
		}
	}
	return nil
}

func loadSettings(ctx context.Context, q queryer) (Settings, error) {
	rows, err := q.Query(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return Settings{}, fmt.Errorf("read settings: %w", err)
	}
	defer rows.Close()
	raw := map[string]json.RawMessage{}
	for rows.Next() {
		var k string
		var v json.RawMessage
		if err := rows.Scan(&k, &v); err != nil {
			return Settings{}, fmt.Errorf("read settings: %w", err)
		}
		raw[k] = v
	}
	if err := rows.Err(); err != nil {
		return Settings{}, fmt.Errorf("read settings: %w", err)
	}

	var st Settings
	var cutoff string
	targets := map[string]any{
		keyTimezone:              &st.Timezone,
		keyWeekCutoff:            &cutoff,
		keyShortLunchMinutes:     &st.ShortLunchMinutes,
		keyTentativeLunchMinutes: &st.TentativeLunchMinutes,
		keyRestLimit:             &st.RestLimit,
		keyAMFrom:                &st.AMFrom,
		keyAMTo:                  &st.AMTo,
	}
	for key, dst := range targets {
		v, ok := raw[key]
		if !ok {
			return Settings{}, fmt.Errorf("setting %s is missing", key)
		}
		if err := json.Unmarshal(v, dst); err != nil {
			return Settings{}, fmt.Errorf("setting %s: %w", key, err)
		}
	}
	if st.WeekCutoff, err = schedule.ParseClock(cutoff); err != nil {
		return Settings{}, fmt.Errorf("setting %s: %w", keyWeekCutoff, err)
	}
	// Added after the first seed: databases seeded before it use the default.
	st.MaxExtractionsPerDay = DefaultMaxExtractionsPerDay
	if v, ok := raw[keyMaxExtractions]; ok {
		if err := json.Unmarshal(v, &st.MaxExtractionsPerDay); err != nil {
			return Settings{}, fmt.Errorf("setting %s: %w", keyMaxExtractions, err)
		}
	}
	// Optional too: a missing key means false.
	if v, ok := raw[keyIncludeInactiveZones]; ok {
		if err := json.Unmarshal(v, &st.IncludeInactiveZones); err != nil {
			return Settings{}, fmt.Errorf("setting %s: %w", keyIncludeInactiveZones, err)
		}
	}
	// Optional too: a missing key means true.
	st.AutoPublish = true
	if v, ok := raw[keyAutoPublish]; ok {
		if err := json.Unmarshal(v, &st.AutoPublish); err != nil {
			return Settings{}, fmt.Errorf("setting %s: %w", keyAutoPublish, err)
		}
	}
	return st, nil
}

// Settings returns the global settings.
func (s *Store) Settings(ctx context.Context) (Settings, error) { return loadSettings(ctx, s.db) }

// SetSettings replaces the global settings and audits the change.
func (s *Store) SetSettings(ctx context.Context, adminID *int64, st Settings) error {
	return s.audited(ctx, adminID, "config.settings.update", func(tx pgx.Tx) (string, any, error) {
		return "settings", settingValues(st), writeSettings(ctx, tx, st)
	})
}

func loadDayRules(ctx context.Context, q queryer) ([]DayRule, error) {
	rows, err := q.Query(ctx, "SELECT day_of_week, entry_normal, entry_short_lunch FROM day_rules ORDER BY day_of_week")
	if err != nil {
		return nil, fmt.Errorf("read day rules: %w", err)
	}
	defer rows.Close()
	var out []DayRule
	for rows.Next() {
		var d DayRule
		var normal, short int16
		if err := rows.Scan(&d.Day, &normal, &short); err != nil {
			return nil, fmt.Errorf("read day rules: %w", err)
		}
		d.EntryNormal, d.EntryShortLunch = schedule.Clock(normal), schedule.Clock(short)
		out = append(out, d)
	}
	return out, rows.Err()
}

// DayRules returns the entry times of the seven days, Monday first.
func (s *Store) DayRules(ctx context.Context) ([]DayRule, error) { return loadDayRules(ctx, s.db) }

func writeDayRules(ctx context.Context, tx pgx.Tx, days []DayRule) error {
	for _, d := range days {
		if _, err := tx.Exec(ctx,
			"INSERT INTO day_rules (day_of_week, entry_normal, entry_short_lunch) VALUES ($1, $2, $3) "+
				"ON CONFLICT (day_of_week) DO UPDATE SET entry_normal = EXCLUDED.entry_normal, entry_short_lunch = EXCLUDED.entry_short_lunch",
			d.Day, int(d.EntryNormal), int(d.EntryShortLunch)); err != nil {
			return fmt.Errorf("write day rule %d: %w", d.Day, err)
		}
	}
	return nil
}

// SetDayRules replaces the entry times of the given days and audits the change.
func (s *Store) SetDayRules(ctx context.Context, adminID *int64, days []DayRule) error {
	return s.audited(ctx, adminID, "config.day_rules.update", func(tx pgx.Tx) (string, any, error) {
		detail := make([]map[string]any, len(days))
		for i, d := range days {
			detail[i] = map[string]any{"day": d.Day, "entry_normal": d.EntryNormal.HHMM(), "entry_short_lunch": d.EntryShortLunch.HHMM()}
		}
		return "day_rules", detail, writeDayRules(ctx, tx, days)
	})
}

// SeedDefaults fills the configuration tables from schedule.DefaultRules the
// first time it runs. Later runs do nothing, so rows an admin changed or
// deleted are left alone.
func (s *Store) SeedDefaults(ctx context.Context) error {
	r := schedule.DefaultRules()
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "INSERT INTO settings (key, value) VALUES ($1, 'true') ON CONFLICT (key) DO NOTHING", keyDefaultsSeeded)
		if err != nil {
			return fmt.Errorf("seed marker: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		if err := writeSettings(ctx, tx, Settings{
			Timezone:              r.Timezone,
			WeekCutoff:            r.WeekCutoff,
			ShortLunchMinutes:     r.ShortLunchMinutes,
			TentativeLunchMinutes: r.TentativeLunchMinutes,
			RestLimit:             r.RestLimit,
			AMFrom:                r.AMFrom,
			AMTo:                  r.AMTo,
			MaxExtractionsPerDay:  DefaultMaxExtractionsPerDay,
			AutoPublish:           true,
		}); err != nil {
			return err
		}
		days := make([]DayRule, len(r.Entries))
		for i, e := range r.Entries {
			days[i] = DayRule{Day: i + 1, EntryNormal: e.Normal, EntryShortLunch: e.ShortLunch}
		}
		if err := writeDayRules(ctx, tx, days); err != nil {
			return err
		}
		for i, m := range r.Mutators {
			if _, err := tx.Exec(ctx,
				"INSERT INTO mutators (code, name, color_hex, entry_offset_min, active, sort_order) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING",
				m.Code, m.Name, m.ColorHex, m.EntryOffsetMin, m.Active, i+1); err != nil {
				return fmt.Errorf("seed mutator %s: %w", m.Code, err)
			}
		}
		for _, st := range r.Statuses {
			if _, err := tx.Exec(ctx,
				"INSERT INTO statuses (code, name, counts_as_rest, has_lunch, active) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING",
				st.Code, st.Name, st.CountsAsRest, st.HasLunch, st.Active); err != nil {
				return fmt.Errorf("seed status %s: %w", st.Code, err)
			}
		}
		for i, name := range schedule.DefaultZoneNames() {
			if _, err := tx.Exec(ctx,
				"INSERT INTO zones (name, sort_order) VALUES ($1, $2) ON CONFLICT DO NOTHING", name, i+1); err != nil {
				return fmt.Errorf("seed zone %s: %w", name, err)
			}
		}
		return nil
	})
}

// LoadRules builds schedule.Rules from the database, in one consistent
// snapshot, and checks them with Rules.Validate.
func (s *Store) LoadRules(ctx context.Context) (schedule.Rules, error) {
	var r schedule.Rules
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		st, err := loadSettings(ctx, tx)
		if err != nil {
			return err
		}
		days, err := loadDayRules(ctx, tx)
		if err != nil {
			return err
		}
		if len(days) != len(r.Entries) {
			return fmt.Errorf("day_rules has %d rows, want %d", len(days), len(r.Entries))
		}
		for i, d := range days {
			r.Entries[i] = schedule.DayEntry{Normal: d.EntryNormal, ShortLunch: d.EntryShortLunch}
		}
		r.Timezone, r.WeekCutoff = st.Timezone, st.WeekCutoff
		r.ShortLunchMinutes, r.TentativeLunchMinutes, r.RestLimit = st.ShortLunchMinutes, st.TentativeLunchMinutes, st.RestLimit
		r.AMFrom, r.AMTo = st.AMFrom, st.AMTo

		muts, err := loadMutators(ctx, tx)
		if err != nil {
			return err
		}
		for _, m := range muts {
			r.Mutators = append(r.Mutators, schedule.Mutator{Code: m.Code, Name: m.Name, ColorHex: m.ColorHex, EntryOffsetMin: m.EntryOffsetMin, Active: m.Active})
		}
		sts, err := loadStatuses(ctx, tx)
		if err != nil {
			return err
		}
		for _, x := range sts {
			r.Statuses = append(r.Statuses, schedule.Status{Code: x.Code, Name: x.Name, CountsAsRest: x.CountsAsRest, HasLunch: x.HasLunch, Active: x.Active})
		}
		zones, err := loadZones(ctx, tx)
		if err != nil {
			return err
		}
		r.ZoneRestLimits = map[string]int{}
		for _, z := range zones {
			if z.Active && z.RestLimit != nil {
				r.ZoneRestLimits[z.Name] = *z.RestLimit
			}
		}
		return nil
	})
	if err != nil {
		return schedule.Rules{}, fmt.Errorf("load rules: %w", err)
	}
	if err := r.Validate(); err != nil {
		return schedule.Rules{}, fmt.Errorf("stored rules are invalid: %w", err)
	}
	return r, nil
}
