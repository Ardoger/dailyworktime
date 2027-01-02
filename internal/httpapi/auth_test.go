package httpapi

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

// fakeRepo is an in-memory auth.Repo.
type fakeRepo struct {
	mu       sync.Mutex
	admins   map[int64]store.Admin
	sessions map[string]store.Session
	nextID   int64
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{admins: map[int64]store.Admin{}, sessions: map[string]store.Session{}}
}

func (f *fakeRepo) CreateAdmin(_ context.Context, email, hash string) (store.Admin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.admins {
		if a.Email == email {
			return store.Admin{}, store.ErrDuplicate
		}
	}
	f.nextID++
	a := store.Admin{ID: f.nextID, Email: email, PasswordHash: hash, CreatedAt: time.Now()}
	f.admins[a.ID] = a
	return a, nil
}

func (f *fakeRepo) AdminByEmail(_ context.Context, email string) (store.Admin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.admins {
		if a.Email == email {
			return a, nil
		}
	}
	return store.Admin{}, store.ErrNotFound
}

func (f *fakeRepo) AdminByID(_ context.Context, id int64) (store.Admin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a, ok := f.admins[id]; ok {
		return a, nil
	}
	return store.Admin{}, store.ErrNotFound
}

// Employee knows one active employee, id 7.
func (f *fakeRepo) Employee(_ context.Context, id int64) (store.Employee, error) {
	if id == 7 {
		return store.Employee{ID: 7, DisplayName: "Lola", Active: true}, nil
	}
	return store.Employee{}, store.ErrNotFound
}

func (f *fakeRepo) SetAdminPassword(_ context.Context, id int64, hash string, revoke bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.admins[id]
	if !ok {
		return store.ErrNotFound
	}
	a.PasswordHash = hash
	f.admins[id] = a
	if revoke {
		for k, s := range f.sessions {
			if s.Subject == store.SubjectAdmin && s.SubjectID == id {
				delete(f.sessions, k)
			}
		}
	}
	return nil
}

func (f *fakeRepo) CreateSession(_ context.Context, s store.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[hex.EncodeToString(s.ID)] = s
	return nil
}

func (f *fakeRepo) SessionByID(_ context.Context, id []byte) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[hex.EncodeToString(id)]; ok {
		return s, nil
	}
	return store.Session{}, store.ErrNotFound
}

func (f *fakeRepo) TouchSession(_ context.Context, id []byte, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[hex.EncodeToString(id)]; ok {
		s.LastSeenAt = at
		f.sessions[hex.EncodeToString(id)] = s
	}
	return nil
}

func (f *fakeRepo) DeleteSession(_ context.Context, id []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, hex.EncodeToString(id))
	return nil
}

func (f *fakeRepo) DeleteExpiredSessions(_ context.Context, now time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for k, s := range f.sessions {
		if !now.Before(s.ExpiresAt) {
			delete(f.sessions, k)
			n++
		}
	}
	return n, nil
}

func (f *fakeRepo) sessionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

var testKey = []byte("test-session-secret-0123456789abcdef")

const (
	adminEmail  = "ana@example.org"
	adminPhrase = "una clave muy larga 42"
	clientAddr  = "203.0.113.7:4321"
)

type authEnv struct {
	t      *testing.T
	h      http.Handler
	svc    *auth.Service
	repo   auth.Repo
	fake   *fakeRepo
	clock  *fakeClock
	admin  store.Admin
	cookie string
}

// newAuthEnv builds a router over repo (a fresh fakeRepo when nil) with one
// admin. mod may change the dependencies before the router is built.
func newAuthEnv(t *testing.T, https bool, repo auth.Repo, mod func(*Deps)) *authEnv {
	t.Helper()
	env := &authEnv{t: t, clock: &fakeClock{t: time.Now()}, repo: repo, cookie: sessionCookieHTTP}
	if repo == nil {
		env.fake = newFakeRepo()
		env.repo = env.fake
	}
	if https {
		env.cookie = sessionCookieHTTPS
	}
	env.svc = auth.New(env.repo, auth.WithClock(env.clock.Now))
	var err error
	if env.admin, err = env.svc.CreateAdmin(context.Background(), adminEmail, adminPhrase); err != nil {
		t.Fatal(err)
	}
	d := Deps{Logger: quietLogger, DB: fakePinger{}, HTTPS: https, Auth: env.svc, CSRFKey: testKey,
		Now: env.clock.Now, APILimit: 1 << 20}
	if mod != nil {
		mod(&d)
	}
	env.h = NewRouter(d)
	return env
}

