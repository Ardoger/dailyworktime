package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Telegram link statuses (telegram_links.status).
const (
	LinkPending  = "pending"
	LinkApproved = "approved"
	LinkRejected = "rejected"
	LinkRevoked  = "revoked"
	LinkExpired  = "expired"
)

var (
	// ErrLinkNotPending is returned when a link was already decided.
	ErrLinkNotPending = errors.New("telegram link is not pending")
	// ErrLinkExpired is returned when a pending request passed its expiry.
	ErrLinkExpired = errors.New("telegram link request expired")
	// ErrLinkUnavailable is returned when the employee asked for is not an
	// active employee of an active zone without an approved link.
	ErrLinkUnavailable = errors.New("employee cannot be linked")
)

// TelegramLink is one row of telegram_links with the name and zone of its
// employee.
type TelegramLink struct {
	ID             int64
	EmployeeID     int64
	TelegramUserID int64
	ChatID         int64
	Status         string
	RequestedAt    time.Time
	ExpiresAt      time.Time
	DecidedAt      *time.Time
	DecidedBy      *int64
	EmployeeName   string
	ZoneName       string
}

const linkSelect = "SELECT l.id, l.employee_id, l.telegram_user_id, l.chat_id, l.status, l.requested_at, l.expires_at, " +
	"l.decided_at, l.decided_by, e.display_name, z.name " +
	"FROM telegram_links l JOIN employees e ON e.id = l.employee_id JOIN zones z ON z.id = e.zone_id "

func scanLink(row pgx.Row) (TelegramLink, error) {
	var l TelegramLink
	err := row.Scan(&l.ID, &l.EmployeeID, &l.TelegramUserID, &l.ChatID, &l.Status, &l.RequestedAt, &l.ExpiresAt,
		&l.DecidedAt, &l.DecidedBy, &l.EmployeeName, &l.ZoneName)
	return l, err
}

// linkableCondition holds for an active employee e of an active zone z with
// no approved link.
const linkableCondition = "e.active AND z.active AND NOT EXISTS " +
	"(SELECT 1 FROM telegram_links a WHERE a.employee_id = e.id AND a.status = 'approved')"

// AdminByTelegramUserID finds the admin that Telegram user is.
func (s *Store) AdminByTelegramUserID(ctx context.Context, telegramUserID int64) (Admin, error) {
	return scanAdmin(s.db.QueryRow(ctx, "SELECT "+adminColumns+" FROM admins WHERE telegram_user_id = $1", telegramUserID))
}

// SetAdminTelegramUser sets the Telegram user of the admin with that
// normalized email. ErrDuplicate means another admin has that Telegram user.
func (s *Store) SetAdminTelegramUser(ctx context.Context, email string, telegramUserID int64) (Admin, error) {
	a, err := scanAdmin(s.db.QueryRow(ctx,
		"UPDATE admins SET telegram_user_id = $2 WHERE email = $1 RETURNING "+adminColumns, email, telegramUserID))
	if errors.Is(err, ErrNotFound) {
		return Admin{}, ErrNotFound
	}
	if err != nil {
		return Admin{}, mapPgErr(fmt.Errorf("set admin telegram user: %w", err))
	}
	return a, nil
}

// ActiveTelegramLink returns the approved link of a Telegram user, or its
// pending request that has not expired at now.
func (s *Store) ActiveTelegramLink(ctx context.Context, telegramUserID int64, now time.Time) (TelegramLink, error) {
	l, err := scanLink(s.db.QueryRow(ctx, linkSelect+
		"WHERE l.telegram_user_id = $1 AND (l.status = 'approved' OR (l.status = 'pending' AND l.expires_at > $2)) "+
		"ORDER BY l.id DESC LIMIT 1", telegramUserID, now))
	return l, notFoundOr(err, "read telegram link")
}

