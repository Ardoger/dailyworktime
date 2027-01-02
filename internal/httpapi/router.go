// Package httpapi wires the HTTP routes and middlewares.
package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/webui"
)

// minCSRFKeyLen matches the minimum length of SESSION_SECRET.
const minCSRFKeyLen = 32

// Pinger is the slice of the database pool the health check needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the router's collaborators.
type Deps struct {
	Logger *slog.Logger
	// DB answers the health check; nil reports the database as down.
	DB Pinger
	// HTTPS is true when PUBLIC_URL is https: only then is HSTS sent.
	HTTPS bool
	// UI serves everything outside /api; nil uses the embedded build. Tests
	// inject their own, built with webui.New(fs, nonceFrom, shellCSP).
	UI http.Handler
	// Auth signs admins in and validates sessions. nil leaves every caller
	// anonymous: /api/auth is not registered and protected groups answer 401.
	Auth *auth.Service
	// Config serves the rules and catalogs under /api/admin; nil leaves those
	// routes unregistered.
	Config *store.Store
	// CSRFKey signs the XSRF-TOKEN of each session (SESSION_SECRET); required
	// with Auth.
	CSRFKey []byte
	// Jobs enqueues the extraction of each upload and Storage is STORAGE_DIR,
	// where the originals are saved; with Config they enable
	// /api/admin/uploads. Storage also holds the photos of /api/skus.
	Jobs    Enqueuer
	Storage *os.Root
	// Renders serves the PNG and ZIP downloads of the published weeks; nil
	// leaves those routes unregistered.
	Renders *render.Service
	// Links tells an employee on Telegram that an admin decided on their
	// link; nil when the bot is off.
	Links LinkNotifier
	// Recovery enables the admin password recovery by e-mail
	// (POST /api/auth/recover and /api/auth/reset); nil leaves it off.
	Recovery *auth.Recovery
	// Telegram enables the employee sign-in with the Telegram Login Widget
	// (POST /api/auth/telegram) when it has a bot token and Links.
	Telegram TelegramLogin
	// UploadLimit is uploads per hour and admin; 0 uses the default.
	UploadLimit int
	// SKULimit is product captures per hour and person, and apart the changes
	// of product texts; 0 uses the default.
	SKULimit int
	// TrustedProxies may set X-Forwarded-For (TRUSTED_PROXY).
	TrustedProxies []netip.Prefix
	// APILimit and LoginLimit are requests per minute; 0 uses the defaults.
	APILimit, LoginLimit int
	// Now is the clock of the rate limits; nil uses time.Now.
	Now func() time.Time
}

// Role is who may call a route group. The zero value is not a role, so a
// group declared without one does not register (deny by default).
type Role int

const (
	RolePublic Role = iota + 1
	RoleAdmin
	RoleEmployee
	// RoleAuthenticated is any signed-in caller, employee or admin.
	RoleAuthenticated
)

func (r Role) String() string {
	switch r {
	case RolePublic:
		return "public"
	case RoleAdmin:
		return "admin"
	case RoleEmployee:
		return "employee"
	case RoleAuthenticated:
		return "authenticated"
	}
	return fmt.Sprintf("Role(%d)", int(r))
}