func (e *authEnv) loginFrom(remote, email, password string) *httptest.ResponseRecorder {
	e.t.Helper()
	body, _ := json.Marshal(loginRequest{Email: email, Password: password})
	req := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/login", bytes.NewReader(body))
	req.RemoteAddr = remote
	return do(e.t, e.h, req)
}

// login signs the admin in and returns the session token.
func (e *authEnv) login() string {
	e.t.Helper()
	rec := e.loginFrom(clientAddr, adminEmail, adminPhrase)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	c := cookieOf(rec, e.cookie)
	if c == nil {
		e.t.Fatalf("login set no %s cookie", e.cookie)
	}
	return c.Value
}

// req builds a request carrying the session token; withXSRF adds the
// XSRF-TOKEN cookie and the matching header.
func (e *authEnv) req(method, path, token string, withXSRF bool) *http.Request {
	r := httptest.NewRequest(method, "http://dwt.example"+path, nil)
	r.RemoteAddr = clientAddr
	if token != "" {
		r.AddCookie(&http.Cookie{Name: e.cookie, Value: token})
		if withXSRF {
			id, _ := auth.TokenID(token)
			x := auth.CSRFToken(testKey, id)
			r.AddCookie(&http.Cookie{Name: xsrfCookie, Value: x})
			r.Header.Set(xsrfHeader, x)
		}
	}
	return r
}

func (e *authEnv) status(method, path, token string, withXSRF bool) int {
	return do(e.t, e.h, e.req(method, path, token, withXSRF)).Code
}

func cookieOf(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestLoginSetsSecureCookies(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	rec := env.loginFrom(clientAddr, "  ANA@example.org ", adminPhrase)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	if me := decodeBody[meResponse](t, rec); me.Role != "admin" || me.Email != adminEmail || me.ID != env.admin.ID {
		t.Errorf("login body = %+v", me)
	}
	if strings.Contains(rec.Body.String(), adminPhrase) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("login response: %s, Cache-Control %q", rec.Body.String(), rec.Header().Get("Cache-Control"))
	}

	sc := cookieOf(rec, "__Host-dwt_session")
	if sc == nil {
		t.Fatalf("no __Host-dwt_session cookie in %v", rec.Header().Values("Set-Cookie"))
	}
	if !sc.HttpOnly || !sc.Secure || sc.SameSite != http.SameSiteLaxMode || sc.Path != "/" || sc.Domain != "" || len(sc.Value) != 43 {
		t.Errorf("session cookie = %+v", sc)
	}
	if left := sc.Expires.Sub(env.clock.Now()); left < 12*time.Hour-2*time.Second || left > 12*time.Hour {
		t.Errorf("session cookie expires in %v, want 12h", left)
	}
	id, ok := auth.TokenID(sc.Value)
	xc := cookieOf(rec, xsrfCookie)
	if !ok || xc == nil || xc.HttpOnly || !xc.Secure || xc.Path != "/" || xc.Value != auth.CSRFToken(testKey, id) {
		t.Errorf("XSRF cookie = %+v", xc)
	}

	// Only the SHA-256 of the token is stored.
	if _, err := env.fake.SessionByID(context.Background(), id); err != nil || env.fake.sessionCount() != 1 {
		t.Errorf("stored session: %v (count %d)", err, env.fake.sessionCount())
	}
	if _, err := env.fake.SessionByID(context.Background(), []byte(sc.Value)); err == nil {
		t.Error("the raw token is a session ID")
	}

	me := do(t, env.h, env.req(http.MethodGet, "/api/auth/me", sc.Value, false))
	if me.Code != http.StatusOK || decodeBody[meResponse](t, me).Email != adminEmail {
		t.Errorf("me = %d %s", me.Code, me.Body.String())
	}
	if do(t, env.h, env.req(http.MethodGet, "/api/auth/me", "", false)).Code != http.StatusUnauthorized {
		t.Error("me without session is not 401")
	}
}

