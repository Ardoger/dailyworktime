package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound is returned when the row asked for does not exist.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate is returned when a unique value (an admin email) is taken.
	ErrDuplicate = errors.New("already exists")
)

// Session subjects.
const (
	SubjectAdmin    = "admin"
	SubjectEmployee = "employee"
)

// Admin is one row of admins.
type Admin struct {
	ID             int64
	Email          string
	PasswordHash   string
	TelegramUserID *int64
	CreatedAt      time.Time
}

// Session is one row of sessions; ID is the SHA-256 of the cookie token.
type Session struct {
	ID         []byte
	Subject    string
	SubjectID  int64
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// AuditEntry is an admin action to record. AdminID is nil for the CLI.
type AuditEntry struct {
	AdminID *int64
	Action  string
	Target  string
	// Detail is marshalled to JSON; nil stores {}.
	Detail any
}

// AuditRecord is one stored row of audit_log.
type AuditRecord struct {
	ID        int64
	AdminID   *int64
	Action    string
	Target    string
	Detail    json.RawMessage
	CreatedAt time.Time
}

// Store runs the application queries. Every value travels as a query
// parameter: no SQL is built from data.
type Store struct {
	db *pgxpool.Pool
}

// New wraps a pool.
func New(db *pgxpool.Pool) *Store { return &Store{db: db} }

const adminColumns = "id, email, password_hash, telegram_user_id, created_at"

func scanAdmin(row pgx.Row) (Admin, error) {
	var a Admin
	err := row.Scan(&a.ID, &a.Email, &a.PasswordHash, &a.TelegramUserID, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Admin{}, ErrNotFound
	}
	return a, err
}

// CreateAdmin inserts an admin; email must already be normalized.
func (s *Store) CreateAdmin(ctx context.Context, email, passwordHash string) (Admin, error) {
	a, err := scanAdmin(s.db.QueryRow(ctx,
		"INSERT INTO admins (email, password_hash) VALUES ($1, $2) RETURNING "+adminColumns, email, passwordHash))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Admin{}, ErrDuplicate
	}
	if err != nil {
		return Admin{}, fmt.Errorf("create admin: %w", err)
	}
	return a, nil
}

// AdminByEmail finds an admin by normalized email.
func (s *Store) AdminByEmail(ctx context.Context, email string) (Admin, error) {
	return scanAdmin(s.db.QueryRow(ctx, "SELECT "+adminColumns+" FROM admins WHERE email = $1", email))
}

// AdminByID finds an admin by id.
func (s *Store) AdminByID(ctx context.Context, id int64) (Admin, error) {
	return scanAdmin(s.db.QueryRow(ctx, "SELECT "+adminColumns+" FROM admins WHERE id = $1", id))
}

// ListAdmins returns every admin by id.
func (s *Store) ListAdmins(ctx context.Context) ([]Admin, error) {
	rows, err := s.db.Query(ctx, "SELECT "+adminColumns+" FROM admins ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list admins: %w", err)
	}
	defer rows.Close()
	var out []Admin
	for rows.Next() {
		a, err := scanAdmin(rows)
		if err != nil {
			return nil, fmt.Errorf("list admins: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAdminPassword stores a new hash. With revokeSessions every session of
// the admin is deleted in the same transaction.
func (s *Store) SetAdminPassword(ctx context.Context, id int64, passwordHash string, revokeSessions bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE admins SET password_hash = $2 WHERE id = $1", id, passwordHash)
		if err != nil {
			return fmt.Errorf("set admin password: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if revokeSessions {
			if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE subject = $1 AND subject_id = $2", SubjectAdmin, id); err != nil {
				return fmt.Errorf("revoke admin sessions: %w", err)
			}
		}
		return nil
	})
}

// CreateSession inserts a session.
func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	_, err := s.db.Exec(ctx,
		"INSERT INTO sessions (id, subject, subject_id, created_at, last_seen_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6)",
		sess.ID, sess.Subject, sess.SubjectID, sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// SessionByID finds a session by the hash of its token.
func (s *Store) SessionByID(ctx context.Context, id []byte) (Session, error) {
	var sess Session
	err := s.db.QueryRow(ctx,
		"SELECT id, subject, subject_id, created_at, last_seen_at, expires_at FROM sessions WHERE id = $1", id).
		Scan(&sess.ID, &sess.Subject, &sess.SubjectID, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session: %w", err)
	}
	return sess, nil
}

// TouchSession records activity on a session.
func (s *Store) TouchSession(ctx context.Context, id []byte, at time.Time) error {
	if _, err := s.db.Exec(ctx, "UPDATE sessions SET last_seen_at = $2 WHERE id = $1", id, at); err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// DeleteSession removes one session; a missing one is not an error.
func (s *Store) DeleteSession(ctx context.Context, id []byte) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM sessions WHERE id = $1", id); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes the sessions past their absolute expiry.
func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.db.Exec(ctx, "DELETE FROM sessions WHERE expires_at <= $1", now)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}

// RecordAudit stores an admin action.
func (s *Store) RecordAudit(ctx context.Context, e AuditEntry) error {
	return insertAudit(ctx, s.db, e)
}

// execer is the part of a pool or transaction that insertAudit needs.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func insertAudit(ctx context.Context, q execer, e AuditEntry) error {
	if e.Action == "" {
		return errors.New("audit: empty action")
	}
	detail := []byte("{}")
	if e.Detail != nil {
		var err error
		if detail, err = json.Marshal(e.Detail); err != nil {
			return fmt.Errorf("audit detail: %w", err)
		}
	}
	if _, err := q.Exec(ctx,
		"INSERT INTO audit_log (admin_id, action, target, detail) VALUES ($1, $2, $3, $4)",
		e.AdminID, e.Action, e.Target, detail); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// AuditLog returns the newest entries first, at most limit of them.
func (s *Store) AuditLog(ctx context.Context, limit int) ([]AuditRecord, error) {
	rows, err := s.db.Query(ctx,
		"SELECT id, admin_id, action, target, detail, created_at FROM audit_log ORDER BY id DESC LIMIT $1", limit)
	if err != nil {
		return nil, fmt.Errorf("audit log: %w", err)
	}
	defer rows.Close()
	var out []AuditRecord
	for rows.Next() {
		var r AuditRecord
		if err := rows.Scan(&r.ID, &r.AdminID, &r.Action, &r.Target, &r.Detail, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("audit log: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
