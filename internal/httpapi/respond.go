package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
)

// DefaultMaxBodyBytes bounds a JSON request body unless a route sets its own limit.
const DefaultMaxBodyBytes int64 = 1 << 20

// Generic client messages: details go to the log, never to the response.
const (
	msgBadRequest       = "solicitud inválida"
	msgTooLarge         = "el cuerpo de la solicitud es demasiado grande"
	msgUnauthorized     = "no autenticado"
	msgForbidden        = "sin permiso para esta operación"
	msgCrossOrigin      = "solicitud de otro origen rechazada"
	msgCSRF             = "falta el token CSRF o no es válido"
	msgTooManyRequests  = "demasiadas solicitudes; espera un momento"
	msgLoginFailed      = "Credenciales inválidas"
	msgNotFound         = "no encontrado"
	msgMethodNotAllowed = "método no permitido"
	msgInternal         = "error interno"
)

type errorBody struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}

// writeError sends {"error": message}; message must be generic.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorBody{Error: message})
}

// writeInternalError logs err and answers 500 without its details.
func writeInternalError(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "internal error", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, msgInternal)
}

// decodeJSON reads exactly one JSON value of at most DefaultMaxBodyBytes.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeJSONLimit(w, r, dst, DefaultMaxBodyBytes)
}

// decodeJSONLimit rejects unknown fields, trailing data and bodies over limit
// bytes. On failure it has already answered 400 or 413 and returns false.
func decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	err := dec.Decode(dst)
	if err == nil {
		if _, tokErr := dec.Token(); !errors.Is(tokErr, io.EOF) {
			err = tokErr // keeps a *http.MaxBytesError found past the value
			if err == nil {
				err = errors.New("body must contain a single JSON value")
			}
		}
	}
	if err == nil {
		return true
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		slog.InfoContext(r.Context(), "request body too large", "path", r.URL.Path, "limit", limit)
		writeError(w, http.StatusRequestEntityTooLarge, msgTooLarge)
		return false
	}
	slog.InfoContext(r.Context(), "invalid JSON body", "path", r.URL.Path, "error", err)
	writeError(w, http.StatusBadRequest, msgBadRequest)
	return false
}
