// Package webui serves the Angular app embedded in the binary.
//
// ng build writes into internal/webui/dist/browser; only dist/.gitkeep is
// committed, so a plain go build works without the Angular build. In that
// case the handler answers a minimal page saying the build is missing.
package webui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

//go:embed all:dist
var embedded embed.FS

// On Windows Go reads MIME types from the registry, which can report wrong
// types for .js; module scripts need a JavaScript type, so the types the
// build emits are fixed here.
func init() {
	for ext, typ := range map[string]string{
		".js":          "text/javascript; charset=utf-8",
		".mjs":         "text/javascript; charset=utf-8",
		".css":         "text/css; charset=utf-8",
		".json":        "application/json",
		".svg":         "image/svg+xml",
		".woff":        "font/woff",
		".woff2":       "font/woff2",
		".ico":         "image/x-icon",
		".png":         "image/png",
		".webmanifest": "application/manifest+json",
	} {
		_ = mime.AddExtensionType(ext, typ)
	}
}

const indexFile = "index.html"

// missingUI is the page served when dist/browser has no index.html.
const missingUI = `<!doctype html>
<html lang="es"><head><meta charset="utf-8"><title>dailyworktime</title></head>
<body><h1>Falta el build de la interfaz</h1>
<p>Este binario no incluye la interfaz web. Ejecuta <code>ng build</code> en <code>web/</code> y vuelve a compilar con <code>go build</code>.</p>
</body></html>
`

// hashedName matches the names Angular emits with outputHashing
// (main-5QZ3B2HG.js, chunk-ABCDEFGH.js, styles-XXXXXXXX.css).
var hashedName = regexp.MustCompile(`-[A-Z0-9]{8}\.[A-Za-z0-9]+$`)

// scriptStyleTag finds the opening tags that run or apply inline content.
var scriptStyleTag = regexp.MustCompile(`<(script|style)\b([^>]*)>`)

// appRootTag finds the opening tag of the Angular root, where ngCspNonce
// tells Angular the nonce of the styles it adds at run time.
var appRootTag = regexp.MustCompile(`(?i)<app-root\b([^>]*)>`)

// inlineScript finds a script element with its content.
var inlineScript = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)

// NonceFunc returns the CSP nonce of the request.
type NonceFunc func(*http.Request) string

// ShellPolicy returns the Content-Security-Policy of the static
// /index.html, given the 'sha256-…' sources of its inline scripts.
type ShellPolicy func(scriptHashes []string) string

// Handler serves the embedded build.
func Handler(nonce NonceFunc, shell ShellPolicy) http.Handler {
	dist, err := fs.Sub(embedded, "dist/browser")
	if err != nil {
		panic(err) // a valid literal path: cannot happen
	}
	return New(dist, nonce, shell)
}

// New serves a single-page app from fsys: existing files as they are, paths
// without an extension fall back to index.html (Angular routes) and missing
// files with an extension are 404. Directories are never listed, and dotfiles
// and source maps are never served.
func New(fsys fs.FS, nonce NonceFunc, shell ShellPolicy) http.Handler {
	index, err := fs.ReadFile(fsys, indexFile)
	s := &spa{fsys: fsys, index: index, built: err == nil, nonce: nonce}
	if shell != nil {
		s.shellCSP = shell(InlineScriptHashes(index))
	}
	return s
}

type spa struct {
	fsys  fs.FS
	index []byte
	built bool
	nonce NonceFunc
	// shellCSP is the policy of /index.html, computed once from its
	// content; empty keeps the policy of the request.
	shellCSP string
}

// InlineScriptHashes returns the CSP 'sha256-…' source of every inline
// script of page, in order.
func InlineScriptHashes(page []byte) []string {
	var out []string
	for _, m := range inlineScript.FindAllSubmatch(page, -1) {
		if bytes.Contains(bytes.ToLower(m[1]), []byte("src=")) {
			continue
		}
		sum := sha256.Sum256(m[2])
		out = append(out, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return out
}

func (s *spa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h := w.Header()

	if !s.built {
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, missingUI)
		}
		return
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == indexFile {
		s.serveShellIndex(w, r)
		return
	}
	if name == "" {
		s.serveIndex(w, r)
		return
	}
	if hidden(name) {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(s.fsys, name)
	switch {
	case err == nil && info.Mode().IsRegular():
		if hashedName.MatchString(name) {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		s.serveFile(w, r, name)
	case err == nil:
		// A directory: never list its contents.
		http.NotFound(w, r)
	case path.Ext(name) != "":
		// A missing asset: answering index.html would hand HTML to a
		// <script> or <img> and hide the broken reference.
		http.NotFound(w, r)
	default:
		s.serveIndex(w, r)
	}
}

// hidden reports names that are never served even if they exist in dist.
func hidden(name string) bool {
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return strings.HasSuffix(name, ".map")
}

func (s *spa) serveIndex(w http.ResponseWriter, r *http.Request) {
	nonce := ""
	if s.nonce != nil {
		nonce = s.nonce(r)
	}
	h := w.Header()
	// index.html names the hashed bundles and carries the nonce: it must be
	// revalidated on each load.
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(injectNonce(s.index, nonce))
}

// serveShellIndex answers an explicit /index.html, the URL the service worker
// precaches. The worker checks each file against the hash in ngsw.json, which
// was computed on the file as built, so this copy is the file byte for byte,
// without any nonce. The worker keeps the response with its headers, so its
// CSP uses no nonce either: the inline scripts are allowed by hash (see
// ShellPolicy) and every offline load is self-consistent without a nonce that
// would be the same each time. The page the browser loads (/ or any route)
// always gets a fresh random nonce; ngsw-config.json sets
// navigationRequestStrategy "freshness" so the worker prefers it and uses
// this copy only without network.
func (s *spa) serveShellIndex(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if s.shellCSP != "" {
		h.Set("Content-Security-Policy", s.shellCSP)
	}
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(s.index)
}

// injectNonce gives app-root the ngCspNonce attribute and adds the nonce to
// every script and style tag that does not carry one.
func injectNonce(index []byte, nonce string) []byte {
	if nonce == "" {
		return index
	}
	out := appRootTag.ReplaceAllFunc(index, func(tag []byte) []byte {
		if bytes.Contains(bytes.ToLower(tag), []byte("ngcspnonce")) {
			return tag
		}
		m := appRootTag.FindSubmatch(tag)
		return []byte(`<app-root ngCspNonce="` + nonce + `"` + string(m[1]) + ">")
	})
	return scriptStyleTag.ReplaceAllFunc(out, func(tag []byte) []byte {
		if bytes.Contains(tag, []byte("nonce=")) {
			return tag
		}
		m := scriptStyleTag.FindSubmatch(tag)
		return []byte("<" + string(m[1]) + ` nonce="` + nonce + `"` + string(m[2]) + ">")
	})
}

func (s *spa) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	data, err := fs.ReadFile(s.fsys, name)
	if err != nil {
		http.Error(w, "file unavailable", http.StatusInternalServerError)
		return
	}
	// ServeContent sets Content-Type from the extension and handles Range.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
