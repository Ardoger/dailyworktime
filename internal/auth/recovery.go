package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/Ardoger/dailyworktime/internal/mail"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// ResetLinkValidity is how long a recovery link works (SEGURIDAD 14).
const ResetLinkValidity = 30 * time.Minute

const (
	// requestTimeout bounds one recovery request in the background: the
	// lookup, the stored link and the SMTP conversation.
	requestTimeout = 3 * time.Minute

	// maxPendingRequests bounds the recovery e-mails on their way at once;
	// past it a request is dropped (the rate limits make that rare).
	maxPendingRequests = 8

	// auditResetAction is the audit action of a password set with a link,
	// the same as the CLI reset-password.
	auditResetAction = "admin.reset_password"
)

// ErrResetLinkInvalid is every reason a recovery link does not work: unknown,
// malformed, expired, already used or replaced by a newer one.
var ErrResetLinkInvalid = errors.New("invalid or expired recovery link")

// RecoveryRepo is the storage the recovery needs (*store.Store in production).
type RecoveryRepo interface {
	AdminByEmail(ctx context.Context, email string) (store.Admin, error)
	AdminByID(ctx context.Context, id int64) (store.Admin, error)
	CreatePasswordReset(ctx context.Context, pr store.PasswordReset) error
	PasswordResetByID(ctx context.Context, id []byte) (store.PasswordReset, error)
	UsePasswordReset(ctx context.Context, id []byte, adminID int64, passwordHash string, at time.Time, audit store.AuditEntry) error
}

// RecoveryConfig are the collaborators of a Recovery.
type RecoveryConfig struct {
	Repo RecoveryRepo
	// Sender e-mails the links; nil (no SMTP) sends nothing and creates no
	// link: the CLI reset-password is the way then.
	Sender mail.Sender
	// PublicURL is PUBLIC_URL: links are built from it, never from the Host
	// header of the request.
	PublicURL string
	Logger    *slog.Logger
	// Now and Hasher default to time.Now and argon2id with DefaultParams.
	Now    func() time.Time
	Hasher *Hasher
}

// Recovery is the admin password recovery by e-mail: a one-use link valid
// for ResetLinkValidity, stored only as the SHA-256 of its token.
type Recovery struct {
	cfg     RecoveryConfig
	pending chan struct{}
	wg      sync.WaitGroup
}

// NewRecovery builds the recovery service.
func NewRecovery(cfg RecoveryConfig) *Recovery {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Hasher == nil {
		cfg.Hasher = NewHasher(DefaultParams)
	}
	return &Recovery{cfg: cfg, pending: make(chan struct{}, maxPendingRequests)}
}

// Start runs Request in the background and returns at once, so the caller
// answers in the same time whether the account exists or not. Wait waits for
// the requests started.
func (r *Recovery) Start(ctx context.Context, email string) {
	select {
	case r.pending <- struct{}{}:
	default:
		r.cfg.Logger.WarnContext(ctx, "password recovery dropped: too many on their way")
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() { <-r.pending }()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
		defer cancel()
		if err := r.Request(ctx, email); err != nil {
			r.cfg.Logger.ErrorContext(ctx, "password recovery", "error", err)
		}
	}()
}

// Wait blocks until every request started with Start has finished.
func (r *Recovery) Wait() { r.wg.Wait() }

// Request e-mails a recovery link to the admin with email. An unknown or
// malformed address is not an error: nothing is sent and the caller cannot
// tell. A new link replaces the earlier ones of the admin.
func (r *Recovery) Request(ctx context.Context, email string) error {
	if r.cfg.Sender == nil {
		r.cfg.Logger.WarnContext(ctx, "password recovery asked but SMTP is off: use the CLI reset-password")
		return nil
	}
	norm, err := NormalizeEmail(email)
	if err != nil {
		return nil
	}
	admin, err := r.cfg.Repo.AdminByEmail(ctx, norm)
	if errors.Is(err, store.ErrNotFound) {
		r.cfg.Logger.InfoContext(ctx, "password recovery for an unknown address")
		return nil
	}
	if err != nil {
		return err
	}
	token, id := newToken()
	now := r.cfg.Now()
	if err := r.cfg.Repo.CreatePasswordReset(ctx, store.PasswordReset{
		ID: id, AdminID: admin.ID, CreatedAt: now, ExpiresAt: now.Add(ResetLinkValidity),
	}); err != nil {
		return err
	}
	link := r.cfg.PublicURL + "/restablecer?token=" + url.QueryEscape(token)
	msg, err := mail.ResetMessage(admin.Email, link, ResetLinkValidity)
	if err != nil {
		return err
	}
	if err := r.cfg.Sender.Send(ctx, msg); err != nil {
		return fmt.Errorf("send recovery link to admin %d: %w", admin.ID, err)
	}
	r.cfg.Logger.InfoContext(ctx, "password recovery link sent", "admin_id", admin.ID)
	return nil
}

// Reset sets password for the admin of a valid recovery link: it applies the
// password policy, hashes with argon2id, marks the link used, closes every
// session of the admin and records audit, all at once. ErrResetLinkInvalid
// covers every unusable link; policy errors (ErrPasswordTooShort…) leave the
// link usable for another try.
func (r *Recovery) Reset(ctx context.Context, token, password string, detail map[string]any) (store.Admin, error) {
	id, ok := TokenID(token)
	if !ok {
		return store.Admin{}, ErrResetLinkInvalid
	}
	pr, err := r.cfg.Repo.PasswordResetByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Admin{}, ErrResetLinkInvalid
	}
	if err != nil {
		return store.Admin{}, err
	}
	now := r.cfg.Now()
	if pr.UsedAt != nil || !now.Before(pr.ExpiresAt) {
		return store.Admin{}, ErrResetLinkInvalid
	}
	admin, err := r.cfg.Repo.AdminByID(ctx, pr.AdminID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Admin{}, ErrResetLinkInvalid
	}
	if err != nil {
		return store.Admin{}, err
	}
	if err := CheckPassword(password, admin.Email); err != nil {
		return store.Admin{}, err
	}
	h, err := r.cfg.Hasher.Hash(password)
	if err != nil {
		return store.Admin{}, err
	}
	err = r.cfg.Repo.UsePasswordReset(ctx, id, admin.ID, h, now, store.AuditEntry{
		AdminID: &admin.ID, Action: auditResetAction, Target: admin.Email, Detail: detail,
	})
	if errors.Is(err, store.ErrNotFound) {
		return store.Admin{}, ErrResetLinkInvalid // used or replaced meanwhile
	}
	if err != nil {
		return store.Admin{}, err
	}
	return admin, nil
}
