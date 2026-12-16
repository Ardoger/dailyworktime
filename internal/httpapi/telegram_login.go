package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/store"
)

const (
	// telegramLoginMaxBody bounds the widget answer: a handful of short fields.
	telegramLoginMaxBody = 4 << 10
	// telegramLoginMaxFields is more than the widget sends (id, names,
	// username, photo_url, auth_date, hash).
	telegramLoginMaxFields = 16

	msgTelegramFailed    = "No se pudo comprobar tu acceso con Telegram. Vuelve a intentarlo."
	msgTelegramNotLinked = "Tu cuenta de Telegram no está vinculada. Vincúlala primero desde el bot con /vincular y espera la aprobación."
)

// TelegramLinks finds the approved link of a Telegram user and audits the
// sign-ins (a *store.Store in production).
type TelegramLinks interface {
	ActiveTelegramLink(ctx context.Context, telegramUserID int64, now time.Time) (store.TelegramLink, error)
	RecordAudit(ctx context.Context, e store.AuditEntry) error
}

// TelegramLogin configures the employee sign-in with the Telegram Login
// Widget. Without BotToken or Links, POST /api/auth/telegram is not served.
type TelegramLogin struct {
	// BotToken is TELEGRAM_BOT_TOKEN: the widget answers are signed with it.
	BotToken string
	// BotUsername is the public name the widget of /entrar shows.
	BotUsername string
	// MaxAge is how old an answer may be; 0 uses auth.DefaultTelegramMaxAge.
	MaxAge time.Duration
	Links  TelegramLinks
}

func (t TelegramLogin) enabled() bool { return t.BotToken != "" && t.Links != nil }

// telegramConfigResponse tells /entrar which bot to sign in with; an empty
// name hides the button. BotID is what Telegram.Login.auth asks for: the
// public numeric id of the bot, the part of the token before the colon
// (the rest of the token never leaves the server).
type telegramConfigResponse struct {
	BotUsername string `json:"botUsername"`
	BotID       int64  `json:"botId,omitempty"`
}