// LinkableEmployees lists the employees of a zone someone may ask to be:
// active, in an active zone and without an approved link.
func (s *Store) LinkableEmployees(ctx context.Context, zoneID int64) ([]Employee, error) {
	rows, err := s.db.Query(ctx,
		"SELECT e.id, e.zone_id, e.display_name, e.normalized_name, e.aliases, e.email, e.email_opt_in, e.active "+
			"FROM employees e JOIN zones z ON z.id = e.zone_id WHERE e.zone_id = $1 AND "+linkableCondition+
			" ORDER BY e.normalized_name, e.id", zoneID)
	if err != nil {
		return nil, fmt.Errorf("list linkable employees: %w", err)
	}
	defer rows.Close()
	out := []Employee{}
	for rows.Next() {
		e, err := scanEmployee(rows)
		if err != nil {
			return nil, fmt.Errorf("list linkable employees: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RequestTelegramLink stores a pending request of l.TelegramUserID to be
// l.EmployeeID, from l.RequestedAt until l.ExpiresAt. The user's expired
// requests are closed first. ErrDuplicate means the user already has an
// active link; ErrLinkUnavailable that the employee cannot be linked.
func (s *Store) RequestTelegramLink(ctx context.Context, l TelegramLink) (TelegramLink, error) {
	var out TelegramLink
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			"UPDATE telegram_links SET status = 'expired' WHERE telegram_user_id = $1 AND status = 'pending' AND expires_at <= $2",
			l.TelegramUserID, l.RequestedAt); err != nil {
			return fmt.Errorf("expire telegram links: %w", err)
		}
		var ok bool
		if err := tx.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM employees e JOIN zones z ON z.id = e.zone_id WHERE e.id = $1 AND "+linkableCondition+")",
			l.EmployeeID).Scan(&ok); err != nil {
			return fmt.Errorf("check employee: %w", err)
		}
		if !ok {
			return ErrLinkUnavailable
		}
		var id int64
		if err := tx.QueryRow(ctx,
			"INSERT INTO telegram_links (employee_id, telegram_user_id, chat_id, status, requested_at, expires_at) "+
				"VALUES ($1, $2, $3, 'pending', $4, $5) RETURNING id",
			l.EmployeeID, l.TelegramUserID, l.ChatID, l.RequestedAt, l.ExpiresAt).Scan(&id); err != nil {
			return mapPgErr(err)
		}
		var err error
		out, err = scanLink(tx.QueryRow(ctx, linkSelect+"WHERE l.id = $1", id))
		return err
	})
	if err != nil {
		if errors.Is(err, ErrDuplicate) || errors.Is(err, ErrLinkUnavailable) {
			return TelegramLink{}, err
		}
		return TelegramLink{}, fmt.Errorf("request telegram link: %w", err)
	}
	return out, nil
}

// DecideTelegramLink approves or rejects the pending request id as adminID
// at now and audits the decision; via says where it was made ("telegram" or
// "web"). ErrNotFound, ErrLinkNotPending and ErrLinkExpired (the request is
// then closed as expired) leave it undecided; ErrDuplicate means the
// employee got another approved link meanwhile.
func (s *Store) DecideTelegramLink(ctx context.Context, id, adminID int64, approve bool, via string, now time.Time) (TelegramLink, error) {
	var out TelegramLink
	expired := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		l, err := scanLink(tx.QueryRow(ctx, linkSelect+"WHERE l.id = $1 FOR UPDATE OF l", id))
		if err != nil {
			return notFoundOr(err, "read telegram link")
		}
		if l.Status != LinkPending {
			return ErrLinkNotPending
		}
		if !l.ExpiresAt.After(now) {
			expired = true
			_, err := tx.Exec(ctx, "UPDATE telegram_links SET status = 'expired' WHERE id = $1", id)
			return err
		}
		status, action := LinkRejected, "telegram_link.reject"
		if approve {
			status, action = LinkApproved, "telegram_link.approve"
		}
		if _, err := tx.Exec(ctx,
			"UPDATE telegram_links SET status = $2, decided_at = $3, decided_by = $4 WHERE id = $1",
			id, status, now, adminID); err != nil {
			return mapPgErr(err)
		}
		l.Status, l.DecidedAt, l.DecidedBy = status, &now, &adminID
		out = l
		return insertAudit(ctx, tx, AuditEntry{
			AdminID: &adminID, Action: action, Target: target("telegram_link", id),
			Detail: map[string]any{"employee_id": l.EmployeeID, "telegram_user_id": l.TelegramUserID, "via": via},
		})
	})
	switch {
	case err != nil:
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrLinkNotPending) || errors.Is(err, ErrDuplicate) {
			return TelegramLink{}, err
		}
		return TelegramLink{}, fmt.Errorf("decide telegram link: %w", err)
	case expired:
		return TelegramLink{}, ErrLinkExpired
	}
	return out, nil
}

// RevokeTelegramLink ends the active link (or pending request) of a
// Telegram user at the user's own request and audits it. ErrNotFound means
// there is none.
func (s *Store) RevokeTelegramLink(ctx context.Context, telegramUserID int64, now time.Time) (TelegramLink, error) {
	var out TelegramLink
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		l, err := scanLink(tx.QueryRow(ctx, linkSelect+
			"WHERE l.telegram_user_id = $1 AND (l.status = 'approved' OR (l.status = 'pending' AND l.expires_at > $2)) "+
			"ORDER BY l.id DESC LIMIT 1 FOR UPDATE OF l", telegramUserID, now))
		if err != nil {
			return notFoundOr(err, "read telegram link")
		}
		if _, err := tx.Exec(ctx,
			"UPDATE telegram_links SET status = 'revoked', decided_at = $2, decided_by = NULL WHERE id = $1", l.ID, now); err != nil {
			return err
		}
		l.Status, l.DecidedAt, l.DecidedBy = LinkRevoked, &now, nil
		out = l
		return insertAudit(ctx, tx, AuditEntry{
			Action: "telegram_link.revoke", Target: target("telegram_link", l.ID),
			Detail: map[string]any{"employee_id": l.EmployeeID, "telegram_user_id": l.TelegramUserID, "by": "user"},
		})
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return TelegramLink{}, err
		}
		return TelegramLink{}, fmt.Errorf("revoke telegram link: %w", err)
	}
	return out, nil
}
