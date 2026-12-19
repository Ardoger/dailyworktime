package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

// testBotToken is shaped like a BotFather token and built at run time.
func testBotToken() string { return strconv.Itoa(4242) + ":" + strings.Repeat("t", 20) }

const testBotName = "dwt_horarios_bot"

// fakeLinks is an in-memory TelegramLinks: links by Telegram user, and the
// audit entries recorded.
type fakeLinks struct {
	mu     sync.Mutex
	links  map[int64]store.TelegramLink
	audits []store.AuditEntry
}

// ActiveTelegramLink, like the store, only finds approved links and pending
// requests.
func (f *fakeLinks) ActiveTelegramLink(_ context.Context, user int64, _ time.Time) (store.TelegramLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.links[user]
	if !ok || (l.Status != store.LinkApproved && l.Status != store.LinkPending) {
		return store.TelegramLink{}, store.ErrNotFound
	}
	return l, nil
}

func (f *fakeLinks) RecordAudit(_ context.Context, e store.AuditEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, e)
	return nil
}

func (f *fakeLinks) actions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range f.audits {
		out = append(out, a.Action)
	}
	return out
}

// Telegram users of the fake: 555 is linked to Lola (employee 7, active),
// 556 to employee 8 (unknown to fakeRepo: inactive), 557 only asked and
// 558 was unlinked.
func newFakeLinks() *fakeLinks {
	link := func(emp int64, status string) store.TelegramLink {
		return store.TelegramLink{EmployeeID: emp, Status: status, EmployeeName: "Lola"}
	}
	return &fakeLinks{links: map[int64]store.TelegramLink{
		555: link(7, store.LinkApproved),
		556: link(8, store.LinkApproved),
		557: link(7, store.LinkPending),
		558: link(7, store.LinkRevoked),
	}}
}

// telegramHash signs an answer the way Telegram does, independently of
// auth.VerifyTelegramLogin.
func telegramHash(bot string, ans map[string]any) string {
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(ans)) {
		if k != "hash" {
			lines = append(lines, k+"="+fmt.Sprint(ans[k]))
		}
	}
	key := sha256.Sum256([]byte(bot))
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(m.Sum(nil))
}

// signedAnswer is what the widget hands data-onauth for user at the time at.
func signedAnswer(user int64, at time.Time) map[string]any {
	ans := map[string]any{"id": user, "first_name": "Lola", "username": "lola_p", "auth_date": at.Unix()}
	ans["hash"] = telegramHash(testBotToken(), ans)
	return ans
}

func newTelegramEnv(t *testing.T, repo auth.Repo, links TelegramLinks, limit int) *authEnv {
	t.Helper()
	return newAuthEnv(t, true, repo, func(d *Deps) {
		d.LoginLimit = limit
		d.Telegram = TelegramLogin{BotToken: testBotToken(), BotUsername: testBotName, Links: links}
	})
}

func (e *authEnv) telegramLogin(body any, token string) *httptest.ResponseRecorder {
	e.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/telegram", bytes.NewReader(b))
	r.RemoteAddr = clientAddr
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.AddCookie(&http.Cookie{Name: e.cookie, Value: token})
	}
	return do(e.t, e.h, r)
}

