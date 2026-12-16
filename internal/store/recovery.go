package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// PasswordReset is one row of password_resets; ID is the SHA-256 of the
// token in the e-mailed link.
type PasswordReset struct {
	ID        []byte
	AdminID   int64
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    *time.Time
}

// CreatePasswordReset stores a recovery link and, in the same transaction,
// deletes the earlier links of the admin (a new link invalidates the old
// ones) and every expired link.
func (s *Store) CreatePasswordReset(ctx context.Context, pr PasswordReset) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM password_resets WHERE admin_id = $1 OR expires_at <= $2",
			pr.AdminID, pr.CreatedAt); err != nil {
			return fmt.Errorf("delete earlier password resets: %w", err)
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO password_resets (id, admin_id, created_at, expires_at) VALUES ($1, $2, $3, $4)",
			pr.ID, pr.AdminID, pr.CreatedAt, pr.ExpiresAt); err != nil {
			return fmt.Errorf("create password reset: %w", err)
		}
		return nil
	})
}

// PasswordResetByID finds a recovery link by the hash of its token.
func (s *Store) PasswordResetByID(ctx context.Context, id []byte) (PasswordReset, error) {
	var pr PasswordReset
	err := s.db.QueryRow(ctx,
		"SELECT id, admin_id, created_at, expires_at, used_at FROM password_resets WHERE id = $1", id).
		Scan(&pr.ID, &pr.AdminID, &pr.CreatedAt, &pr.ExpiresAt, &pr.UsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PasswordReset{}, ErrNotFound
	}
	if err != nil {
		return PasswordReset{}, fmt.Errorf("get password reset: %w", err)
	}
	return pr, nil
}

// UsePasswordReset spends a recovery link of adminID at time at: in one
// transaction it marks the link used, stores the new password hash, deletes
// every session and every other link of the admin and records audit. A link
// that is unknown, of another admin, already used or expired at at is
// ErrNotFound and changes nothing, so two concurrent uses cannot both win.
func (s *Store) UsePasswordReset(ctx context.Context, id []byte, adminID int64, passwordHash string, at time.Time, audit AuditEntry) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			"UPDATE password_resets SET used_at = $3 WHERE id = $1 AND admin_id = $2 AND used_at IS NULL AND expires_at > $3",
			id, adminID, at)
		if err != nil {
			return fmt.Errorf("use password reset: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if tag, err = tx.Exec(ctx, "UPDATE admins SET password_hash = $2 WHERE id = $1", adminID, passwordHash); err != nil {
			return fmt.Errorf("set admin password: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE subject = $1 AND subject_id = $2", SubjectAdmin, adminID); err != nil {
			return fmt.Errorf("revoke admin sessions: %w", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM password_resets WHERE admin_id = $1 AND id <> $2", adminID, id); err != nil {
			return fmt.Errorf("delete other password resets: %w", err)
		}
		return insertAudit(ctx, tx, audit)
	})
}
