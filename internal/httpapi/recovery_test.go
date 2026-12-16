package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/mail"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

const testPublicURL = "https://horarios.example"

// fakeMailer records the messages instead of sending them.
type fakeMailer struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeMailer) messages() []mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mail.Message(nil), f.sent...)
}

type recoveryEnv struct {
	*authEnv
	pool     *pgxpool.Pool
	mailer   *fakeMailer
	recovery *auth.Recovery
	// rclock is the clock of the recovery links.
	rclock *fakeClock
}

func newRecoveryEnv(t *testing.T, sender bool) *recoveryEnv {
	t.Helper()
	pool := storetest.Pool(t)
	st := store.New(pool)
	e := &recoveryEnv{pool: pool, mailer: &fakeMailer{}, rclock: &fakeClock{t: time.Now()}}
	cfg := auth.RecoveryConfig{Repo: st, PublicURL: testPublicURL, Logger: quietLogger, Now: e.rclock.Now}
	if sender {
		cfg.Sender = e.mailer
	}
	e.recovery = auth.NewRecovery(cfg)
	e.authEnv = newAuthEnv(t, true, st, func(d *Deps) { d.Recovery = e.recovery })
	return e
}

func (e *recoveryEnv) post(path, remote string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "http://dwt.example"+path, bytes.NewReader(b))
	req.RemoteAddr = remote
	return do(e.t, e.h, req)
}

// recover asks for a link and waits for the background work.
func (e *recoveryEnv) recover(remote, email string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.post("/api/auth/recover", remote, recoverRequest{Email: email})
	e.recovery.Wait()
	return rec
}

func (e *recoveryEnv) reset(remote, token, password string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.post("/api/auth/reset", remote, resetRequest{Token: token, Password: password})
}

var linkToken = regexp.MustCompile(`/restablecer\?token=([A-Za-z0-9_-]+)`)

// lastLink returns the token of the newest e-mail.
func (e *recoveryEnv) lastLink() string {
	e.t.Helper()
	msgs := e.mailer.messages()
	if len(msgs) == 0 {
		e.t.Fatal("no recovery e-mail sent")
	}
	m := linkToken.FindStringSubmatch(msgs[len(msgs)-1].Text)
	if m == nil {
		e.t.Fatalf("no link in %q", msgs[len(msgs)-1].Text)
	}
	return m[1]
}

func (e *recoveryEnv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decodeBody[codedError](t, rec).Error.Code
}

// newPhrase is a valid new password, built so no literal sits in the source.
func newPhrase() string {
	return strings.Join([]string{"nueva", "frase", "bastante", "larga", "9"}, " ")
}

func TestRecoverAnswersAlikeWhetherTheAdminExists(t *testing.T) {
	env := newRecoveryEnv(t, true)
	known := env.recover("198.51.100.1:1", "  ANA@example.org ")
	for name, email := range map[string]string{
		"unknown":   "nadie@example.org",
		"malformed": "no es un correo",
		"injection": "' OR 1=1 --",
	} {
		rec := env.recover("198.51.100.2:1", email)
		if rec.Code != known.Code || rec.Body.String() != known.Body.String() {
			t.Errorf("%s: %d %s; known admin: %d %s", name, rec.Code, rec.Body.String(), known.Code, known.Body.String())
		}
	}
	if known.Code != http.StatusOK || !strings.Contains(known.Body.String(), "Si la cuenta existe") {
		t.Errorf("recover = %d %s", known.Code, known.Body.String())
	}
	if cc := known.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}

	msgs := env.mailer.messages()
	if len(msgs) != 1 || msgs[0].To != adminEmail || len(msgs[0].Image) != 0 {
		t.Fatalf("sent %+v, want one e-mail to %s", msgs, adminEmail)
	}
	// The link is built from PUBLIC_URL, never from the Host of the request.
	if !strings.Contains(msgs[0].Text, testPublicURL+"/restablecer?token=") || strings.Contains(msgs[0].Text, "dwt.example") {
		t.Errorf("link = %q", msgs[0].Text)
	}

	// Only the SHA-256 of the 32-byte token is stored, valid for 30 minutes.
	token := env.lastLink()
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q: %d bytes, %v", token, len(raw), err)
	}
	sum := sha256.Sum256(raw)
	if n := env.count("SELECT count(*) FROM password_resets WHERE id = $1 AND used_at IS NULL "+
		"AND expires_at - created_at = interval '30 minutes'", sum[:]); n != 1 {
		t.Errorf("stored links with the hash = %d", n)
	}
	if n := env.count("SELECT count(*) FROM password_resets WHERE id = $1 OR id = $2", raw, []byte(token)); n != 0 {
		t.Errorf("the raw token is stored (%d rows)", n)
	}
}

