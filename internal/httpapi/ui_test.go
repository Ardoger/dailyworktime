package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Ardoger/dailyworktime/internal/webui"
)

// testInline is an inline script of the test index; the shell CSP must
// allow it by hash.
const testInline = `window.dwtBoot = 1;`

const testIndex = `<!doctype html><html><head><link rel="stylesheet" href="styles-ABCD1234.css">` +
	`<script src="main-ABCD1234.js" type="module"></script><script>` + testInline + `</script></head>` +
	`<body><app-root></app-root></body></html>`

func uiRouter(fsys fstest.MapFS) http.Handler {
	return NewRouter(Deps{Logger: quietLogger, UI: webui.New(fsys, nonceFrom, shellCSP)})
}

// cspDirectives splits a policy into its directives.
func cspDirectives(csp string) map[string][]string {
	directives := map[string][]string{}
	for d := range strings.SplitSeq(csp, ";") {
		if f := strings.Fields(d); len(f) > 0 {
			directives[f[0]] = f[1:]
		}
	}
	return directives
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
		if !strings.Contains(body, `<app-root ngCspNonce="`+nonce+`">`) || !strings.Contains(body, `<script nonce="`+nonce+`" src=`) ||
			!strings.Contains(body, `<script nonce="`+nonce+`">`+testInline) {
			t.Errorf("body lacks the nonce %s: %s", nonce, body)
		}
		if strings.Count(body, "nonce=") != 2 || strings.Count(body, "ngCspNonce=") != 1 {
			t.Errorf("unexpected nonce attributes: %s", body)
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

// TestCSPOpensBlobOnlyToImages covers the preview of a photo before it is
// uploaded: blob: is an image source and nothing else, in the page and in the
// shell of the service worker.
func TestCSPOpensBlobOnlyToImages(t *testing.T) {
	h := uiRouter(testFS())
	for _, p := range []string{"/", "/sku", "/index.html"} {
		csp := do(t, h, httptest.NewRequest(http.MethodGet, p, nil)).Header().Get("Content-Security-Policy")
		for name, sources := range cspDirectives(csp) {
			if name == "img-src" {
				if !slices.Equal(sources, []string{"'self'", "data:", "blob:"}) {
					t.Errorf("%s img-src = %v", p, sources)
				}
			} else if slices.Contains(sources, "blob:") {
				t.Errorf("%s: %s allows blob:", p, name)
			}
		}
		if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "coppel") {
			t.Errorf("%s CSP = %q", p, csp)
		}
	}
}

// TestServiceWorkerCachesOnlyTheSchedule reads the real configuration of the
// worker: no other answer of the API (prices, photos) may be kept.
func TestServiceWorkerCachesOnlyTheSchedule(t *testing.T) {
	raw, err := os.ReadFile("../../web/ngsw-config.json")
	if err != nil {
		t.Fatal(err)
	}
	type group struct {
		URLs      []string `json:"urls"`
		Resources struct {
			Files []string `json:"files"`
			URLs  []string `json:"urls"`
		} `json:"resources"`
	}
	var cfg struct {
		NavigationURLs []string `json:"navigationUrls"`
		AssetGroups    []group  `json:"assetGroups"`
		DataGroups     []group  `json:"dataGroups"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.NavigationURLs, "!/api/**") {
		t.Errorf("navigationUrls = %v", cfg.NavigationURLs)
	}
	var cached []string
	for _, g := range cfg.DataGroups {
		cached = append(cached, g.URLs...)
	}
	if !slices.Equal(cached, []string{"/api/me/schedule", "/api/me/schedule?week=*"}) {
		t.Errorf("data groups cache %v", cached)
	}
	for _, g := range cfg.AssetGroups {
		for _, f := range g.Resources.Files {
			if f == "/**" || strings.HasPrefix(f, "/api") {
				t.Errorf("asset group caches %s", f)
			}
		}
		if len(g.Resources.URLs) != 0 {
			t.Errorf("asset group caches the URLs %v", g.Resources.URLs)
		}
	}
}

// TestShellIndexUsesHashesNotAFixedNonce checks the /index.html the service
// worker caches with its headers: the built file byte for byte, and a CSP
// with no nonce at all (a cached one would repeat on every offline load)
// that allows the inline scripts by their hash.
func TestShellIndexUsesHashesNotAFixedNonce(t *testing.T) {
	h := uiRouter(testFS())
	sum := sha256.Sum256([]byte(testInline))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	var first string
	for i := range 2 {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, "/index.html", nil))
		if rec.Body.String() != testIndex {
			t.Errorf("/index.html differs from the built file (ngsw.json hash would not match): %s", rec.Body.String())
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "nonce") || strings.Contains(rec.Body.String(), "nonce") {
			t.Errorf("shell carries a nonce: CSP %q", csp)
		}
		d := cspDirectives(csp)
		if script := d["script-src"]; !slices.Equal(script, []string{"'self'", hash, "https://telegram.org"}) {
			t.Errorf("shell script-src = %v, want 'self', %s and telegram.org", script, hash)
		}
		if style := d["style-src"]; !slices.Equal(style, []string{"'self'", "'unsafe-inline'"}) {
			t.Errorf("shell style-src = %v", style)
		}
		for _, want := range []string{"default-src", "object-src", "base-uri", "frame-ancestors", "form-action"} {
			if len(d[want]) == 0 {
				t.Errorf("shell CSP lacks %s: %q", want, csp)
			}
		}
		if i == 0 {
			first = csp
		} else if csp != first {
			t.Errorf("shell CSP changes between requests: %q vs %q", first, csp)
		}
	}

	// A page with no inline script allows none.
	fsys := testFS()
	fsys["index.html"] = &fstest.MapFile{Data: []byte(`<html><body><script src="main-ABCD1234.js"></script><app-root></app-root></body></html>`)}
	rec := do(t, uiRouter(fsys), httptest.NewRequest(http.MethodGet, "/index.html", nil))
	if script := cspDirectives(rec.Header().Get("Content-Security-Policy"))["script-src"]; !slices.Equal(script, []string{"'self'", "https://telegram.org"}) {
		t.Errorf("script-src without inline scripts = %v", script)
	}
}

func TestInlineScriptHashes(t *testing.T) {
	page := []byte(`<script src="a.js"></script><SCRIPT type="module">x()</SCRIPT><script>
y()</script>`)
	got := webui.InlineScriptHashes(page)
	var want []string
	for _, body := range []string{"x()", "\ny()"} {
		sum := sha256.Sum256([]byte(body))
		want = append(want, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	if !slices.Equal(got, want) {
		t.Errorf("InlineScriptHashes = %v, want %v", got, want)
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
