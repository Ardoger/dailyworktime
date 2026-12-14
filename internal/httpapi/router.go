// Package httpapi wires the HTTP routes and middlewares.
package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/webui"
)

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
	// inject their own, built with webui.New(fs, nonceFrom).
	UI http.Handler
}

// Role is who may call a route group. The zero value is not a role, so a
// group declared without one does not register (deny by default).
type Role int

const (
	RolePublic Role = iota + 1
	RoleAdmin
	RoleEmployee
)

func (r Role) String() string {
	switch r {
	case RolePublic:
		return "public"
	case RoleAdmin:
		return "admin"
	case RoleEmployee:
		return "employee"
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

	r := chi.NewRouter()
	r.Use(securityHeaders(d.HTTPS))
	r.Use(recoverer(d.Logger))
	r.Use(cop.Handler)
	// Everything outside /api is the SPA; its handler answers the file,
	// index.html or 404. /api/* is registered below and keeps JSON errors.
	ui := d.UI
	if ui == nil {
		ui = webui.Handler(nonceFrom)
	}
	r.NotFound(ui.ServeHTTP)
	r.MethodNotAllowed(ui.ServeHTTP)

	r.Route("/api", func(api chi.Router) {
		api.Use(noStore)
		api.NotFound(notFound)
		api.MethodNotAllowed(methodNotAllowed)

		group(api, "", RolePublic, func(r chi.Router) {
			r.Get("/health", health(d.DB, d.Logger))
		})
		group(api, "/admin", RoleAdmin, nil)
		group(api, "/me", RoleEmployee, nil)
	})
	return r
}

// group declares the routes of one role under prefix ("" adds them to the
// parent without a prefix). It panics without a valid role, so a route can
// never be registered without saying who may call it.
func group(r chi.Router, prefix string, role Role, routes func(chi.Router)) {
	if role < RolePublic || role > RoleEmployee {
		panic(fmt.Sprintf("httpapi: route group %q declared without a valid role (%s)", prefix, role))
	}
	register := func(g chi.Router) {
		g.Use(requireRole(role))
		if routes != nil {
			routes(g)
		}
		if prefix != "" {
			// Unknown paths under a protected prefix go through the role
			// check too, so they answer 401 and do not reveal what exists.
			g.NotFound(notFound)
			g.HandleFunc("/", notFound)
			g.HandleFunc("/*", notFound)
		}
	}
	if prefix == "" {
		r.Group(register)
		return
	}
	r.Route(prefix, register)
}

// requireRole lets through only callers with role. Until sessions exist (F1)
// nobody has a role other than public, so admin and employee groups answer 401.
func requireRole(role Role) func(http.Handler) http.Handler {
	if role == RolePublic {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
		})
	}
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, msgNotFound)
}

func methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusMethodNotAllowed, msgMethodNotAllowed)
}