func TestResetSetsPasswordClosesSessionsAndAudits(t *testing.T) {
	env := newRecoveryEnv(t, true)
	first, second := env.login(), env.login()
	env.recover("198.51.100.1:1", adminEmail)
	token := env.lastLink()

	// A weak password is refused and the link keeps working.
	weak := env.reset(clientAddr, token, "corta")
	if weak.Code != http.StatusBadRequest || errorCode(t, weak) != codeWeakChoice {
		t.Errorf("weak password = %d %s", weak.Code, weak.Body.String())
	}

	rec := env.reset(clientAddr, token, newPhrase())
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body.String())
	}
	if c := cookieOf(rec, env.cookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("reset did not clear the session cookie: %+v", c)
	}
	for _, tok := range []string{first, second} {
		if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusUnauthorized {
			t.Errorf("session after reset: me = %d, want 401", got)
		}
	}
	if n := env.count("SELECT count(*) FROM sessions WHERE subject = 'admin' AND subject_id = $1", env.admin.ID); n != 0 {
		t.Errorf("%d admin sessions left", n)
	}
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'admin.reset_password' AND admin_id = $1 "+
		"AND target = $2 AND detail->>'via' = 'email'", env.admin.ID, adminEmail); n != 1 {
		t.Errorf("audit rows = %d", n)
	}
	var hash string
	if err := env.pool.QueryRow(context.Background(), "SELECT password_hash FROM admins WHERE id = $1", env.admin.ID).
		Scan(&hash); err != nil || !strings.HasPrefix(hash, "$argon2id$") || hash == env.admin.PasswordHash {
		t.Errorf("stored hash %q, %v", hash, err)
	}
	if got := env.loginFrom(clientAddr, adminEmail, adminPhrase).Code; got != http.StatusUnauthorized {
		t.Errorf("old password login = %d", got)
	}
	if got := env.loginFrom(clientAddr, adminEmail, newPhrase()).Code; got != http.StatusOK {
		t.Errorf("new password login = %d", got)
	}

	// The link works once.
	again := env.reset(clientAddr, token, newPhrase()+"!")
	if again.Code != http.StatusBadRequest || errorCode(t, again) != codeLinkInvalid {
		t.Errorf("reused link = %d %s", again.Code, again.Body.String())
	}
}

func TestResetRejectsExpiredAlteredAndReplacedLinks(t *testing.T) {
	env := newRecoveryEnv(t, true)
	invalid := func(name, token string) {
		t.Helper()
		rec := env.reset(clientAddr, token, newPhrase())
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != codeLinkInvalid {
			t.Errorf("%s: reset = %d %s", name, rec.Code, rec.Body.String())
		}
	}

	env.recover("198.51.100.1:1", adminEmail)
	old := env.lastLink()
	env.recover("198.51.100.1:1", adminEmail)
	current := env.lastLink()
	if old == current {
		t.Fatal("two requests gave the same link")
	}
	if n := env.count("SELECT count(*) FROM password_resets WHERE admin_id = $1", env.admin.ID); n != 1 {
		t.Errorf("links of the admin = %d, want only the newest", n)
	}
	invalid("replaced", old)

	altered := []byte(current)
	if altered[5] == 'A' {
		altered[5] = 'B'
	} else {
		altered[5] = 'A'
	}
	invalid("altered", string(altered))
	invalid("truncated", current[:len(current)-1])
	invalid("empty", "")

	env.rclock.Advance(30 * time.Minute)
	invalid("expired", current)
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'admin.reset_password'"); n != 0 {
		t.Errorf("audit rows after failed resets = %d", n)
	}
}

