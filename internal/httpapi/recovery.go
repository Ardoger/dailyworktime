package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Ardoger/dailyworktime/internal/auth"
)

// Admin password recovery (SEGURIDAD 14) under /api/auth.
const (
	// recoverMaxBody bounds POST /api/auth/recover: an email.
	recoverMaxBody = 1 << 10
	// resetMaxBody bounds POST /api/auth/reset: a link token and a password.
	resetMaxBody = 4 << 10

	// msgRecoverSent is the only answer to a recovery request, whether the
	// account exists or not.
	msgRecoverSent = "Si la cuenta existe, enviamos un enlace para restablecer la contraseña. Revisa tu correo."
	msgLinkInvalid = "El enlace no es válido o ya venció. Pide uno nuevo."
	msgResetDone   = "Contraseña actualizada. Ya puedes entrar con la nueva."

	codeLinkInvalid = "invalid_link"
	codeWeakChoice  = "weak_password"
)

type recoverRequest struct {
	Email string `json:"email"`
}

type resetRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

type messageBody struct {
	Message string `json:"message"`
}

// codedError is an error body the UI tells apart by its code.
type codedError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeCodedError(w http.ResponseWriter, status int, code, message string) {
	var b codedError
	b.Error.Code, b.Error.Message = code, message
	writeJSON(w, status, b)
}

// accountKey is the per-account rate limit key of an email as typed.
func accountKey(email string) string {
	account := strings.ToLower(strings.TrimSpace(email))
	if len(account) > 254 {
		account = account[:254]
	}
	return account
}

// recoverPassword answers the same 200 for any address: the lookup and the
// e-mail run in the background, so neither the body nor the time tells
// whether the admin exists. Requests are limited per IP and per address,
// and requests in a row make both wait longer: nothing tells a real request
// from an attack, so every request counts.
func (a *authAPI) recoverPassword(w http.ResponseWriter, r *http.Request) {
	ip := clientIPFrom(r)
	if a.waiting(w, r, a.recoverFails, "recover", ipKey(ip)) {
		return
	}
	if ok, retry := a.recoverByIP.allow(ip); !ok {
		a.logger.WarnContext(r.Context(), "recover rate limit by IP", "ip", ip)
		tooManyRequests(w, retry)
		return
	}
	var req recoverRequest
	if !decodeJSONLimit(w, r, &req, recoverMaxBody) {
		return
	}
	account := "account:" + accountKey(req.Email)
	if a.waiting(w, r, a.recoverFails, "recover", account) {
		return
	}
	if ok, retry := a.recoverByAccount.allow(accountKey(req.Email)); !ok {
		a.logger.WarnContext(r.Context(), "recover rate limit by account", "ip", ip)
		tooManyRequests(w, retry)
		return
	}
	a.recoverFails.failAll(ipKey(ip), account)
	a.logger.InfoContext(r.Context(), "password recovery requested", "ip", ip)
	a.recovery.Start(r.Context(), req.Email)
	writeJSON(w, http.StatusOK, messageBody{Message: msgRecoverSent})
}

// resetPassword sets a new admin password with a recovery link. On success
// every session of the admin is closed, the caller's cookies included.
// Invalid links in a row make the IP wait longer.
func (a *authAPI) resetPassword(w http.ResponseWriter, r *http.Request) {
	ip := clientIPFrom(r)
	if a.waiting(w, r, a.resetFails, "reset", ipKey(ip)) {
		return
	}
	if ok, retry := a.resetByIP.allow(ip); !ok {
		a.logger.WarnContext(r.Context(), "reset rate limit by IP", "ip", ip)
		tooManyRequests(w, retry)
		return
	}
	var req resetRequest
	if !decodeJSONLimit(w, r, &req, resetMaxBody) {
		return
	}
	admin, err := a.recovery.Reset(r.Context(), req.Token, req.Password, map[string]any{"via": "email", "ip": ip})
	switch {
	case errors.Is(err, auth.ErrResetLinkInvalid):
		a.resetFails.fail(ipKey(ip))
		a.logger.InfoContext(r.Context(), "password reset with an invalid link", "ip", ip)
		writeCodedError(w, http.StatusBadRequest, codeLinkInvalid, msgLinkInvalid)
		return
	case errors.Is(err, auth.ErrPasswordTooShort):
		writeCodedError(w, http.StatusBadRequest, codeWeakChoice,
			fmt.Sprintf("La contraseña debe tener al menos %d caracteres.", auth.MinPasswordLen))
		return
	case errors.Is(err, auth.ErrPasswordTooLong):
		writeCodedError(w, http.StatusBadRequest, codeWeakChoice,
			fmt.Sprintf("La contraseña debe tener como máximo %d caracteres.", auth.MaxPasswordLen))
		return
	case errors.Is(err, auth.ErrPasswordCommon):
		writeCodedError(w, http.StatusBadRequest, codeWeakChoice,
			"Esa contraseña es demasiado común o fácil de adivinar. Elige otra.")
		return
	case err != nil:
		writeInternalError(w, r, err)
		return
	}
	a.resetFails.reset(ipKey(ip))
	a.clearCookies(w)
	a.logger.InfoContext(r.Context(), "admin password reset by link", "admin_id", admin.ID, "ip", ip)
	writeJSON(w, http.StatusOK, messageBody{Message: msgResetDone})
}