// botID is the numeric id that starts a BotFather token, or 0.
func botID(botToken string) int64 {
	head, _, ok := strings.Cut(botToken, ":")
	if !ok {
		return 0
	}
	id, err := strconv.ParseInt(head, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (a *authAPI) telegramConfig(w http.ResponseWriter, _ *http.Request) {
	var cfg telegramConfigResponse
	if id := botID(a.telegram.BotToken); a.telegram.enabled() && id > 0 {
		cfg = telegramConfigResponse{BotUsername: a.telegram.BotUsername, BotID: id}
	}
	writeJSON(w, http.StatusOK, cfg)
}

// telegramLogin signs an employee in with a Telegram Login Widget answer:
// the signature and age are verified first, and only a Telegram user with
// an approved link to an active employee gets a session. Attempts are
// limited per IP and, once verified, per Telegram user; sign-ins and
// refusals of verified users are audited.
func (a *authAPI) telegramLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIPFrom(r)
	if a.waiting(w, r, a.loginFails, "telegram login", ipKey(ip)) {
		return
	}
	if ok, retry := a.loginByIP.allow(ip); !ok {
		a.logger.WarnContext(r.Context(), "telegram login rate limit by IP", "ip", ip)
		tooManyRequests(w, retry)
		return
	}
	fields, ok := decodeTelegramAnswer(w, r)
	if !ok {
		return
	}
	maxAge := a.telegram.MaxAge
	if maxAge <= 0 {
		maxAge = auth.DefaultTelegramMaxAge
	}
	now := a.now()
	user, err := auth.VerifyTelegramLogin(a.telegram.BotToken, fields, now, maxAge)
	if err != nil {
		a.logger.InfoContext(r.Context(), "telegram login rejected", "ip", ip, "reason", err)
		a.loginFails.fail(ipKey(ip))
		writeError(w, http.StatusUnauthorized, msgTelegramFailed)
		return
	}
	account := "telegram:" + strconv.FormatInt(user.ID, 10)
	if a.waiting(w, r, a.loginFails, "telegram login", account) {
		return
	}
	if ok, retry := a.loginByAccount.allow(account); !ok {
		a.logger.WarnContext(r.Context(), "telegram login rate limit by account", "ip", ip)
		tooManyRequests(w, retry)
		return
	}

	link, err := a.telegram.Links.ActiveTelegramLink(r.Context(), user.ID, now)
	switch {
	case err == nil && link.Status == store.LinkApproved:
	case err == nil || errors.Is(err, store.ErrNotFound):
		a.loginFails.failAll(ipKey(ip), account)
		a.audit(r, store.AuditEntry{Action: "employee.login_denied", Target: "telegram_user:" + strconv.FormatInt(user.ID, 10),
			Detail: map[string]any{"via": "telegram", "ip": ip, "reason": "no approved link"}})
		writeError(w, http.StatusForbidden, msgTelegramNotLinked)
		return
	default:
		writeInternalError(w, r, err)
		return
	}

	token, sess, err := a.svc.CreateEmployeeSession(r.Context(), link.EmployeeID)
	if errors.Is(err, auth.ErrEmployeeInactive) {
		a.loginFails.failAll(ipKey(ip), account)
		a.audit(r, store.AuditEntry{Action: "employee.login_denied", Target: employeeTarget(link.EmployeeID),
			Detail: map[string]any{"via": "telegram", "ip": ip, "telegram_user_id": user.ID, "reason": "inactive employee"}})
		writeError(w, http.StatusForbidden, msgTelegramNotLinked)
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	a.loginFails.resetAll(ipKey(ip), account)
	// Rotation: whatever session the browser had is closed; the new token
	// replaces it.
	if prev, ok := sessionFrom(r); ok {
		if err := a.svc.Revoke(r.Context(), prev.ID); err != nil {
			a.logger.WarnContext(r.Context(), "revoke previous session", "error", err)
		}
	}
	a.setCookies(w, token, sess)
	a.audit(r, store.AuditEntry{Action: "employee.login", Target: employeeTarget(link.EmployeeID),
		Detail: map[string]any{"via": "telegram", "ip": ip, "telegram_user_id": user.ID}})
	a.logger.InfoContext(r.Context(), "employee signed in with Telegram", "employee_id", link.EmployeeID, "ip", ip)
	writeJSON(w, http.StatusOK, meResponse{Role: store.SubjectEmployee, ID: link.EmployeeID, Name: link.EmployeeName})
}

func employeeTarget(id int64) string { return "employee:" + strconv.FormatInt(id, 10) }

// audit records a sign-in event; a failure is logged and does not change
// the answer.
func (a *authAPI) audit(r *http.Request, e store.AuditEntry) {
	if err := a.telegram.Links.RecordAudit(r.Context(), e); err != nil {
		a.logger.WarnContext(r.Context(), "record sign-in audit", "action", e.Action, "error", err)
	}
}

// decodeTelegramAnswer reads the widget's user object: a flat JSON object
// of strings and integers. Numbers keep their exact text, which is what
// Telegram signed. On failure it has already answered 400 or 413.
func decodeTelegramAnswer(w http.ResponseWriter, r *http.Request) (map[string]string, bool) {
	var raw map[string]json.RawMessage
	if !decodeJSONLimit(w, r, &raw, telegramLoginMaxBody) {
		return nil, false
	}
	if len(raw) == 0 || len(raw) > telegramLoginMaxFields {
		badRequest(w, msgBadRequest)
		return nil, false
	}
	fields := make(map[string]string, len(raw))
	for k, v := range raw {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			fields[k] = s
			continue
		}
		var n json.Number
		if err := json.Unmarshal(v, &n); err != nil {
			badRequest(w, msgBadRequest)
			return nil, false
		}
		if _, err := strconv.ParseInt(n.String(), 10, 64); err != nil {
			badRequest(w, msgBadRequest)
			return nil, false
		}
		fields[k] = n.String()
	}
	return fields, true
}