func TestTelegramLoginCreatesEmployeeSession(t *testing.T) {
	links := newFakeLinks()
	env := newTelegramEnv(t, nil, links, 100)

	rec := env.telegramLogin(signedAnswer(555, env.clock.Now().Add(-time.Minute)), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	if me := decodeBody[meResponse](t, rec); me.Role != store.SubjectEmployee || me.ID != 7 || me.Name != "Lola" {
		t.Errorf("login body = %+v", me)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	sc := cookieOf(rec, sessionCookieHTTPS)
	if sc == nil || !sc.HttpOnly || !sc.Secure || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/" || sc.Domain != "" {
		t.Fatalf("session cookie = %+v", sc)
	}
	// The long employee lifetime keeps the PWA signed in.
	if left := sc.Expires.Sub(env.clock.Now()); left < auth.EmployeePolicy.Absolute-2*time.Second || left > auth.EmployeePolicy.Absolute {
		t.Errorf("session cookie expires in %v, want %v", left, auth.EmployeePolicy.Absolute)
	}
	id, _ := auth.TokenID(sc.Value)
	if xc := cookieOf(rec, xsrfCookie); xc == nil || xc.HttpOnly || xc.Value != auth.CSRFToken(testKey, id) {
		t.Errorf("XSRF cookie = %+v", xc)
	}
	sess, err := env.fake.SessionByID(context.Background(), id)
	if err != nil || sess.Subject != store.SubjectEmployee || sess.SubjectID != 7 {
		t.Errorf("stored session = %+v, %v", sess, err)
	}
	me := do(t, env.h, env.req(http.MethodGet, "/api/auth/me", sc.Value, false))
	if got := decodeBody[meResponse](t, me); me.Code != http.StatusOK || got.Role != store.SubjectEmployee || got.ID != 7 {
		t.Errorf("me = %d %s", me.Code, me.Body.String())
	}
	if got := links.actions(); !slices.Equal(got, []string{"employee.login"}) {
		t.Errorf("audit = %v", got)
	}
	if a := links.audits[0]; a.AdminID != nil || a.Target != "employee:7" {
		t.Errorf("audit entry = %+v", a)
	}
}

func TestTelegramLoginRejectsBadAnswers(t *testing.T) {
	links := newFakeLinks()
	env := newTelegramEnv(t, nil, links, 1000)
	now := env.clock.Now()

	cases := map[string]func() map[string]any{
		"altered field": func() map[string]any {
			a := signedAnswer(555, now)
			a["first_name"] = "Ana"
			return a
		},
		"other user id": func() map[string]any {
			a := signedAnswer(999, now)
			a["id"] = 555
			return a
		},
		"missing hash": func() map[string]any {
			a := signedAnswer(555, now)
			delete(a, "hash")
			return a
		},
		"signed by another bot": func() map[string]any {
			a := signedAnswer(555, now)
			a["hash"] = telegramHash(testBotToken()+"x", a)
			return a
		},
		"auth_date older than a day": func() map[string]any { return signedAnswer(555, now.Add(-25*time.Hour)) },
		"auth_date in the future":    func() map[string]any { return signedAnswer(555, now.Add(time.Hour)) },
	}
	for name, answer := range cases {
		rec := env.telegramLogin(answer(), "")
		if rec.Code != http.StatusUnauthorized || decodeBody[errorBody](t, rec).Error != msgTelegramFailed {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if cookieOf(rec, sessionCookieHTTPS) != nil {
			t.Errorf("%s: a session cookie was set", name)
		}
	}

	bodies := map[string]string{
		"not an object":   `[1,2]`,
		"empty":           `{}`,
		"nested":          `{"id":{"a":1},"hash":"00"}`,
		"boolean":         `{"id":555,"admin":true}`,
		"decimal number":  `{"id":555.5}`,
		"trailing data":   `{"id":555}{}`,
		"too many fields": `{` + manyFields(20) + `}`,
	}
	for name, body := range bodies {
		r := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/telegram", strings.NewReader(body))
		r.RemoteAddr = clientAddr
		if rec := do(t, env.h, r); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	big := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/telegram",
		strings.NewReader(`{"first_name":"`+strings.Repeat("a", 8<<10)+`"}`))
	big.RemoteAddr = clientAddr
	if rec := do(t, env.h, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big body: %d", rec.Code)
	}

	if env.fake.sessionCount() != 0 || len(links.actions()) != 0 {
		t.Errorf("sessions %d, audit %v after rejected answers", env.fake.sessionCount(), links.actions())
	}
}

// manyFields is n distinct string fields of a JSON object, without braces.
func manyFields(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf(`"f%d":"x"`, i)
	}
	return strings.Join(parts, ",")
}

func TestTelegramLoginNeedsAnApprovedLink(t *testing.T) {
	links := newFakeLinks()
	env := newTelegramEnv(t, nil, links, 1000)
	cases := map[string]int64{"never linked": 600, "inactive employee": 556, "pending request": 557, "revoked link": 558}
	for name, user := range cases {
		rec := env.telegramLogin(signedAnswer(user, env.clock.Now()), "")
		if rec.Code != http.StatusForbidden || !strings.Contains(decodeBody[errorBody](t, rec).Error, "/vincular") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if cookieOf(rec, sessionCookieHTTPS) != nil {
			t.Errorf("%s: a session cookie was set", name)
		}
	}
	if env.fake.sessionCount() != 0 {
		t.Errorf("%d sessions created without an approved link", env.fake.sessionCount())
	}
	if got := links.actions(); len(got) != len(cases) || slices.ContainsFunc(got, func(a string) bool { return a != "employee.login_denied" }) {
		t.Errorf("audit = %v", got)
	}
}

func TestTelegramLoginRotatesSession(t *testing.T) {
	env := newTelegramEnv(t, nil, newFakeLinks(), 100)
	old := env.login()
	rec := env.telegramLogin(signedAnswer(555, env.clock.Now()), old)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	if got := env.status(http.MethodGet, "/api/auth/me", old, false); got != http.StatusUnauthorized {
		t.Errorf("previous session after Telegram login = %d, want 401", got)
	}
	if n := env.fake.sessionCount(); n != 1 {
		t.Errorf("%d sessions, want only the new one", n)
	}
}

func TestTelegramLoginRateLimit(t *testing.T) {
	env := newTelegramEnv(t, nil, newFakeLinks(), 2)
	// By account: the same verified Telegram user from different IPs.
	for i := range 3 {
		b, _ := json.Marshal(signedAnswer(555, env.clock.Now()))
		r := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/telegram", bytes.NewReader(b))
		r.RemoteAddr = fmt.Sprintf("198.51.100.%d:1000", i+1)
		rec := do(t, env.h, r)
		want := http.StatusOK
		if i == 2 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Errorf("attempt %d by account = %d, want %d", i+1, rec.Code, want)
		}
	}
	// By IP: bad answers from one address.
	for i := range 3 {
		rec := env.telegramLogin(map[string]any{"id": 1, "hash": "00"}, "")
		want := http.StatusUnauthorized
		if i == 2 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want || (want == http.StatusTooManyRequests && rec.Header().Get("Retry-After") == "") {
			t.Errorf("attempt %d by IP = %d (Retry-After %q), want %d", i+1, rec.Code, rec.Header().Get("Retry-After"), want)
		}
	}
}

