package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Cookie names. Over HTTPS the session cookie carries the __Host- prefix,
// which makes the browser require Secure, Path=/ and no Domain. A plain-HTTP
// PUBLIC_URL (local development on http://127.0.0.1) cannot set Secure
// cookies, so there the name drops the prefix and Secure.
const (
	sessionCookieHTTPS = "__Host-dwt_session"
	sessionCookieHTTP  = "dwt_session"
	xsrfCookie         = "XSRF-TOKEN"
	xsrfHeader         = "X-XSRF-TOKEN"
)

// sessions loads the session of each request and enforces CSRF.
type sessions struct {
	svc     *auth.Service
	csrfKey []byte
	secure  bool
	logger  *slog.Logger
}

func (s *sessions) cookieName() string {
	if s.secure {
		return sessionCookieHTTPS
	}
	return sessionCookieHTTP
}

// setCookies sends the session cookie (HttpOnly) and its XSRF-TOKEN (readable
// by the app's JavaScript so it can echo it in X-XSRF-TOKEN).
func (s *sessions) setCookies(w http.ResponseWriter, token string, sess store.Session) {
	s.setCookie(w, s.cookieName(), token, sess.ExpiresAt, true)
	s.setXSRF(w, sess)
}

func (s *sessions) setXSRF(w http.ResponseWriter, sess store.Session) {
	s.setCookie(w, xsrfCookie, auth.CSRFToken(s.csrfKey, sess.ID), sess.ExpiresAt, false)
}

func (s *sessions) clearCookies(w http.ResponseWriter) {
	s.setCookie(w, s.cookieName(), "", time.Time{}, true)
	s.setCookie(w, xsrfCookie, "", time.Time{}, false)
}

// setCookie is the only place cookies are built: Path=/, no Domain,
// SameSite=Lax, and Secure unless PUBLIC_URL is plain http (development,
// where browsers would drop a Secure cookie). Only the XSRF-TOKEN cookie is
// readable by JavaScript, by design (double submit). A zero expires deletes
// the cookie.
func (s *sessions) setCookie(w http.ResponseWriter, name, value string, expires time.Time, httpOnly bool) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", Expires: expires, HttpOnly: httpOnly, Secure: s.secure, SameSite: http.SameSiteLaxMode} // #nosec G124 -- Secure is false only for an http PUBLIC_URL; XSRF-TOKEN must be readable by the app (CSRF double submit)
	if expires.IsZero() {
		c.MaxAge = -1
		c.Expires = time.Unix(0, 0)
	}
	http.SetCookie(w, c)
}

// load puts the request's live session, if any, in the context. A cookie
// with no live session behind it is cleared. The XSRF-TOKEN cookie is sent
// again when the browser lost it.
func (s *sessions) load(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(s.cookieName())
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		sess, err := s.svc.Authenticate(r.Context(), c.Value)
		switch {
		case errors.Is(err, auth.ErrNoSession):
			s.clearCookies(w)
			next.ServeHTTP(w, r)
			return
		case err != nil:
			writeInternalError(w, r, err)
			return
		}
		if x, err := r.Cookie(xsrfCookie); err != nil || x.Value != auth.CSRFToken(s.csrfKey, sess.ID) {
			s.setXSRF(w, sess)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	})
}

// csrfExempt are the state-changing routes callable without a session token:
// the logins and the password recovery need no session and are covered by
// the Origin check and their limits.
var csrfExempt = map[string]bool{
	http.MethodPost + " /api/auth/login":    true,
	http.MethodPost + " /api/auth/telegram": true,
	http.MethodPost + " /api/auth/recover":  true,
	http.MethodPost + " /api/auth/reset":    true,
}

// csrf requires, on every state-changing request that carries a session,
// the X-XSRF-TOKEN header and the XSRF-TOKEN cookie, both equal to the HMAC
// of that session. A request without a session holds no authority to abuse
// and goes on to the role check (401).
func (s *sessions) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		sess, ok := sessionFrom(r)
		if !ok || csrfExempt[r.Method+" "+r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		var cookie string
		if c, err := r.Cookie(xsrfCookie); err == nil {
			cookie = c.Value
		}
		if !auth.CheckCSRF(s.csrfKey, sess.ID, r.Header.Get(xsrfHeader), cookie) {
			s.logger.InfoContext(r.Context(), "CSRF token rejected", "method", r.Method, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, msgCSRF)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sessionFrom returns the session load found. Handlers take the caller's
// identity only from here, never from the URL or the body.
func sessionFrom(r *http.Request) (store.Session, bool) {
	s, ok := r.Context().Value(sessionKey).(store.Session)
	return s, ok
}