func TestRecoverWithoutSMTPSendsNothing(t *testing.T) {
	env := newRecoveryEnv(t, false)
	if rec := env.recover(clientAddr, adminEmail); rec.Code != http.StatusOK {
		t.Errorf("recover = %d", rec.Code)
	}
	if n := env.count("SELECT count(*) FROM password_resets"); n != 0 {
		t.Errorf("%d links stored without a way to send them", n)
	}
}

func TestRecoveryRateLimits(t *testing.T) {
	env := newRecoveryEnv(t, true)

	// Per address: the same email from many IPs.
	for i := range DefaultLoginLimit {
		if rec := env.recover(fmt.Sprintf("198.51.100.%d:1", i+1), "nadie@example.org"); rec.Code != http.StatusOK {
			t.Fatalf("recover %d = %d", i, rec.Code)
		}
	}
	rec := env.recover("198.51.100.99:1", " NADIE@example.org")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("recover over the account limit = %d", rec.Code)
	}

	// Per IP: many addresses from one IP.
	for i := range DefaultLoginLimit {
		if rec := env.recover("192.0.2.1:1", fmt.Sprintf("u%d@example.org", i)); rec.Code != http.StatusOK {
			t.Fatalf("recover %d = %d", i, rec.Code)
		}
	}
	if rec := env.recover("192.0.2.1:1", "otro@example.org"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("recover over the IP limit = %d", rec.Code)
	}

	// Resets per IP.
	for i := range DefaultLoginLimit {
		if rec := env.reset("192.0.2.2:1", "x", newPhrase()); rec.Code != http.StatusBadRequest {
			t.Fatalf("reset %d = %d", i, rec.Code)
		}
	}
	if rec := env.reset("192.0.2.2:1", "x", newPhrase()); rec.Code != http.StatusTooManyRequests {
		t.Errorf("reset over the IP limit = %d", rec.Code)
	}
	if rec := env.reset("192.0.2.3:1", "x", newPhrase()); rec.Code != http.StatusBadRequest {
		t.Errorf("reset from another IP = %d", rec.Code)
	}

	// The limits did not swallow a real request from a fresh IP.
	before := len(env.mailer.messages())
	if rec := env.recover("192.0.2.9:1", adminEmail); rec.Code != http.StatusOK || len(env.mailer.messages()) != before+1 {
		t.Errorf("fresh recover = %d, sent %d", rec.Code, len(env.mailer.messages())-before)
	}
}

func TestRecoveryRejectsBadBodies(t *testing.T) {
	env := newRecoveryEnv(t, true)
	big := strings.Repeat("a", recoverMaxBody+1)
	if rec := env.post("/api/auth/recover", clientAddr, map[string]string{"email": big}); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big recover = %d", rec.Code)
	}
	if rec := env.post("/api/auth/recover", clientAddr, map[string]string{"email": adminEmail, "role": "admin"}); rec.Code != http.StatusBadRequest {
		t.Errorf("extra field = %d", rec.Code)
	}
	env.recovery.Wait()
	if n := len(env.mailer.messages()); n != 0 {
		t.Errorf("sent %d e-mails for bad bodies", n)
	}
}

func TestResetPageSendsNoReferrer(t *testing.T) {
	h := uiRouter(testFS())
	for path, want := range map[string]string{
		"/restablecer?token=abc": "no-referrer",
		"/restablecer":           "no-referrer",
		"/recuperar":             "strict-origin-when-cross-origin",
		"/entrar":                "strict-origin-when-cross-origin",
		"/restablecerx":          "strict-origin-when-cross-origin",
	} {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Referrer-Policy"); got != want {
			t.Errorf("%s: Referrer-Policy = %q, want %q", path, got, want)
		}
	}
}