func TestTelegramConfigEndpoint(t *testing.T) {
	env := newTelegramEnv(t, nil, newFakeLinks(), 100)
	rec := do(t, env.h, env.req(http.MethodGet, "/api/auth/telegram", "", false))
	if cfg := decodeBody[telegramConfigResponse](t, rec); rec.Code != http.StatusOK || cfg.BotUsername != testBotName || cfg.BotID != 4242 {
		t.Errorf("config = %d %s", rec.Code, rec.Body.String())
	}
	_, tail, _ := strings.Cut(testBotToken(), ":")
	if strings.Contains(rec.Body.String(), tail) {
		t.Error("the secret part of the bot token reached the browser")
	}
	for token, want := range map[string]int64{"": 0, "abc": 0, "x:y": 0, "-5:y": 0, "77:y": 77} {
		if got := botID(token); got != want {
			t.Errorf("botID(%q) = %d, want %d", token, got, want)
		}
	}

	// Without a bot the button is hidden and nobody can sign in.
	off := newAuthEnv(t, true, nil, func(d *Deps) { d.Telegram = TelegramLogin{BotUsername: testBotName} })
	rec = do(t, off.h, off.req(http.MethodGet, "/api/auth/telegram", "", false))
	if decodeBody[telegramConfigResponse](t, rec).BotUsername != "" {
		t.Errorf("config without a bot = %s", rec.Body.String())
	}
	if rec := off.telegramLogin(signedAnswer(555, off.clock.Now()), ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("login without a bot = %d", rec.Code)
	}
}

