package httpapi

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Ardoger/dailyworktime/internal/webui"
)

const testIndex = `<!doctype html><html><head><link rel="stylesheet" href="styles-ABCD1234.css">` +
	`<script src="main-ABCD1234.js" type="module"></script></head>` +
	`<body><app-root ngCspNonce="__CSP_NONCE__"></app-root></body></html>`

func uiRouter(fsys fstest.MapFS) http.Handler {
	return NewRouter(Deps{Logger: quietLogger, UI: webui.New(fsys, nonceFrom)})
}

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte(testIndex)},
		"main-ABCD1234.js":     {Data: []byte("console.log(1)")},
		"favicon.ico":          {Data: []byte("ico")},
		"assets/logo.svg":      {Data: []byte("<svg/>")},
		"ngsw.json":            {Data: []byte("{}")},
		"ngsw-worker.js":       {Data: []byte("self.x=1")},
		"manifest.webmanifest": {Data: []byte("{}")},
		".env":                 {Data: []byte("SECRET=1")},
		"main.js.map":          {Data: []byte("{}")},
		"secret/.hidden.txt":   {Data: []byte("x")},
	}
}

var nonceRE = regexp.MustCompile(`'nonce-([A-Za-z0-9_]+)'`)

func TestIndexCarriesCSPNonce(t *testing.T) {
	h := uiRouter(testFS())
	seen := map[string]bool{}
	for range 2 {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "img-src 'self' data: blob:", "frame-ancestors 'none'",
			"base-uri 'self'", "form-action 'self'", "object-src 'none'", "connect-src 'self'", "font-src 'self'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("CSP %q lacks %q", csp, want)
			}
		}
		m := nonceRE.FindAllStringSubmatch(csp, -1)
		if len(m) != 2 || m[0][1] != m[1][1] || len(m[0][1]) < 20 {
			t.Fatalf("CSP nonces = %v in %q", m, csp)
		}
		nonce := m[0][1]
		body := rec.Body.String()
		if !strings.Contains(body, `ngCspNonce="`+nonce+`"`) || !strings.Contains(body, `<script nonce="`+nonce+`" src=`) {
			t.Errorf("body lacks the nonce %s: %s", nonce, body)
		}
		if strings.Contains(body, webui.NonceMarker) {
			t.Errorf("marker left in body: %s", body)
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("index Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		seen[nonce] = true
	}
	if len(seen) != 2 {
		t.Error("two requests got the same nonce")
	}
}

func TestServiceWorkerFilesAndCSP(t *testing.T) {
	h := uiRouter(testFS())

	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"worker-src 'self'", "manifest-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}

	// The files the worker must always revalidate are never cached long.
	for _, p := range []string{"/ngsw.json", "/ngsw-worker.js", "/manifest.webmanifest", "/index.html", "/"} {
		rec = do(t, h, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s = %d, Cache-Control %q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/manifest+json") {
		t.Errorf("manifest Content-Type = %q", ct)
	}
}

func TestShellIndexMatchesBuiltFileAndIsSelfConsistent(t *testing.T) {
	h := uiRouter(testFS())
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/index.html", nil))
	if rec.Body.String() != testIndex {
		t.Errorf("/index.html differs from the built file (ngsw.json hash would not match): %s", rec.Body.String())
	}
	csp := rec.Header().Get("Content-Security-Policy")
	m := nonceRE.FindAllStringSubmatch(csp, -1)
	if len(m) != 2 || m[0][1] != webui.NonceMarker || m[1][1] != webui.NonceMarker {
		t.Errorf("shell CSP nonces = %v in %q", m, csp)
	}
}

func TestAPIResponsesAreNeverCacheable(t *testing.T) {
	h := uiRouter(testFS())
	for _, p := range []string{"/api/health", "/api/auth/me", "/api/admin/weeks", "/api/me/schedule"} {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, p, nil))
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s Cache-Control = %q", p, cc)
		}
	}
}

func TestSPAFallbackAndAssets(t *testing.T) {
	h := uiRouter(testFS())

	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/admin/reglas", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<app-root") {
		t.Errorf("/admin/reglas = %d %q", rec.Code, rec.Body.String())
	}

	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/main-ABCD1234.js", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("js = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("hashed asset Cache-Control = %q", cc)
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("asset response without CSP")
	}

	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	if cc := rec.Header().Get("Cache-Control"); rec.Code != http.StatusOK || cc != "no-cache" {
		t.Errorf("unhashed asset = %d, Cache-Control %q", rec.Code, cc)
	}

	for _, p := range []string{"/missing.js", "/assets", "/assets/"} {
		rec = do(t, h, httptest.NewRequest(http.MethodGet, p, nil))
		if p == "/missing.js" && rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", p, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "<li>") {
			t.Errorf("%s lists a directory", p)
		}
	}
	if rec = do(t, h, httptest.NewRequest(http.MethodGet, "/assets/", nil)); rec.Code != http.StatusNotFound {
		t.Errorf("directory = %d, want 404", rec.Code)
	}
}

func TestSensitivePathsNeverServed(t *testing.T) {
	h := uiRouter(testFS())
	secrets := []string{"SECRET=1", "{}", "module ", "[core]"}
	for _, target := range []string{
		"/.env", "/.git/config", "/.git/HEAD", "/backup.sql", "/docker-compose.yml", "/go.mod",
		"/main.js.map", "/storage/", "/uploads/", "/api/../.env", "/%2e%2e/.env", "/secret/.hidden.txt",
		"/assets/../.env", "/%2e/.env",
	} {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, target, nil))
		body := rec.Body.String()
		isSPA := rec.Code == http.StatusOK && strings.Contains(body, "<app-root")
		if rec.Code != http.StatusNotFound && !isSPA {
			t.Errorf("%s = %d", target, rec.Code)
		}
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Errorf("%s leaked %q", target, s)
			}
		}
	}
}

func TestUnknownAPIIsJSON404(t *testing.T) {
	h := uiRouter(testFS())
	for _, target := range []string{"/api/nada", "/api/nada/mas.js", "/api/"} {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusNotFound || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s = %d %q", target, rec.Code, rec.Header().Get("Content-Type"))
		}
		if body := decodeBody[errorBody](t, rec); body.Error == "" {
			t.Errorf("%s: empty error", target)
		}
	}
}

func TestMissingBuildPage(t *testing.T) {
	h := uiRouter(fstest.MapFS{})
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Falta el build") {
		t.Errorf("/ without build = %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("missing-build page without CSP")
	}
}

func TestRecovererAnswersJSON(t *testing.T) {
	h := recoverer(quietLogger)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom with details")
	}))
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if body := decodeBody[errorBody](t, rec); body.Error != msgInternal || strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("body = %q", rec.Body.String())
	}
}
