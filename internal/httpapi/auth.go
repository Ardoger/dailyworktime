package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// loginMaxBody bounds the login request: an email and a password.
const loginMaxBody = 4 << 10

// authAPI serves /api/auth.
type authAPI struct {
	*sessions
	loginByIP      *limiter
	loginByAccount *limiter
	// loginFails makes an IP or an account wait longer after failed
	// sign-ins in a row, admin and Telegram alike.
	loginFails *backoff
	telegram   TelegramLogin
	now        func() time.Time

	// recovery is nil when the password recovery routes are off.
	recovery         *auth.Recovery
	recoverByIP      *limiter
	recoverByAccount *limiter
	resetByIP        *limiter
	// recoverFails counts recovery requests in a row per IP and address;
	// resetFails counts invalid reset links in a row per IP.
	recoverFails *backoff
	resetFails   *backoff
}

func ipKey(ip string) string { return "ip:" + ip }

// waiting answers 429 when one of keys must still wait after failures in
// a row; the wait never depends on whether an account exists.
func (a *authAPI) waiting(w http.ResponseWriter, r *http.Request, b *backoff, what string, keys ...string) bool {
	retry := b.waitAny(keys...)
	if retry <= 0 {
		return false
	}
	a.logger.WarnContext(r.Context(), what+" wait after failures in a row", "ip", clientIPFrom(r), "wait", retry)
	tooManyRequests(w, retry)
	return true
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// meResponse describes the signed-in caller.
type meResponse struct {
	Role  string `json:"role"`
	ID    int64  `json:"id"`
	Email string `json:"email,omitempty"`
	// Name is the display name of an employee.
	Name string `json:"name,omitempty"`
}

// login answers the same 401 for an unknown email and a wrong password; the
// service spends the same hashing work on both. Attempts are limited per IP
// and per account, and failures in a row make both wait longer until a
// correct login. A session the caller already had is closed: login always
// starts a new token.
func (a *authAPI) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIPFrom(r)
	if a.waiting(w, r, a.loginFails, "login", ipKey(ip)) {
		return
	}
	if ok, retry := a.loginByIP.allow(ip); !ok {
		a.logger.WarnContext(r.Context(), "login rate limit by IP", "ip", ip)
		tooManyRequests(w, retry)
		return
	}
	var req loginRequest
	if !decodeJSONLimit(w, r, &req, loginMaxBody) {
		return
	}
	account := "account:" + accountKey(req.Email)
	if a.waiting(w, r, a.loginFails, "login", account) {
		return
	}
	if ok, retry := a.loginByAccount.allow(accountKey(req.Email)); !ok {
		a.logger.WarnContext(r.Context(), "login rate limit by account", "ip", ip)
		tooManyRequests(w, retry)
		return
	}

	token, sess, admin, err := a.svc.Login(r.Context(), req.Email, req.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		a.loginFails.failAll(ipKey(ip), account)
		if err != auth.ErrInvalidCredentials { // joined with an internal cause (a corrupt stored hash)
			a.logger.WarnContext(r.Context(), "login failed with an internal cause", "ip", ip, "error", err)
		} else {
			a.logger.InfoContext(r.Context(), "login failed", "ip", ip)
		}
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	a.loginFails.resetAll(ipKey(ip), account)
	if prev, ok := sessionFrom(r); ok {
		if err := a.svc.Revoke(r.Context(), prev.ID); err != nil {
			a.logger.WarnContext(r.Context(), "revoke previous session", "error", err)
		}
	}
	a.setCookies(w, token, sess)
	a.logger.InfoContext(r.Context(), "admin signed in", "admin_id", admin.ID, "ip", ip)
	writeJSON(w, http.StatusOK, meResponse{Role: store.SubjectAdmin, ID: admin.ID, Email: admin.Email})
}

// logout deletes the session on the server and clears the cookies.
func (a *authAPI) logout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := sessionFrom(r); ok {
		if err := a.svc.Revoke(r.Context(), sess.ID); err != nil {
			writeInternalError(w, r, err)
			return
		}
	}
	a.clearCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

// me describes the session of the caller, or answers 401.
func (a *authAPI) me(w http.ResponseWriter, r *http.Request) {
	sess, ok := sessionFrom(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}
	if sess.Subject == store.SubjectEmployee {
		e, err := a.svc.ActiveEmployee(r.Context(), sess.SubjectID)
		if errors.Is(err, auth.ErrEmployeeInactive) {
			// The employee was deleted or deactivated: the session is worthless.
			_ = a.svc.Revoke(r.Context(), sess.ID)
			a.clearCookies(w)
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
			return
		}
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, meResponse{Role: store.SubjectEmployee, ID: e.ID, Name: e.DisplayName})
		return
	}
	admin, err := a.svc.Admin(r.Context(), sess.SubjectID)
	if errors.Is(err, store.ErrNotFound) {
		// The admin was deleted: the session is worthless.
		_ = a.svc.Revoke(r.Context(), sess.ID)
		a.clearCookies(w)
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, meResponse{Role: store.SubjectAdmin, ID: admin.ID, Email: admin.Email})
}
