package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// Mutator is one row of mutators.
type Mutator struct {
	ID             int64  `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	ColorHex       string `json:"color_hex"`
	EntryOffsetMin int    `json:"entry_offset_min"`
	Active         bool   `json:"active"`
	SortOrder      int    `json:"sort_order"`
}

// CellStatus is one row of statuses (named so it does not clash with the
// migration Status).
type CellStatus struct {
	ID           int64  `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	CountsAsRest bool   `json:"counts_as_rest"`
	HasLunch     bool   `json:"has_lunch"`
	Active       bool   `json:"active"`
}

// Zone is one row of zones. RestLimit nil means the global limit.
type Zone struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
	RestLimit *int   `json:"rest_limit"`
	Active    bool   `json:"active"`
}

// Employee is one row of employees. NormalizedName is derived from
// DisplayName by the store.
type Employee struct {
	ID             int64    `json:"id"`
	ZoneID         int64    `json:"zone_id"`
	DisplayName    string   `json:"display_name"`
	NormalizedName string   `json:"normalized_name"`
	Aliases        []string `json:"aliases"`
	Email          string   `json:"email"`
	EmailOptIn     bool     `json:"email_opt_in"`
	Active         bool     `json:"active"`
}

// EmployeeFilter narrows ListEmployees; nil fields do not filter.
type EmployeeFilter struct {
	ZoneID *int64
	Active *bool
}

