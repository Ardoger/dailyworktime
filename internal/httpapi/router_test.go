package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/store"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func do(t *testing.T, h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("response %q is not JSON: %v", rec.Body.String(), err)
	}
	return v
}

func TestHealth(t *testing.T) {
	for name, tc := range map[string]struct {
		db       Pinger
		status   int
		database string
	}{
		"no database":   {nil, http.StatusServiceUnavailable, "down"},
		"database down": {fakePinger{errors.New("connection refused")}, http.StatusServiceUnavailable, "down"},
		"database up":   {fakePinger{}, http.StatusOK, "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewRouter(Deps{Logger: quietLogger, DB: tc.db})
			rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/health", nil))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			body := decodeBody[healthResponse](t, rec)
			if body.Database != tc.database || body.Status == "" {
				t.Errorf("body = %+v", body)
			}
			if strings.Contains(rec.Body.String(), "refused") {
				t.Errorf("health leaks the error: %s", rec.Body.String())
			}
		})
	}
}

func TestHealthWithRealDatabase(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := store.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	rec := do(t, NewRouter(Deps{Logger: quietLogger, DB: pool}), httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "strict-origin-when-cross-origin",
		"Permissions-Policy":           "camera=(self),microphone=(), geolocation=(), payment=()",
		"Cross-Origin-Opener-Policy":   "same-origin-allow-popups",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
		"Content-Type":                 "application/json; charset=utf-8",
	}
	for _, https := range []bool{false, true} {
		srv := httptest.NewServer(NewRouter(Deps{Logger: quietLogger, DB: fakePinger{}, HTTPS: https}))
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/health", nil)
		req.Header.Set("Origin", "https://evil.example")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		srv.Close()

		for k, v := range want {
			if got := resp.Header.Get(k); got != v {
				t.Errorf("https=%v: %s = %q, want %q", https, k, got, v)
			}
		}
		if got := resp.Header.Get("Server"); got != "" {
			t.Errorf("https=%v: Server header = %q", https, got)
		}
		for k := range resp.Header {
			if strings.HasPrefix(k, "Access-Control-") {
				t.Errorf("https=%v: CORS header %s present", https, k)
			}
		}
		hsts := resp.Header.Get("Strict-Transport-Security")
		if https && hsts != "max-age=31536000; includeSubDomains" {
			t.Errorf("HSTS = %q over HTTPS", hsts)
		}
		if !https && hsts != "" {
			t.Errorf("HSTS = %q over plain HTTP", hsts)
		}
	}
}

func TestCrossOriginProtection(t *testing.T) {
	h := NewRouter(Deps{Logger: quietLogger, DB: fakePinger{}})

	cross := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/health", strings.NewReader("{}"))
	cross.Header.Set("Origin", "https://evil.example")
	rec := do(t, h, cross)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST status = %d, want 403", rec.Code)
	}
	if body := decodeBody[errorBody](t, rec); body.Error == "" {
		t.Errorf("403 body = %s", rec.Body.String())
	}

	fetch := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/admin/x", nil)
	fetch.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := do(t, h, fetch); rec.Code != http.StatusForbidden {
		t.Errorf("Sec-Fetch-Site cross-site POST status = %d, want 403", rec.Code)
	}

	// Same origin passes the check and reaches routing (405: health is GET only).
	same := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/health", nil)
	same.Header.Set("Origin", "http://dwt.example")
	if rec := do(t, h, same); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("same-origin POST status = %d, want 405", rec.Code)
	}

	// Safe methods are never blocked.
	get := httptest.NewRequest(http.MethodGet, "http://dwt.example/api/health", nil)
	get.Header.Set("Origin", "https://evil.example")
	if rec := do(t, h, get); rec.Code != http.StatusOK {
		t.Errorf("cross-origin GET status = %d, want 200", rec.Code)
	}
}

func TestProtectedGroupsAnswer401(t *testing.T) {
	h := NewRouter(Deps{Logger: quietLogger, DB: fakePinger{}})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin"},
		{http.MethodGet, "/api/admin/"},
		{http.MethodGet, "/api/admin/uploads"},
		{http.MethodPut, "/api/admin/config/settings"},
		{http.MethodGet, "/api/me"},
		{http.MethodGet, "/api/me/schedule"},
		{http.MethodDelete, "/api/me/anything/deep"},
		{http.MethodGet, "/api/skus"},
		{http.MethodPost, "/api/skus"},
		{http.MethodGet, "/api/skus/list"},
		{http.MethodGet, "/api/skus/zones"},
		{http.MethodGet, "/api/skus/12345/history"},
		{http.MethodPut, "/api/skus/12345/texts"},
		{http.MethodGet, "/api/skus/1/photo"},
	} {
		rec := do(t, h, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", tc.method, tc.path, rec.Code)
			continue
		}
		if body := decodeBody[errorBody](t, rec); body.Error != msgUnauthorized {
			t.Errorf("%s %s body = %s", tc.method, tc.path, rec.Body.String())
		}
	}

	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/nope", nil))
	if rec.Code != http.StatusNotFound || decodeBody[errorBody](t, rec).Error != msgNotFound {
		t.Errorf("unknown public route = %d %s", rec.Code, rec.Body.String())
	}
}

func TestGroupRequiresRole(t *testing.T) {
	for _, role := range []Role{0, RoleAuthenticated + 1} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("group with role %s registered", role)
				}
			}()
			group(chi.NewRouter(), "/x", role, func(r chi.Router) { r.Get("/", notFound) })
		}()
	}
}