func TestDevCookieOverPlainHTTP(t *testing.T) {
	env := newAuthEnv(t, false, nil, nil)
	rec := env.loginFrom(clientAddr, adminEmail, adminPhrase)
	sc := cookieOf(rec, "dwt_session")
	if rec.Code != http.StatusOK || sc == nil || sc.Secure || !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode {
		t.Fatalf("login = %d, cookie %+v", rec.Code, sc)
	}
	if cookieOf(rec, "__Host-dwt_session") != nil {
		t.Error("__Host- cookie over plain HTTP")
	}
}

func TestLoginFailuresLookAlike(t *testing.T) {
	env := newAuthEnv(t, true, nil, func(d *Deps) { d.LoginLimit = 1000 })
	cases := map[string][2]string{
		"wrong password": {adminEmail, "otra clave muy larga 1"},
		"unknown user":   {"nadie@example.org", adminPhrase},
		"bad email":      {"' OR 1=1 --", adminPhrase},
		"empty password": {adminEmail, ""},
	}
	var bodies []string
	took := map[string]time.Duration{}
	for name, c := range cases {
		best := time.Hour
		for range 3 {
			start := time.Now()
			rec := env.loginFrom(clientAddr, c[0], c[1])
			best = min(best, time.Since(start))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: status %d", name, rec.Code)
			}
			if body := decodeBody[errorBody](t, rec); body.Error != "Credenciales inválidas" {
				t.Errorf("%s: body %s", name, rec.Body.String())
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Errorf("%s: set cookies %v", name, rec.Result().Cookies())
			}
			bodies = append(bodies, rec.Body.String())
		}
		took[name] = best
	}
	for _, b := range bodies {
		if b != bodies[0] {
			t.Errorf("bodies differ: %q vs %q", b, bodies[0])
		}
	}
	// Every failure pays an argon2id verification: none is much faster.
	for name, d := range took {
		if d < took["wrong password"]/4 {
			t.Errorf("%s took %v, wrong password %v: the hash work was skipped", name, d, took["wrong password"])
		}
	}
	if env.fake.sessionCount() != 0 {
		t.Error("a failed login created a session")
	}
}

func TestSessionIdleTimeout(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	tok := env.login()
	for range 3 {
		env.clock.Advance(2*time.Hour - time.Minute)
		if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusOK {
			t.Fatalf("active session = %d", got)
		}
	}
	env.clock.Advance(2 * time.Hour)
	rec := do(t, env.h, env.req(http.MethodGet, "/api/auth/me", tok, false))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("idle session = %d, want 401", rec.Code)
	}
	if c := cookieOf(rec, env.cookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("idle session cookie not cleared: %+v", c)
	}
	if env.fake.sessionCount() != 0 {
		t.Error("idle session left in the store")
	}
}

func TestSessionAbsoluteTimeout(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	tok := env.login()
	elapsed := time.Duration(0)
	for elapsed+90*time.Minute < 12*time.Hour {
		env.clock.Advance(90 * time.Minute)
		elapsed += 90 * time.Minute
		if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusOK {
			t.Fatalf("after %v: %d", elapsed, got)
		}
	}
	env.clock.Advance(12*time.Hour - elapsed)
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusUnauthorized {
		t.Errorf("after 12h: %d, want 401", got)
	}
}