func notFoundOr(err error, what string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func target(kind string, id int64) string { return kind + ":" + strconv.FormatInt(id, 10) }

// ---- mutators ----

const mutatorColumns = "id, code, name, color_hex, entry_offset_min, active, sort_order"

func scanMutator(row pgx.Row) (Mutator, error) {
	var m Mutator
	err := row.Scan(&m.ID, &m.Code, &m.Name, &m.ColorHex, &m.EntryOffsetMin, &m.Active, &m.SortOrder)
	return m, err
}

func loadMutators(ctx context.Context, q queryer) ([]Mutator, error) {
	rows, err := q.Query(ctx, "SELECT "+mutatorColumns+" FROM mutators ORDER BY sort_order, id")
	if err != nil {
		return nil, fmt.Errorf("list mutators: %w", err)
	}
	defer rows.Close()
	out := []Mutator{}
	for rows.Next() {
		m, err := scanMutator(rows)
		if err != nil {
			return nil, fmt.Errorf("list mutators: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Mutators lists every mutator.
func (s *Store) Mutators(ctx context.Context) ([]Mutator, error) { return loadMutators(ctx, s.db) }

// Mutator returns one mutator.
func (s *Store) Mutator(ctx context.Context, id int64) (Mutator, error) {
	m, err := scanMutator(s.db.QueryRow(ctx, "SELECT "+mutatorColumns+" FROM mutators WHERE id = $1", id))
	return m, notFoundOr(err, "get mutator")
}

// CreateMutator inserts a mutator (ID is ignored) and audits it.
func (s *Store) CreateMutator(ctx context.Context, adminID *int64, m Mutator) (Mutator, error) {
	var out Mutator
	err := s.audited(ctx, adminID, "config.mutator.create", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanMutator(tx.QueryRow(ctx,
			"INSERT INTO mutators (code, name, color_hex, entry_offset_min, active, sort_order) VALUES ($1, $2, $3, $4, $5, $6) RETURNING "+mutatorColumns,
			m.Code, m.Name, m.ColorHex, m.EntryOffsetMin, m.Active, m.SortOrder))
		return target("mutator", out.ID), out, err
	})
	return out, err
}

// UpdateMutator replaces every field of the mutator m.ID and audits it.
func (s *Store) UpdateMutator(ctx context.Context, adminID *int64, m Mutator) (Mutator, error) {
	var out Mutator
	err := s.audited(ctx, adminID, "config.mutator.update", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanMutator(tx.QueryRow(ctx,
			"UPDATE mutators SET code = $2, name = $3, color_hex = $4, entry_offset_min = $5, active = $6, sort_order = $7 WHERE id = $1 RETURNING "+mutatorColumns,
			m.ID, m.Code, m.Name, m.ColorHex, m.EntryOffsetMin, m.Active, m.SortOrder))
		return target("mutator", m.ID), out, notFoundIfNoRows(err)
	})
	return out, err
}

// DeleteMutator removes a mutator and audits it.
func (s *Store) DeleteMutator(ctx context.Context, adminID *int64, id int64) error {
	return s.audited(ctx, adminID, "config.mutator.delete", func(tx pgx.Tx) (string, any, error) {
		m, err := scanMutator(tx.QueryRow(ctx, "DELETE FROM mutators WHERE id = $1 RETURNING "+mutatorColumns, id))
		return target("mutator", id), m, notFoundIfNoRows(err)
	})
}

func notFoundIfNoRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// ---- statuses ----

const statusColumns = "id, code, name, counts_as_rest, has_lunch, active"

func scanStatus(row pgx.Row) (CellStatus, error) {
	var x CellStatus
	err := row.Scan(&x.ID, &x.Code, &x.Name, &x.CountsAsRest, &x.HasLunch, &x.Active)
	return x, err
}

func loadStatuses(ctx context.Context, q queryer) ([]CellStatus, error) {
	rows, err := q.Query(ctx, "SELECT "+statusColumns+" FROM statuses ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list statuses: %w", err)
	}
	defer rows.Close()
	out := []CellStatus{}
	for rows.Next() {
		x, err := scanStatus(rows)
		if err != nil {
			return nil, fmt.Errorf("list statuses: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Statuses lists every status.
func (s *Store) Statuses(ctx context.Context) ([]CellStatus, error) { return loadStatuses(ctx, s.db) }

// CellStatus returns one status.
func (s *Store) CellStatus(ctx context.Context, id int64) (CellStatus, error) {
	x, err := scanStatus(s.db.QueryRow(ctx, "SELECT "+statusColumns+" FROM statuses WHERE id = $1", id))
	return x, notFoundOr(err, "get status")
}

// IsProtectedStatus reports whether code is one of the built-in D and V.
func IsProtectedStatus(code string) bool {
	return strings.EqualFold(code, schedule.StatusRest) || strings.EqualFold(code, schedule.StatusVacation)
}

// CreateStatus inserts a status (ID is ignored) and audits it.
func (s *Store) CreateStatus(ctx context.Context, adminID *int64, x CellStatus) (CellStatus, error) {
	var out CellStatus
	err := s.audited(ctx, adminID, "config.status.create", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanStatus(tx.QueryRow(ctx,
			"INSERT INTO statuses (code, name, counts_as_rest, has_lunch, active) VALUES ($1, $2, $3, $4, $5) RETURNING "+statusColumns,
			x.Code, x.Name, x.CountsAsRest, x.HasLunch, x.Active))
		return target("status", out.ID), out, err
	})
	return out, err
}

// UpdateStatus replaces every field of the status x.ID and audits it. The
// code of D and V cannot change (ErrProtected).
func (s *Store) UpdateStatus(ctx context.Context, adminID *int64, x CellStatus) (CellStatus, error) {
	var out CellStatus
	err := s.audited(ctx, adminID, "config.status.update", func(tx pgx.Tx) (string, any, error) {
		var current string
		if err := tx.QueryRow(ctx, "SELECT code FROM statuses WHERE id = $1 FOR UPDATE", x.ID).Scan(&current); err != nil {
			return "", nil, notFoundIfNoRows(err)
		}
		if IsProtectedStatus(current) && current != x.Code {
			return "", nil, ErrProtected
		}
		var err error
		out, err = scanStatus(tx.QueryRow(ctx,
			"UPDATE statuses SET code = $2, name = $3, counts_as_rest = $4, has_lunch = $5, active = $6 WHERE id = $1 RETURNING "+statusColumns,
			x.ID, x.Code, x.Name, x.CountsAsRest, x.HasLunch, x.Active))
		return target("status", x.ID), out, err
	})
	return out, err
}

// DeleteStatus removes a status and audits it. D and V cannot be removed
// (ErrProtected): they are deactivated instead.
func (s *Store) DeleteStatus(ctx context.Context, adminID *int64, id int64) error {
	return s.audited(ctx, adminID, "config.status.delete", func(tx pgx.Tx) (string, any, error) {
		var code string
		if err := tx.QueryRow(ctx, "SELECT code FROM statuses WHERE id = $1 FOR UPDATE", id).Scan(&code); err != nil {
			return "", nil, notFoundIfNoRows(err)
		}
		if IsProtectedStatus(code) {
			return "", nil, ErrProtected
		}
		x, err := scanStatus(tx.QueryRow(ctx, "DELETE FROM statuses WHERE id = $1 RETURNING "+statusColumns, id))
		return target("status", id), x, err
	})
}

// ---- zones ----

const zoneColumns = "id, name, sort_order, rest_limit, active"

func scanZone(row pgx.Row) (Zone, error) {
	var z Zone
	err := row.Scan(&z.ID, &z.Name, &z.SortOrder, &z.RestLimit, &z.Active)
	return z, err
}

func loadZones(ctx context.Context, q queryer) ([]Zone, error) {
	rows, err := q.Query(ctx, "SELECT "+zoneColumns+" FROM zones ORDER BY sort_order, id")
	if err != nil {
		return nil, fmt.Errorf("list zones: %w", err)
	}
	defer rows.Close()
	out := []Zone{}
	for rows.Next() {
		z, err := scanZone(rows)
		if err != nil {
			return nil, fmt.Errorf("list zones: %w", err)
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

// Zones lists every zone.
func (s *Store) Zones(ctx context.Context) ([]Zone, error) { return loadZones(ctx, s.db) }

// Zone returns one zone.
func (s *Store) Zone(ctx context.Context, id int64) (Zone, error) {
	z, err := scanZone(s.db.QueryRow(ctx, "SELECT "+zoneColumns+" FROM zones WHERE id = $1", id))
	return z, notFoundOr(err, "get zone")
}

// CreateZone inserts a zone (ID is ignored) and audits it.
func (s *Store) CreateZone(ctx context.Context, adminID *int64, z Zone) (Zone, error) {
	var out Zone
	err := s.audited(ctx, adminID, "config.zone.create", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanZone(tx.QueryRow(ctx,
			"INSERT INTO zones (name, sort_order, rest_limit, active) VALUES ($1, $2, $3, $4) RETURNING "+zoneColumns,
			z.Name, z.SortOrder, z.RestLimit, z.Active))
		return target("zone", out.ID), out, err
	})
	return out, err
}

// UpdateZone replaces every field of the zone z.ID and audits it.
func (s *Store) UpdateZone(ctx context.Context, adminID *int64, z Zone) (Zone, error) {
	var out Zone
	err := s.audited(ctx, adminID, "config.zone.update", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanZone(tx.QueryRow(ctx,
			"UPDATE zones SET name = $2, sort_order = $3, rest_limit = $4, active = $5 WHERE id = $1 RETURNING "+zoneColumns,
			z.ID, z.Name, z.SortOrder, z.RestLimit, z.Active))
		return target("zone", z.ID), out, notFoundIfNoRows(err)
	})
	return out, err
}

// DeleteZone removes a zone only when no employees or published schedule rows reference it.
func (s *Store) DeleteZone(ctx context.Context, adminID *int64, id int64) error {
	err := s.audited(ctx, adminID, "config.zone.delete", func(tx pgx.Tx) (string, any, error) {
		z, err := scanZone(tx.QueryRow(ctx, "DELETE FROM zones WHERE id = $1 RETURNING "+zoneColumns, id))
		return target("zone", id), z, notFoundIfNoRows(err)
	})
	if errors.Is(err, ErrInvalidRef) {
		return ErrReferenced
	}
	return err
}

// ---- employees ----

const employeeColumns = "id, zone_id, display_name, normalized_name, aliases, email, email_opt_in, active"

func scanEmployee(row pgx.Row) (Employee, error) {
	var e Employee
	err := row.Scan(&e.ID, &e.ZoneID, &e.DisplayName, &e.NormalizedName, &e.Aliases, &e.Email, &e.EmailOptIn, &e.Active)
	if e.Aliases == nil {
		e.Aliases = []string{}
	}
	return e, err
}

// employeeAudit is the audit detail of an employee: the email address stays
// out of the log.
func employeeAudit(e Employee) map[string]any {
	return map[string]any{
		"zone_id": e.ZoneID, "display_name": e.DisplayName, "aliases": e.Aliases,
		"has_email": e.Email != "", "email_opt_in": e.EmailOptIn, "active": e.Active,
	}
}

// Employees lists employees, by zone order and name.
func (s *Store) Employees(ctx context.Context, f EmployeeFilter) ([]Employee, error) {
	return loadEmployees(ctx, s.db, f)
}

func loadEmployees(ctx context.Context, q queryer, f EmployeeFilter) ([]Employee, error) {
	rows, err := q.Query(ctx,
		"SELECT e.id, e.zone_id, e.display_name, e.normalized_name, e.aliases, e.email, e.email_opt_in, e.active "+
			"FROM employees e JOIN zones z ON z.id = e.zone_id "+
			"WHERE ($1::bigint IS NULL OR e.zone_id = $1) AND ($2::boolean IS NULL OR e.active = $2) "+
			"ORDER BY z.sort_order, z.id, e.normalized_name, e.id", f.ZoneID, f.Active)
	if err != nil {
		return nil, fmt.Errorf("list employees: %w", err)
	}
	defer rows.Close()
	out := []Employee{}
	for rows.Next() {
		e, err := scanEmployee(rows)
		if err != nil {
			return nil, fmt.Errorf("list employees: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Employee returns one employee.
func (s *Store) Employee(ctx context.Context, id int64) (Employee, error) {
	e, err := scanEmployee(s.db.QueryRow(ctx, "SELECT "+employeeColumns+" FROM employees WHERE id = $1", id))
	return e, notFoundOr(err, "get employee")
}

// CreateEmployee inserts an employee (ID and NormalizedName are ignored) and
// audits it. A missing zone gives ErrInvalidRef, a repeated zone + name
// ErrDuplicate.
func (s *Store) CreateEmployee(ctx context.Context, adminID *int64, e Employee) (Employee, error) {
	if e.Aliases == nil {
		e.Aliases = []string{}
	}
	var out Employee
	err := s.audited(ctx, adminID, "config.employee.create", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanEmployee(tx.QueryRow(ctx,
			"INSERT INTO employees (zone_id, display_name, normalized_name, aliases, email, email_opt_in, active) "+
				"VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING "+employeeColumns,
			e.ZoneID, e.DisplayName, schedule.NormalizeName(e.DisplayName), e.Aliases, e.Email, e.EmailOptIn, e.Active))
		return target("employee", out.ID), employeeAudit(out), err
	})
	return out, err
}

// UpdateEmployee replaces every field of the employee e.ID and audits it.
func (s *Store) UpdateEmployee(ctx context.Context, adminID *int64, e Employee) (Employee, error) {
	if e.Aliases == nil {
		e.Aliases = []string{}
	}
	var out Employee
	err := s.audited(ctx, adminID, "config.employee.update", func(tx pgx.Tx) (string, any, error) {
		var err error
		out, err = scanEmployee(tx.QueryRow(ctx,
			"UPDATE employees SET zone_id = $2, display_name = $3, normalized_name = $4, aliases = $5, email = $6, email_opt_in = $7, active = $8 "+
				"WHERE id = $1 RETURNING "+employeeColumns,
			e.ID, e.ZoneID, e.DisplayName, schedule.NormalizeName(e.DisplayName), e.Aliases, e.Email, e.EmailOptIn, e.Active))
		return target("employee", e.ID), employeeAudit(out), notFoundIfNoRows(err)
	})
	return out, err
}

// DeleteEmployee removes an employee only when no published schedule rows reference it.
func (s *Store) DeleteEmployee(ctx context.Context, adminID *int64, id int64) error {
	err := s.audited(ctx, adminID, "config.employee.delete", func(tx pgx.Tx) (string, any, error) {
		e, err := scanEmployee(tx.QueryRow(ctx, "DELETE FROM employees WHERE id = $1 RETURNING "+employeeColumns, id))
		return target("employee", id), employeeAudit(e), notFoundIfNoRows(err)
	})
	if errors.Is(err, ErrInvalidRef) {
		return ErrReferenced
	}
	return err
}
