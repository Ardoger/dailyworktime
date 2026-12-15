package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
)

var (
	// ErrInvalidCredentials is the only login failure callers see: it does not
	// tell an unknown email from a wrong password.
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrNoSession is returned for a missing, malformed, unknown or expired token.
	ErrNoSession = errors.New("no valid session")
)

// Policy is the lifetime of a session: Absolute from its creation and Idle
// since the last request.
type Policy struct {
	Absolute time.Duration
	Idle     time.Duration
}

var (
	// AdminPolicy keeps admin sessions short.
	AdminPolicy = Policy{Absolute: 12 * time.Hour, Idle: 2 * time.Hour}
	// EmployeePolicy is longer so the PWA stays signed in (login arrives in F5).
	EmployeePolicy = Policy{Absolute: 30 * 24 * time.Hour, Idle: 7 * 24 * time.Hour}
)

// touchEvery limits the last_seen_at writes to one per minute and session.
const touchEvery = time.Minute

// Repo is the storage the service needs (*store.Store in production).
type Repo interface {
	CreateAdmin(ctx context.Context, email, passwordHash string) (store.Admin, error)
	AdminByEmail(ctx context.Context, email string) (store.Admin, error)
	AdminByID(ctx context.Context, id int64) (store.Admin, error)
	Employee(ctx context.Context, id int64) (store.Employee, error)
	SetAdminPassword(ctx context.Context, id int64, passwordHash string, revokeSessions bool) error
	CreateSession(ctx context.Context, sess store.Session) error
	SessionByID(ctx context.Context, id []byte) (store.Session, error)
	TouchSession(ctx context.Context, id []byte, at time.Time) error
	DeleteSession(ctx context.Context, id []byte) error
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error)
}

// Service signs admins in and validates sessions.
type Service struct {
	repo     Repo
	hasher   *Hasher
	now      func() time.Time
	policies map[string]Policy
}

// Option configures a Service.
type Option func(*Service)

// WithClock replaces time.Now (tests).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithHasher replaces the default argon2id hasher.
func WithHasher(h *Hasher) Option { return func(s *Service) { s.hasher = h } }

// New builds the service.
func New(repo Repo, opts ...Option) *Service {
	s := &Service{
		repo:     repo,
		now:      time.Now,
		policies: map[string]Policy{store.SubjectAdmin: AdminPolicy, store.SubjectEmployee: EmployeePolicy},
	}
	for _, o := range opts {
		o(s)
	}
	if s.hasher == nil {
		s.hasher = NewHasher(DefaultParams)
	}
	return s
}

// Login checks an admin's email and password and opens a new session. Every
// failure is ErrInvalidCredentials (possibly joined with an internal cause to
// log) and costs one argon2id verification, whether the account exists or not.
func (s *Service) Login(ctx context.Context, email, password string) (string, store.Session, store.Admin, error) {
	var admin store.Admin
	found := false
	if norm, err := NormalizeEmail(email); err == nil && password != "" {
		admin, err = s.repo.AdminByEmail(ctx, norm)
		switch {
		case err == nil:
			found = true
		case !errors.Is(err, store.ErrNotFound):
			return "", store.Session{}, store.Admin{}, err
		}
	}
	if !found {
		s.hasher.VerifyDummy(password)
		return "", store.Session{}, store.Admin{}, ErrInvalidCredentials
	}

	ok, rehash, err := s.hasher.Verify(password, admin.PasswordHash)
	if err != nil {
		return "", store.Session{}, store.Admin{}, errors.Join(ErrInvalidCredentials, fmt.Errorf("admin %d: %w", admin.ID, err))
	}
	if !ok {
		return "", store.Session{}, store.Admin{}, ErrInvalidCredentials
	}
	if rehash {
		if h, err := s.hasher.Hash(password); err == nil {
			if err := s.repo.SetAdminPassword(ctx, admin.ID, h, false); err != nil {
				slog.WarnContext(ctx, "rehash admin password", "admin_id", admin.ID, "error", err)
			}
		}
	}
	if _, err := s.repo.DeleteExpiredSessions(ctx, s.now()); err != nil {
		slog.WarnContext(ctx, "delete expired sessions", "error", err)
	}
	token, sess, err := s.CreateSession(ctx, store.SubjectAdmin, admin.ID)
	if err != nil {
		return "", store.Session{}, store.Admin{}, err
	}
	return token, sess, admin, nil
}