func TestLogoutEndsSessionOnServer(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	tok := env.login()
	rec := do(t, env.h, env.req(http.MethodPost, "/api/auth/logout", tok, true))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", rec.Code, rec.Body.String())
	}
	for _, name := range []string{env.cookie, xsrfCookie} {
		if c := cookieOf(rec, name); c == nil || c.MaxAge >= 0 || c.Value != "" {
			t.Errorf("logout did not clear %s: %+v", name, c)
		}
	}
	if env.fake.sessionCount() != 0 {
		t.Error("session still stored after logout")
	}
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusUnauthorized {
		t.Errorf("token after logout = %d, want 401", got)
	}
	if got := env.status(http.MethodGet, "/api/admin/x", tok, false); got != http.StatusUnauthorized {
		t.Errorf("admin route after logout = %d, want 401", got)
	}
	// Logging out without a session is harmless.
	if got := env.status(http.MethodPost, "/api/auth/logout", "", false); got != http.StatusNoContent {
		t.Errorf("anonymous logout = %d", got)
	}
}

func TestTamperedTokenIsRejected(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	tok := env.login()
	b := []byte(tok)
	if b[10] == 'A' {
		b[10] = 'B'
	} else {
		b[10] = 'A'
	}
	forged, _ := auth.TokenID(tok)
	for name, bad := range map[string]string{
		"altered":       string(b),
		"truncated":     tok[:42],
		"garbage":       "not-a-token",
		"hash as token": hex.EncodeToString(forged),
	} {
		if got := env.status(http.MethodGet, "/api/auth/me", bad, false); got != http.StatusUnauthorized {
			t.Errorf("%s token = %d, want 401", name, got)
		}
	}
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusOK {
		t.Errorf("original token = %d", got)
	}
}

func TestLoginRotatesSession(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	first := env.login()
	body, _ := json.Marshal(loginRequest{Email: adminEmail, Password: adminPhrase})
	req := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/login", bytes.NewReader(body))
	req.RemoteAddr = clientAddr
	req.AddCookie(&http.Cookie{Name: env.cookie, Value: first})
	rec := do(t, env.h, req)
	second := cookieOf(rec, env.cookie)
	if rec.Code != http.StatusOK || second == nil || second.Value == first {
		t.Fatalf("second login = %d, cookie %+v", rec.Code, second)
	}
	if got := env.status(http.MethodGet, "/api/auth/me", first, false); got != http.StatusUnauthorized {
		t.Errorf("old token = %d, want 401", got)
	}
	if got := env.status(http.MethodGet, "/api/auth/me", second.Value, false); got != http.StatusOK {
		t.Errorf("new token = %d", got)
	}
	if env.fake.sessionCount() != 1 {
		t.Errorf("sessions = %d, want 1", env.fake.sessionCount())
	}
}

func TestCSRFLayers(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	tok := env.login()
	other := env.login()
	id, _ := auth.TokenID(tok)
	otherID, _ := auth.TokenID(other)
	good := auth.CSRFToken(testKey, id)

	for name, tc := range map[string]struct {
		header, cookie, origin, fetchSite string
	}{
		"no header":           {"", good, "", ""},
		"no cookie":           {good, "", "", ""},
		"other session token": {auth.CSRFToken(testKey, otherID), auth.CSRFToken(testKey, otherID), "", ""},
		"forged":              {"AAAA", "AAAA", "", ""},
		"foreign origin":      {good, good, "https://evil.example", ""},
		"cross-site fetch":    {good, good, "", "cross-site"},
	} {
		for _, path := range []string{"/api/auth/logout", "/api/admin/rules"} {
			r := env.req(http.MethodPost, path, tok, false)
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: xsrfCookie, Value: tc.cookie})
			}
			if tc.header != "" {
				r.Header.Set(xsrfHeader, tc.header)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.fetchSite != "" {
				r.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			if got := do(t, env.h, r).Code; got != http.StatusForbidden {
				t.Errorf("%s POST %s = %d, want 403", name, path, got)
			}
		}
	}
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusOK {
		t.Fatalf("session lost after rejected requests: %d", got)
	}
	// A same-origin request with the token passes (404: no such admin route yet).
	r := env.req(http.MethodPost, "/api/admin/rules", tok, true)
	r.Header.Set("Origin", "http://dwt.example")
	if got := do(t, env.h, r).Code; got != http.StatusNotFound {
		t.Errorf("valid CSRF admin POST = %d, want 404", got)
	}
	if got := env.status(http.MethodPost, "/api/auth/logout", tok, true); got != http.StatusNoContent {
		t.Errorf("valid CSRF logout = %d", got)
	}
}