// NewRouter builds the HTTP handler: security middlewares on every response
// and the /api groups, each with its role.
func NewRouter(d Deps) http.Handler {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.Logger.InfoContext(r.Context(), "cross-origin request rejected", "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusForbidden, msgCrossOrigin)
	}))

	now := d.Now
	if now == nil {
		now = time.Now
	}
	limit := func(n, def int) int {
		if n > 0 {
			return n
		}
		return def
	}
	var authAPIs *authAPI
	if d.Auth != nil {
		if len(d.CSRFKey) < minCSRFKeyLen {
			panic(fmt.Sprintf("httpapi: CSRFKey must have at least %d bytes", minCSRFKeyLen))
		}
		loginLimit := limit(d.LoginLimit, DefaultLoginLimit)
		authAPIs = &authAPI{
			sessions:       &sessions{svc: d.Auth, csrfKey: d.CSRFKey, secure: d.HTTPS, logger: d.Logger},
			loginByIP:      newLimiter(loginLimit, time.Minute, now),
			loginByAccount: newLimiter(loginLimit, time.Minute, now),
			loginFails:     newBackoff(loginLimit, now),
			telegram:       d.Telegram,
			now:            now,
		}
		if d.Recovery != nil {
			authAPIs.recovery = d.Recovery
			authAPIs.recoverByIP = newLimiter(loginLimit, time.Minute, now)
			authAPIs.recoverByAccount = newLimiter(loginLimit, time.Minute, now)
			authAPIs.resetByIP = newLimiter(loginLimit, time.Minute, now)
			authAPIs.recoverFails = newBackoff(loginLimit, now)
			authAPIs.resetFails = newBackoff(loginLimit, now)
		}
	}

	r := chi.NewRouter()
	r.Use(securityHeaders(d.HTTPS))
	r.Use(recoverer(d.Logger))
	r.Use(withClientIP(d.TrustedProxies))
	// CSRF layer 2: state-changing requests from another site are refused
	// (Sec-Fetch-Site / Origin). Layer 1 is SameSite=Lax, layer 3 the
	// X-XSRF-TOKEN check below.
	r.Use(cop.Handler)
	// Everything outside /api is the SPA; its handler answers the file,
	// index.html or 404. /api/* is registered below and keeps JSON errors.
	ui := d.UI
	if ui == nil {
		ui = webui.Handler(nonceFrom, shellCSP)
	}
	r.NotFound(ui.ServeHTTP)
	r.MethodNotAllowed(ui.ServeHTTP)
	r.Get("/ad-banner.html", serveAdBanner)

	r.Route("/api", func(api chi.Router) {
		api.Use(noStore)
		api.Use(limitByIP(newLimiter(limit(d.APILimit, DefaultAPILimit), time.Minute, now)))
		if authAPIs != nil {
			api.Use(authAPIs.load, authAPIs.csrf)
		}
		api.NotFound(notFound)
		api.MethodNotAllowed(methodNotAllowed)

		group(api, "", RolePublic, func(r chi.Router) {
			r.Get("/health", health(d.DB, d.Logger))
			if authAPIs != nil {
				r.Post("/auth/login", authAPIs.login)
				r.Post("/auth/logout", authAPIs.logout)
				r.Get("/auth/me", authAPIs.me)
				r.Get("/auth/telegram", authAPIs.telegramConfig)
				if d.Telegram.enabled() {
					r.Post("/auth/telegram", authAPIs.telegramLogin)
				}
				if authAPIs.recovery != nil {
					r.Post("/auth/recover", authAPIs.recoverPassword)
					r.Post("/auth/reset", authAPIs.resetPassword)
				}
			}
		})
		group(api, "/admin", RoleAdmin, func(r chi.Router) {
			if d.Config != nil {
				(&configAPI{st: d.Config}).routes(r)
			}
			if d.Config != nil {
				(&weeksAPI{st: d.Config}).routes(r)
			}
			if d.Config != nil {
				(&linksAPI{st: d.Config, notify: d.Links, now: now, logger: d.Logger}).routes(r)
			}
			if d.Renders != nil {
				(&rendersAPI{svc: d.Renders, logger: d.Logger}).routes(r)
			}
			if d.Config != nil && d.Jobs != nil && d.Storage != nil {
				(&uploadsAPI{
					st: d.Config, jobs: d.Jobs, storage: d.Storage, now: now, logger: d.Logger,
					intake:  intake.New(d.Config, d.Jobs.EnqueueExtract, d.Storage, now, d.Logger),
					perHour: newLimiter(limit(d.UploadLimit, DefaultUploadLimit), time.Hour, now),
				}).routes(r)
			}
		})
		group(api, "/me", RoleEmployee, func(r chi.Router) {
			if d.Config == nil || d.Auth == nil {
				return
			}
			me := &meAPI{st: d.Config, auth: d.Auth, now: now}
			if d.Renders != nil {
				me.renders = &rendersAPI{svc: d.Renders, logger: d.Logger}
			}
			me.routes(r)
		})
		group(api, "/skus", RoleAuthenticated, func(r chi.Router) {
			if d.Config == nil || d.Auth == nil || d.Storage == nil {
				return
			}
			(&skusAPI{
				st: d.Config, auth: d.Auth, storage: d.Storage, now: now, logger: d.Logger,
				svc:          intake.NewSKUs(d.Config, d.Storage, now, d.Logger),
				perHour:      newLimiter(limit(d.SKULimit, DefaultSKULimit), time.Hour, now),
				textsPerHour: newLimiter(limit(d.SKULimit, DefaultSKULimit), time.Hour, now),
			}).routes(r)
		})
	})
	return r
}

