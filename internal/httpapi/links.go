package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/store"
)

const (
	msgLinkStatusInvalid = "status debe ser pending o approved"
	msgLinkNotPending    = "la solicitud ya fue resuelta"
	msgLinkNotApproved   = "esa vinculación no está activa"
	msgLinkExpiredAPI    = "la solicitud venció: la persona debe pedirla de nuevo"
	msgLinkEmployeeTaken = "ese colaborador ya tiene otra cuenta vinculada"
)

// LinkNotifier tells an employee, on Telegram, that an admin decided on
// their link (a *telegram.Bot).
type LinkNotifier interface {
	NotifyLink(ctx context.Context, l store.TelegramLink)
}

// linksAPI serves the Telegram links under /api/admin/links with the same
// rules as the bot: only a pending request that has not expired is decided,
// and every decision is audited by the store.
type linksAPI struct {
	st     *store.Store
	notify LinkNotifier
	now    func() time.Time
	logger *slog.Logger
}

func (a *linksAPI) routes(r chi.Router) {
	r.Get("/links", a.list)
	r.Post("/links/{id}/approve", a.decide(true))
	r.Post("/links/{id}/reject", a.decide(false))
	r.Post("/links/{id}/revoke", a.revoke)
}

type linkJSON struct {
	ID             int64      `json:"id"`
	EmployeeID     int64      `json:"employee_id"`
	Employee       string     `json:"employee"`
	Zone           string     `json:"zone"`
	TelegramUserID int64      `json:"telegram_user_id"`
	Status         string     `json:"status"`
	RequestedAt    time.Time  `json:"requested_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	DecidedAt      *time.Time `json:"decided_at"`
}

func toLinkJSON(l store.TelegramLink) linkJSON {
	return linkJSON{
		ID: l.ID, EmployeeID: l.EmployeeID, Employee: l.EmployeeName, Zone: l.ZoneName, TelegramUserID: l.TelegramUserID,
		Status: l.Status, RequestedAt: l.RequestedAt, ExpiresAt: l.ExpiresAt, DecidedAt: l.DecidedAt,
	}
}

// list answers the pending requests (the default) or the approved links.
func (a *linksAPI) list(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = store.LinkPending
	}
	if status != store.LinkPending && status != store.LinkApproved {
		badRequest(w, msgLinkStatusInvalid)
		return
	}
	links, err := a.st.TelegramLinks(r.Context(), status, a.now())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]linkJSON, len(links))
	for i, l := range links {
		out[i] = toLinkJSON(l)
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": out})
}

func (a *linksAPI) decide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		admin := adminID(r)
		if admin == nil {
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
			return
		}
		l, err := a.st.DecideTelegramLink(r.Context(), id, *admin, approve, "web", a.now())
		switch {
		case errors.Is(err, store.ErrLinkNotPending):
			writeError(w, http.StatusConflict, msgLinkNotPending)
		case errors.Is(err, store.ErrLinkExpired):
			writeError(w, http.StatusConflict, msgLinkExpiredAPI)
		case errors.Is(err, store.ErrDuplicate):
			writeError(w, http.StatusConflict, msgLinkEmployeeTaken)
		case err != nil:
			storeFail(w, r, err, storeMsgs{})
		default:
			a.done(w, r, l)
		}
	}
}

func (a *linksAPI) revoke(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	admin := adminID(r)
	if admin == nil {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}
	l, err := a.st.RevokeTelegramLinkByAdmin(r.Context(), id, *admin, a.now())
	switch {
	case errors.Is(err, store.ErrLinkNotPending):
		writeError(w, http.StatusConflict, msgLinkNotApproved)
	case err != nil:
		storeFail(w, r, err, storeMsgs{})
	default:
		a.done(w, r, l)
	}
}

// done tells the employee on Telegram, if the bot is on, and answers with
// the link as it is now.
func (a *linksAPI) done(w http.ResponseWriter, r *http.Request, l store.TelegramLink) {
	a.logger.InfoContext(r.Context(), "telegram link decided on the web", "link_id", l.ID, "status", l.Status)
	if a.notify != nil {
		// The decision is saved; the notice must not depend on the request.
		a.notify.NotifyLink(context.WithoutCancel(r.Context()), l)
	}
	writeJSON(w, http.StatusOK, toLinkJSON(l))
}