func TestXSRFCookieIsReissued(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	tok := env.login()
	rec := do(t, env.h, env.req(http.MethodGet, "/api/auth/me", tok, false))
	id, _ := auth.TokenID(tok)
	if c := cookieOf(rec, xsrfCookie); c == nil || c.Value != auth.CSRFToken(testKey, id) {
		t.Errorf("XSRF cookie not reissued: %+v", c)
	}
	rec = do(t, env.h, env.req(http.MethodGet, "/api/auth/me", tok, true))
	if c := cookieOf(rec, xsrfCookie); c != nil {
		t.Errorf("XSRF cookie resent although present: %+v", c)
	}
}

func TestLoginRateLimit(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	for i := range DefaultLoginLimit {
		if rec := env.loginFrom(clientAddr, adminEmail, "clave equivocada 1"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, rec.Code)
		}
	}
	rec := env.loginFrom(clientAddr, adminEmail, adminPhrase)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt = %d, want 429", rec.Code)
	}
	if secs, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || secs < 1 || secs > 60 {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	if cookieOf(rec, env.cookie) != nil {
		t.Error("a limited login set a session")
	}

	// The same account from another IP is limited too; another account is not.
	if got := env.loginFrom("198.51.100.20:1", adminEmail, adminPhrase).Code; got != http.StatusTooManyRequests {
		t.Errorf("same account, other IP = %d, want 429", got)
	}
	if got := env.loginFrom("198.51.100.20:1", "otra@example.org", "clave equivocada 1").Code; got != http.StatusUnauthorized {
		t.Errorf("other account, other IP = %d, want 401", got)
	}

	env.clock.Advance(61 * time.Second)
	if got := env.loginFrom(clientAddr, adminEmail, adminPhrase).Code; got != http.StatusOK {
		t.Errorf("after the window = %d, want 200", got)
	}
}

func TestLoginLimitIgnoresSpoofedForwardedFor(t *testing.T) {
	env := newAuthEnv(t, true, nil, func(d *Deps) {
		d.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	})
	for i := range DefaultLoginLimit + 1 {
		body, _ := json.Marshal(loginRequest{Email: fmt.Sprintf("u%d@example.org", i), Password: "clave equivocada 1"})
		req := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/login", bytes.NewReader(body))
		req.RemoteAddr = clientAddr // not a trusted proxy
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i+1))
		got := do(t, env.h, req).Code
		want := http.StatusUnauthorized
		if i == DefaultLoginLimit {
			want = http.StatusTooManyRequests
		}
		if got != want {
			t.Errorf("attempt %d = %d, want %d", i+1, got, want)
		}
	}
}

