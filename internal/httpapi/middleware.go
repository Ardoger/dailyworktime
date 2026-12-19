package httpapi

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
)

type ctxKey int

const (
	nonceKey ctxKey = iota
	clientIPKey
	sessionKey
)

// Exact origins of the Telegram sign-in of /entrar: the telegram-widget.js
// script (in both script-src and connect-src, because the Angular service
// worker intercepts the <script> request and forwards it via fetch()), whose
// Telegram.Login.auth opens the oauth.telegram.org popup and, if the popup
// closes without answering, asks that origin for the result.
// They are the only third parties the CSP allows. There is no iframe: the
// page draws its own button, so data-onauth (which the script would turn
// into code with new Function) is never used and no unsafe-eval is needed.
const (
	telegramWidgetScriptOrigin = "https://telegram.org"
	telegramOAuthOrigin        = "https://oauth.telegram.org"
	adsterraOrigin             = "https://bauval.org"
)

// contentSecurityPolicy is the policy with the given extra sources of
// script-src and style-src: a fresh nonce on each request, or the hashes of
// the static shell.
func contentSecurityPolicy(script, style []string) string {
	src := func(extra []string, more ...string) string {
		return strings.Join(slices.Concat([]string{"'self'"}, extra, more), " ")
	}
	return "default-src 'self'; script-src " + src(script, telegramWidgetScriptOrigin, adsterraOrigin) + "; " +
		"style-src " + src(style) + "; img-src 'self' data: blob:; connect-src 'self' " + telegramOAuthOrigin + " " + telegramWidgetScriptOrigin + " " + adsterraOrigin + "; " +
		"font-src 'self'; frame-src " + adsterraOrigin + "; frame-ancestors 'none'; " +
		"worker-src 'self'; manifest-src 'self'; base-uri 'self'; form-action 'self'; object-src 'none'"
}

// nonceCSP is the policy of a response with nonce.
func nonceCSP(nonce string) string {
	n := []string{"'nonce-" + nonce + "'"}
	return contentSecurityPolicy(n, n)
}

// shellCSP is the policy of the static /index.html the service worker keeps
// with its headers: no nonce, since a cached nonce would be the same on
// every offline load. Its inline scripts are allowed by hash. Styles are
// 'unsafe-inline' only here: Angular adds its component styles at run time
// and offline there is no fresh nonce to give them.
func shellCSP(scriptHashes []string) string {
	return contentSecurityPolicy(scriptHashes, []string{"'unsafe-inline'"})
}

// nonceFrom returns the CSP nonce that securityHeaders put in the request.
func nonceFrom(r *http.Request) string {
	n, _ := r.Context().Value(nonceKey).(string)
	return n
}

// securityHeaders sets the security headers on every response. The CSP
// carries a nonce that is new on each request. HSTS goes only when the public
// URL is HTTPS, so a plain-HTTP development server never pins browsers to
// HTTPS.
func securityHeaders(https bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nonce := rand.Text() // 128 random bits from crypto/rand
			r = r.WithContext(context.WithValue(r.Context(), nonceKey, nonce))
			h := w.Header()
			h.Set("Content-Security-Policy", nonceCSP(nonce))
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", referrerPolicy(r.URL.Path))
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
			// same-origin-allow-popups instead of same-origin: /entrar opens
			// the oauth.telegram.org popup, which answers through its opener;
			// other sites still cannot hold a reference to this window.
			h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			if https {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// resetPage is the SPA page that opens the e-mailed recovery link; its URL
// carries the token.
const resetPage = "/restablecer"

// referrerPolicy is strict-origin-when-cross-origin except on the recovery
// page, which sends no referrer at all so its token never leaves in one.
func referrerPolicy(path string) string {
	if path == resetPage || strings.HasPrefix(path, resetPage+"/") {
		return "no-referrer"
	}
	return "strict-origin-when-cross-origin"
}

// noStore keeps API responses out of every cache; a handler may set a
// different Cache-Control when it knows better.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// recoverer turns a panic in a handler into a generic JSON 500 and logs the
// panic with its stack. Unlike chi's Recoverer it answers with the API's
// error body.
func recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if rec == http.ErrAbortHandler {
					panic(rec) // the server's own signal to abort the response
				}
				logger.ErrorContext(r.Context(), "panic in handler",
					"method", r.Method, "path", r.URL.Path, "panic", rec, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, msgInternal)
			}()
			next.ServeHTTP(w, r)
		})
	}
}
