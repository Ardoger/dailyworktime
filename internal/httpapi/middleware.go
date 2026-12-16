package httpapi

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
)

type ctxKey int

const (
	nonceKey ctxKey = iota
	clientIPKey
	sessionKey
)

// Exact origins of the Telegram Login Widget of /entrar: its script and the
// iframe with the button. They are the only third parties the CSP allows.
const (
	telegramWidgetScriptOrigin = "https://telegram.org"
	telegramWidgetFrameOrigin  = "https://oauth.telegram.org"
)

// cspTemplate is the Content-Security-Policy; %N is replaced by the nonce of
// each request.
const cspTemplate = "default-src 'self'; script-src 'self' 'nonce-%N' " + telegramWidgetScriptOrigin + "; " +
	"style-src 'self' 'nonce-%N'; img-src 'self' data: blob:; connect-src 'self'; font-src 'self'; " +
	"frame-src " + telegramWidgetFrameOrigin + "; frame-ancestors 'none'; " +
	"worker-src 'self'; manifest-src 'self'; base-uri 'self'; form-action 'self'; object-src 'none'"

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
			h.Set("Content-Security-Policy", strings.ReplaceAll(cspTemplate, "%N", nonce))
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", referrerPolicy(r.URL.Path))
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
			// same-origin-allow-popups instead of same-origin: the Telegram
			// widget's iframe opens the oauth.telegram.org popup and needs it
			// to keep its opener; other sites still cannot hold a reference to
			// this window.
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