func TestAPIRateLimit(t *testing.T) {
	env := newAuthEnv(t, true, nil, func(d *Deps) { d.APILimit = 0 })
	for i := range DefaultAPILimit {
		if got := env.status(http.MethodGet, "/api/health", "", false); got != http.StatusOK {
			t.Fatalf("request %d = %d", i+1, got)
		}
	}
	rec := do(t, env.h, env.req(http.MethodGet, "/api/health", "", false))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("request 61 = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	other := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	other.RemoteAddr = "198.51.100.20:1"
	if got := do(t, env.h, other).Code; got != http.StatusOK {
		t.Errorf("other IP = %d", got)
	}
}

func TestClientIP(t *testing.T) {
	proxy := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	for name, tc := range map[string]struct {
		remote, xff string
		trusted     []netip.Prefix
		want        string
	}{
		"no proxy configured":  {"203.0.113.7:1", "1.2.3.4", nil, "203.0.113.7"},
		"untrusted sender":     {"203.0.113.7:1", "1.2.3.4", proxy, "203.0.113.7"},
		"trusted proxy":        {"10.0.0.2:1", "198.51.100.9", proxy, "198.51.100.9"},
		"spoofed left entry":   {"10.0.0.2:1", "1.2.3.4, 198.51.100.9", proxy, "198.51.100.9"},
		"two trusted hops":     {"10.0.0.2:1", "198.51.100.9, 10.0.0.3", proxy, "198.51.100.9"},
		"proxy without header": {"10.0.0.2:1", "", proxy, "10.0.0.2"},
		"garbage header":       {"10.0.0.2:1", "garbage", proxy, "10.0.0.2"},
		"ipv6 proxy":           {"[fd00::1]:1", "2001:db8::5", proxy, "2001:db8::5"},
		"ipv4-mapped remote":   {"[::ffff:10.0.0.2]:1", "198.51.100.9", proxy, "198.51.100.9"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := clientIP(r, tc.trusted); got != tc.want {
			t.Errorf("%s: clientIP = %q, want %q", name, got, tc.want)
		}
	}
}

func TestRoleOfEachSession(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	emp, _, err := env.svc.CreateSession(context.Background(), store.SubjectEmployee, 7)
	if err != nil {
		t.Fatal(err)
	}
	rec := do(t, env.h, env.req(http.MethodGet, "/api/auth/me", emp, false))
	if me := decodeBody[meResponse](t, rec); rec.Code != http.StatusOK || me.Role != "employee" || me.ID != 7 || me.Name != "Lola" {
		t.Errorf("employee me = %d %s", rec.Code, rec.Body.String())
	}
	if got := env.status(http.MethodGet, "/api/admin/x", emp, false); got != http.StatusForbidden {
		t.Errorf("employee on admin = %d, want 403", got)
	}
	if got := env.status(http.MethodGet, "/api/me/schedule", env.login(), false); got != http.StatusForbidden {
		t.Errorf("admin on me = %d, want 403", got)
	}
}

var routeParam = regexp.MustCompile(`\{[^}]+\}`)

// TestEveryRouteEnforcesItsRole walks every route the router registers:
// /api/admin and /api/me answer 401 without a session and 403 with a session
// of the other role, /api/skus lets both roles in; public routes are an
// explicit list.
func TestEveryRouteEnforcesItsRole(t *testing.T) {
	env := newAuthEnv(t, true, nil, func(d *Deps) { d.Recovery = auth.NewRecovery(auth.RecoveryConfig{}) })
	adminTok := env.login()
	empTok, _, err := env.svc.CreateSession(context.Background(), store.SubjectEmployee, 7)
	if err != nil {
		t.Fatal(err)
	}
	public := []string{"GET /api/health", "POST /api/auth/login", "POST /api/auth/logout", "GET /api/auth/me",
		"GET /api/auth/telegram", "POST /api/auth/telegram", "POST /api/auth/recover", "POST /api/auth/reset", "GET /ad-banner.html"}

	type route struct{ method, pattern string }
	var routes []route
	mux, ok := env.h.(chi.Routes)
	if !ok {
		t.Fatal("router is not a chi.Routes")
	}
	err = chi.Walk(mux, func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes = append(routes, route{method, pattern})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var admin, me, skus int
	for _, rt := range routes {
		path := strings.ReplaceAll(routeParam.ReplaceAllString(rt.pattern, "1"), "*", "x/y")
		method := rt.method
		if method == http.MethodConnect {
			continue // its target is host:port, never a path: it cannot reach these routes
		}
		var wrong string
		switch {
		case strings.HasPrefix(path, "/api/admin"):
			admin++
			wrong = empTok
		case strings.HasPrefix(path, "/api/me"):
			me++
			wrong = adminTok
		case strings.HasPrefix(path, "/api/skus"):
			skus++
			if got := env.status(method, path, "", false); got != http.StatusUnauthorized {
				t.Errorf("%s %s without session = %d, want 401", method, path, got)
			}
			for _, tok := range []string{empTok, adminTok} {
				if got := env.status(method, path, tok, true); got == http.StatusUnauthorized || got == http.StatusForbidden {
					t.Errorf("%s %s with a session = %d, want it allowed", method, path, got)
				}
			}
			continue
		default:
			if !slices.Contains(public, rt.method+" "+rt.pattern) {
				t.Errorf("route %s %s is outside /api/admin, /api/me and /api/skus and not in the public list", rt.method, rt.pattern)
			}
			continue
		}
		if got := env.status(method, path, "", false); got != http.StatusUnauthorized {
			t.Errorf("%s %s without session = %d, want 401", method, path, got)
		}
		if got := env.status(method, path, wrong, true); got != http.StatusForbidden {
			t.Errorf("%s %s with the wrong role = %d, want 403", method, path, got)
		}
	}
	if admin == 0 || me == 0 || skus == 0 {
		t.Errorf("walked %d admin, %d me and %d skus routes; want some of each (routes: %v)", admin, me, skus, routes)
	}
}

// TestAuthWithDatabase runs the login flow against Postgres.
func TestAuthWithDatabase(t *testing.T) {
	pool := storetest.Pool(t)
	st := store.New(pool)
	env := newAuthEnv(t, true, st, func(d *Deps) { d.LoginLimit = 100 })
	ctx := context.Background()

	second, err := env.svc.CreateAdmin(ctx, "beto@example.org", adminPhrase)
	if err != nil {
		t.Fatal(err)
	}
	if second.PasswordHash == env.admin.PasswordHash || !strings.HasPrefix(second.PasswordHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("same password, hashes %q and %q", env.admin.PasswordHash, second.PasswordHash)
	}

	if got := env.loginFrom(clientAddr, "' OR 1=1 --", "' OR 1=1 --").Code; got != http.StatusUnauthorized {
		t.Errorf("injection login = %d", got)
	}
	tok := env.login()
	var stored int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE id = $1", []byte(tok)).Scan(&stored); err != nil || stored != 0 {
		t.Errorf("raw token stored as id: %d, %v", stored, err)
	}
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusOK {
		t.Errorf("me = %d", got)
	}
	env.clock.Advance(2 * time.Hour)
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusUnauthorized {
		t.Errorf("idle me = %d", got)
	}

	tok = env.login()
	if got := env.status(http.MethodPost, "/api/auth/logout", tok, true); got != http.StatusNoContent {
		t.Errorf("logout = %d", got)
	}
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusUnauthorized {
		t.Errorf("me after logout = %d", got)
	}

	// A password reset closes the admin's sessions.
	tok = env.login()
	if _, err := env.svc.ResetAdminPassword(ctx, adminEmail, "nueva clave bastante larga"); err != nil {
		t.Fatal(err)
	}
	if got := env.status(http.MethodGet, "/api/auth/me", tok, false); got != http.StatusUnauthorized {
		t.Errorf("me after reset = %d", got)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&n); err != nil || n != 0 {
		t.Errorf("sessions left = %d, %v", n, err)
	}
}

func TestLoginRehashesOldParameters(t *testing.T) {
	repo := newFakeRepo()
	old := auth.NewHasher(auth.Params{Memory: 8 * 1024, Time: 1, Threads: 1})
	h, _ := old.Hash(adminPhrase)
	a, _ := repo.CreateAdmin(context.Background(), "viejo@example.org", h)
	svc := auth.New(repo)
	if _, _, _, err := svc.Login(context.Background(), "viejo@example.org", adminPhrase); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.AdminByID(context.Background(), a.ID)
	if got.PasswordHash == h || !strings.HasPrefix(got.PasswordHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash after login = %q", got.PasswordHash)
	}
	if _, _, _, err := svc.Login(context.Background(), "viejo@example.org", adminPhrase); err != nil {
		t.Errorf("login after rehash: %v", err)
	}
}