// TestCSPAllowsOnlyTheTelegramWidget checks the policy of the SPA and the
// API: the only third-party origins are telegram-widget.js (script-src, plus
// connect-src for the service worker's fetch) and the oauth.telegram.org
// popup's fallback request (connect-src), exact and over HTTPS; no frames, no
// unsafe-eval, nothing unsafe.
func TestCSPAllowsOnlyTheTelegramWidget(t *testing.T) {
	h := uiRouter(testFS())
	for _, path := range []string{"/", "/entrar", "/api/health"} {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, path, nil))
		directives := cspDirectives(rec.Header().Get("Content-Security-Policy"))
		script := directives["script-src"]
		if len(script) != 4 || script[0] != "'self'" || !strings.HasPrefix(script[1], "'nonce-") || script[2] != "https://telegram.org" || script[3] != "https://bauval.org" {
			t.Errorf("%s: script-src = %v", path, script)
		}
		if frame := directives["frame-src"]; !slices.Equal(frame, []string{"https://bauval.org"}) {
			t.Errorf("%s: frame-src = %v", path, frame)
		}
		if conn := directives["connect-src"]; !slices.Equal(conn, []string{"'self'", "https://oauth.telegram.org", "https://telegram.org", "https://bauval.org"}) {
			t.Errorf("%s: connect-src = %v", path, conn)
		}
		if fa := directives["frame-ancestors"]; !slices.Equal(fa, []string{"'none'"}) {
			t.Errorf("%s: frame-ancestors = %v", path, fa)
		}
		for name, values := range directives {
			for _, v := range values {
				third := strings.Contains(v, ":") && !strings.HasPrefix(v, "'") && v != "data:" && v != "blob:"
				if strings.Contains(v, "*") || strings.Contains(v, "unsafe") || v == "https:" || v == "http:" {
					t.Errorf("%s: %s allows %q", path, name, v)
				}
				if third && !(name == "script-src" && (v == "https://telegram.org" || v == "https://bauval.org")) &&
					!(name == "connect-src" && (v == "https://oauth.telegram.org" || v == "https://telegram.org" || v == "https://bauval.org")) &&
					!(name == "frame-src" && v == "https://bauval.org") {
					t.Errorf("%s: %s allows the third party %q", path, name, v)
				}
			}
		}
		if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin-allow-popups" {
			t.Errorf("%s: COOP = %q", path, got)
		}
	}
}

// TestTelegramLoginWithDatabase runs the sign-in against Postgres: only
// while the link is approved, with the session and the audit stored.
func TestTelegramLoginWithDatabase(t *testing.T) {
	pool := storetest.Pool(t)
	st := store.New(pool)
	env := newTelegramEnv(t, st, st, 100)
	ctx := context.Background()

	zones, err := st.Zones(ctx)
	if err != nil || len(zones) == 0 {
		t.Fatalf("zones: %v %v", zones, err)
	}
	emp, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zones[0].ID, DisplayName: "Lola", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	const user = 777001
	if rec := env.telegramLogin(signedAnswer(user, env.clock.Now()), ""); rec.Code != http.StatusForbidden {
		t.Errorf("before linking = %d", rec.Code)
	}
	now := env.clock.Now()
	l, err := st.RequestTelegramLink(ctx, store.TelegramLink{
		EmployeeID: emp.ID, TelegramUserID: user, ChatID: user, RequestedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := env.telegramLogin(signedAnswer(user, env.clock.Now()), ""); rec.Code != http.StatusForbidden {
		t.Errorf("pending = %d", rec.Code)
	}
	if _, err := st.DecideTelegramLink(ctx, l.ID, env.admin.ID, true, "web", now); err != nil {
		t.Fatal(err)
	}

	rec := env.telegramLogin(signedAnswer(user, env.clock.Now()), "")
	if rec.Code != http.StatusOK || decodeBody[meResponse](t, rec).ID != emp.ID {
		t.Fatalf("approved = %d %s", rec.Code, rec.Body.String())
	}
	tok := cookieOf(rec, sessionCookieHTTPS).Value
	id, _ := auth.TokenID(tok)
	var subject string
	var subjectID int64
	if err := pool.QueryRow(ctx, "SELECT subject, subject_id FROM sessions WHERE id = $1", id).Scan(&subject, &subjectID); err != nil ||
		subject != store.SubjectEmployee || subjectID != emp.ID {
		t.Errorf("stored session = %s %d, %v", subject, subjectID, err)
	}
	if got := env.status(http.MethodGet, "/api/me/schedule", tok, false); got == http.StatusUnauthorized || got == http.StatusForbidden {
		t.Errorf("employee route with the new session = %d", got)
	}
	var audited int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_log WHERE action = 'employee.login' AND target = $1",
		employeeTarget(emp.ID)).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("audit rows = %d, %v", audited, err)
	}

	if _, err := st.RevokeTelegramLink(ctx, user, env.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if rec := env.telegramLogin(signedAnswer(user, env.clock.Now()), ""); rec.Code != http.StatusForbidden {
		t.Errorf("after revoking = %d", rec.Code)
	}
}