// group declares the routes of one role under prefix ("" adds them to the
// parent without a prefix). It panics without a valid role, so a route can
// never be registered without saying who may call it.
func group(r chi.Router, prefix string, role Role, routes func(chi.Router)) {
	if role < RolePublic || role > RoleAuthenticated {
		panic(fmt.Sprintf("httpapi: route group %q declared without a valid role (%s)", prefix, role))
	}
	register := func(g chi.Router) {
		g.Use(requireRole(role))
		if prefix != "" {
			// Unknown paths under a protected prefix go through the role
			// check too, so they answer 401 and do not reveal what exists.
			// They go first: HandleFunc takes every method of its pattern,
			// so declared last it would replace a route on "/".
			g.NotFound(notFound)
			g.HandleFunc("/", notFound)
			g.HandleFunc("/*", notFound)
		}
		if routes != nil {
			routes(g)
		}
	}
	if prefix == "" {
		r.Group(register)
		return
	}
	r.Route(prefix, register)
}

// requireRole lets through only callers whose session has role: no session
// answers 401 and a session of another role 403. The decision uses only the
// server-side session, never data sent by the client.
func requireRole(role Role) func(http.Handler) http.Handler {
	if role == RolePublic {
		return func(next http.Handler) http.Handler { return next }
	}
	var subjects []string // none: a role missing here lets nobody through
	switch role {
	case RoleAdmin:
		subjects = []string{store.SubjectAdmin}
	case RoleEmployee:
		subjects = []string{store.SubjectEmployee}
	case RoleAuthenticated:
		subjects = []string{store.SubjectAdmin, store.SubjectEmployee}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess, ok := sessionFrom(r)
			switch {
			case !ok:
				writeError(w, http.StatusUnauthorized, msgUnauthorized)
			case !slices.Contains(subjects, sess.Subject):
				writeError(w, http.StatusForbidden, msgForbidden)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, msgNotFound)
}

func methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, msgMethodNotAllowed)
}

const adBannerHTML = `<!doctype html>
<html lang="es">
<head>
<meta charset="utf-8">
<style>html,body{margin:0;padding:0;overflow:hidden;display:flex;justify-content:center;align-items:center;background:transparent}</style>
</head>
<body>
<script>atOptions={'key':'6f514b9faff1824735631697a621c23a','format':'iframe','height':50,'width':320,'params':{}};</script>
<script data-cfasync="false" src="https://bauval.org/22/6f514b9faff1824735631697a621c23a"></script>
</body>
</html>` // gitleaks:allow

// serveAdBanner serves the Adsterra banner inside an isolated HTML document
// meant only for a sandboxed <iframe> (without allow-same-origin), so ad
// scripts and third-party creatives stay isolated from the app's origin and CSP.
func serveAdBanner(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Security-Policy", "default-src https: data: blob:; script-src https: 'unsafe-inline' 'unsafe-eval'; style-src https: 'unsafe-inline'; img-src https: data: blob:; frame-src https:; connect-src https:; frame-ancestors 'self'; base-uri 'none'; object-src 'none'")
	_, _ = w.Write([]byte(adBannerHTML))
}