// CreateSession opens a session for subject and returns its cookie token.
func (s *Service) CreateSession(ctx context.Context, subject string, subjectID int64) (string, store.Session, error) {
	pol, ok := s.policies[subject]
	if !ok {
		return "", store.Session{}, fmt.Errorf("unknown session subject %q", subject)
	}
	token, id := newToken()
	now := s.now()
	sess := store.Session{ID: id, Subject: subject, SubjectID: subjectID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(pol.Absolute)}
	if err := s.repo.CreateSession(ctx, sess); err != nil {
		return "", store.Session{}, err
	}
	return token, sess, nil
}

// ErrEmployeeInactive is returned when an employee does not exist or is no
// longer active.
var ErrEmployeeInactive = errors.New("employee not found or inactive")

// CreateEmployeeSession opens a session for an active employee. The caller
// must already have verified who the person is (Telegram login, F5): no HTTP
// route calls this without that verification.
func (s *Service) CreateEmployeeSession(ctx context.Context, employeeID int64) (string, store.Session, error) {
	if _, err := s.ActiveEmployee(ctx, employeeID); err != nil {
		return "", store.Session{}, err
	}
	return s.CreateSession(ctx, store.SubjectEmployee, employeeID)
}

// ActiveEmployee returns the employee of a session; ErrEmployeeInactive if
// they were deleted or deactivated since.
func (s *Service) ActiveEmployee(ctx context.Context, id int64) (store.Employee, error) {
	e, err := s.repo.Employee(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !e.Active) {
		return store.Employee{}, ErrEmployeeInactive
	}
	return e, err
}

// Authenticate returns the live session of a cookie token. An expired one
// (absolute or by inactivity) is deleted and reported as ErrNoSession.
func (s *Service) Authenticate(ctx context.Context, token string) (store.Session, error) {
	id, ok := TokenID(token)
	if !ok {
		return store.Session{}, ErrNoSession
	}
	sess, err := s.repo.SessionByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, ErrNoSession
	}
	if err != nil {
		return store.Session{}, err
	}
	pol, known := s.policies[sess.Subject]
	now := s.now()
	if !known || !now.Before(sess.ExpiresAt) || now.Sub(sess.LastSeenAt) >= pol.Idle {
		if err := s.repo.DeleteSession(ctx, id); err != nil {
			return store.Session{}, err
		}
		return store.Session{}, ErrNoSession
	}
	if now.Sub(sess.LastSeenAt) >= touchEvery {
		if err := s.repo.TouchSession(ctx, id, now); err != nil {
			return store.Session{}, err
		}
		sess.LastSeenAt = now
	}
	return sess, nil
}

// Revoke deletes a session by ID (logout, rotation).
func (s *Service) Revoke(ctx context.Context, id []byte) error {
	return s.repo.DeleteSession(ctx, id)
}

// Admin returns an admin by id.
func (s *Service) Admin(ctx context.Context, id int64) (store.Admin, error) {
	return s.repo.AdminByID(ctx, id)
}

// CreateAdmin validates the email and password and stores a new admin.
func (s *Service) CreateAdmin(ctx context.Context, email, password string) (store.Admin, error) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		return store.Admin{}, err
	}
	if err := CheckPassword(password, norm); err != nil {
		return store.Admin{}, err
	}
	h, err := s.hasher.Hash(password)
	if err != nil {
		return store.Admin{}, err
	}
	return s.repo.CreateAdmin(ctx, norm, h)
}

// ResetAdminPassword sets a new password and closes every session of the admin.
func (s *Service) ResetAdminPassword(ctx context.Context, email, password string) (store.Admin, error) {
	norm, err := NormalizeEmail(email)
	if err != nil {
		return store.Admin{}, err
	}
	admin, err := s.repo.AdminByEmail(ctx, norm)
	if err != nil {
		return store.Admin{}, err
	}
	if err := CheckPassword(password, norm); err != nil {
		return store.Admin{}, err
	}
	h, err := s.hasher.Hash(password)
	if err != nil {
		return store.Admin{}, err
	}
	return admin, s.repo.SetAdminPassword(ctx, admin.ID, h, true)
}
