package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Delivery channels and statuses (deliveries.channel, deliveries.status).
const (
	ChannelTelegram = "telegram"
	ChannelEmail    = "email"

	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
	DeliverySkipped = "skipped"
)

// Delivery is one row of deliveries with the name and zone of its employee.
type Delivery struct {
	ID          int64
	ScheduleID  int64
	EmployeeID  int64
	Channel     string
	Status      string
	Attempts    int
	ContentHash string
	SentAt      *time.Time
	Error       string
	Employee    string
	Zone        string
}

// ApprovedTelegramChats maps each of the employees that has an approved
// Telegram link to the chat the bot writes to.
func (s *Store) ApprovedTelegramChats(ctx context.Context, employeeIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(employeeIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx,
		"SELECT employee_id, chat_id FROM telegram_links WHERE status = 'approved' AND employee_id = ANY($1)", employeeIDs)
	if err != nil {
		return nil, fmt.Errorf("list approved links: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var emp, chat int64
		if err := rows.Scan(&emp, &chat); err != nil {
			return nil, fmt.Errorf("list approved links: %w", err)
		}
		out[emp] = chat
	}
	return out, rows.Err()
}

// EmailRecipient is where and to whom an employee's schedule is mailed.
type EmailRecipient struct {
	Email string
	Name  string
}

// EmailRecipients maps each of the active employees that has an address and
// opted in to e-mail to it; the others are left out.
func (s *Store) EmailRecipients(ctx context.Context, employeeIDs []int64) (map[int64]EmailRecipient, error) {
	out := map[int64]EmailRecipient{}
	if len(employeeIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx,
		"SELECT id, email, display_name FROM employees "+
			"WHERE email_opt_in AND email <> '' AND active AND id = ANY($1)", employeeIDs)
	if err != nil {
		return nil, fmt.Errorf("list e-mail recipients: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var r EmailRecipient
		if err := rows.Scan(&id, &r.Email, &r.Name); err != nil {
			return nil, fmt.Errorf("list e-mail recipients: %w", err)
		}
		out[id] = r
	}
	return out, rows.Err()
}

// QueueDeliveries creates the pending delivery of a version for each
// employee on the channel. Rows that already exist are left as they are, so
// queueing again never resets a sent one.
func (s *Store) QueueDeliveries(ctx context.Context, scheduleID int64, employeeIDs []int64, channel string) error {
	if len(employeeIDs) == 0 {
		return nil
	}
	_, err := s.db.Exec(ctx,
		"INSERT INTO deliveries (schedule_id, employee_id, channel) SELECT $1, e, $3 FROM unnest($2::bigint[]) AS e "+
			"ON CONFLICT (schedule_id, employee_id, channel) DO NOTHING", scheduleID, employeeIDs, channel)
	if err != nil {
		return mapPgErr(fmt.Errorf("queue deliveries: %w", err))
	}
	return nil
}

// ClaimDelivery counts one more attempt on a delivery that is still pending
// or failed and returns it. ErrNotFound means there is none to work: it does
// not exist or was already sent or skipped, so the caller has nothing to do.
func (s *Store) ClaimDelivery(ctx context.Context, scheduleID, employeeID int64, channel string) (Delivery, error) {
	var d Delivery
	err := s.db.QueryRow(ctx,
		"UPDATE deliveries SET attempts = attempts + 1 WHERE schedule_id = $1 AND employee_id = $2 AND channel = $3 "+
			"AND status IN ('pending', 'failed') RETURNING id, schedule_id, employee_id, channel, status, attempts, "+
			"content_hash, sent_at, error", scheduleID, employeeID, channel).
		Scan(&d.ID, &d.ScheduleID, &d.EmployeeID, &d.Channel, &d.Status, &d.Attempts, &d.ContentHash, &d.SentAt, &d.Error)
	return d, notFoundOr(err, "claim delivery")
}

// FinishDelivery records the outcome of an attempt. Only a delivery that is
// not sent yet changes, so a late or repeated call cannot undo a send.
func (s *Store) FinishDelivery(ctx context.Context, id int64, status, contentHash, errText string, now time.Time) error {
	var sentAt *time.Time
	if status == DeliverySent {
		sentAt = &now
	}
	_, err := s.db.Exec(ctx,
		"UPDATE deliveries SET status = $2, content_hash = $3, error = left($4, 300), sent_at = $5 "+
			"WHERE id = $1 AND status <> 'sent'", id, status, contentHash, errText, sentAt)
	if err != nil {
		return fmt.Errorf("finish delivery: %w", err)
	}
	return nil
}

// LastSentHash is the content hash of the last delivery of the week sent to
// the employee on the channel; ErrNotFound if there is none.
func (s *Store) LastSentHash(ctx context.Context, week time.Time, employeeID int64, channel string) (string, error) {
	var h string
	err := s.db.QueryRow(ctx,
		"SELECT d.content_hash FROM deliveries d JOIN schedules s ON s.id = d.schedule_id "+
			"WHERE s.week_start = $1 AND d.employee_id = $2 AND d.channel = $3 AND d.status = 'sent' "+
			"ORDER BY d.sent_at DESC, d.id DESC LIMIT 1", week.Format(time.DateOnly), employeeID, channel).Scan(&h)
	return h, notFoundOr(err, "read last delivery")
}

// ScheduleDeliveries lists the deliveries of a version, by zone and name.
func (s *Store) ScheduleDeliveries(ctx context.Context, scheduleID int64) ([]Delivery, error) {
	rows, err := s.db.Query(ctx,
		"SELECT d.id, d.schedule_id, d.employee_id, d.channel, d.status, d.attempts, d.content_hash, d.sent_at, d.error, "+
			"e.display_name, z.name FROM deliveries d JOIN employees e ON e.id = d.employee_id "+
			"JOIN zones z ON z.id = e.zone_id WHERE d.schedule_id = $1 "+
			"ORDER BY z.sort_order, z.id, e.normalized_name, e.id, d.channel", scheduleID)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		if err := rows.Scan(&d.ID, &d.ScheduleID, &d.EmployeeID, &d.Channel, &d.Status, &d.Attempts, &d.ContentHash,
			&d.SentAt, &d.Error, &d.Employee, &d.Zone); err != nil {
			return nil, fmt.Errorf("list deliveries: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TelegramLinks lists the links with that status (LinkPending or
// LinkApproved) by zone and name; a pending one that expired by now is not
// listed.
func (s *Store) TelegramLinks(ctx context.Context, status string, now time.Time) ([]TelegramLink, error) {
	rows, err := s.db.Query(ctx, linkSelect+
		"WHERE l.status = $1 AND (l.status <> 'pending' OR l.expires_at > $2) "+
		"ORDER BY z.sort_order, z.id, e.normalized_name, l.id", status, now)
	if err != nil {
		return nil, fmt.Errorf("list telegram links: %w", err)
	}
	defer rows.Close()
	out := []TelegramLink{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("list telegram links: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// RevokeTelegramLinkByAdmin ends the approved link id as adminID and audits
// it. ErrNotFound means there is no such link; ErrLinkNotPending that it is
// not approved.
func (s *Store) RevokeTelegramLinkByAdmin(ctx context.Context, id, adminID int64, now time.Time) (TelegramLink, error) {
	var out TelegramLink
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		l, err := scanLink(tx.QueryRow(ctx, linkSelect+"WHERE l.id = $1 FOR UPDATE OF l", id))
		if err != nil {
			return notFoundOr(err, "read telegram link")
		}
		if l.Status != LinkApproved {
			return ErrLinkNotPending
		}
		if _, err := tx.Exec(ctx,
			"UPDATE telegram_links SET status = 'revoked', decided_at = $2, decided_by = $3 WHERE id = $1", id, now, adminID); err != nil {
			return err
		}
		l.Status, l.DecidedAt, l.DecidedBy = LinkRevoked, &now, &adminID
		out = l
		return insertAudit(ctx, tx, AuditEntry{
			AdminID: &adminID, Action: "telegram_link.revoke", Target: target("telegram_link", id),
			Detail: map[string]any{"employee_id": l.EmployeeID, "telegram_user_id": l.TelegramUserID, "by": "admin"},
		})
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrLinkNotPending) {
			return TelegramLink{}, err
		}
		return TelegramLink{}, fmt.Errorf("revoke telegram link: %w", err)
	}
	return out, nil
}
