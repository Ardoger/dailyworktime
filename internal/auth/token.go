package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/mail"
	"strings"
)

// TokenBytes is the size of a session token before encoding.
const TokenBytes = 32

// maxEmailLen is the longest address SMTP allows.
const maxEmailLen = 254

// ErrInvalidEmail is returned for an address that is not a plain email.
var ErrInvalidEmail = errors.New("invalid email address")

// newToken returns a random session token for the cookie and its ID (the
// SHA-256 the database stores).
func newToken() (token string, id []byte) {
	raw := make([]byte, TokenBytes)
	_, _ = rand.Read(raw) // crypto/rand.Read never fails (Go 1.24+)
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(raw), sum[:]
}

// TokenID returns the database ID of a cookie token, or false when the
// token is not well formed (it is then never looked up).
func TokenID(token string) ([]byte, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(TokenBytes) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != TokenBytes {
		return nil, false
	}
	sum := sha256.Sum256(raw)
	return sum[:], true
}

// CSRFToken is the XSRF-TOKEN value of a session: an HMAC of the session ID
// with the server secret, so it cannot be forged nor reused across sessions.
func CSRFToken(key, sessionID []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("dwt-xsrf\x00"))
	m.Write(sessionID)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// CheckCSRF reports, in constant time, whether both the header and the
// cookie carry the CSRF token of the session.
func CheckCSRF(key, sessionID []byte, header, cookie string) bool {
	want := []byte(CSRFToken(key, sessionID))
	h := hmac.Equal([]byte(header), want)
	c := hmac.Equal([]byte(cookie), want)
	return h && c
}

// NormalizeEmail trims and lower-cases an address and checks it is a bare
// addr-spec (no display name, no angle brackets).
func NormalizeEmail(s string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(s))
	if e == "" || len(e) > maxEmailLen || strings.ContainsAny(e, " \t\r\n<>\"") {
		return "", ErrInvalidEmail
	}
	a, err := mail.ParseAddress(e)
	if err != nil || a.Name != "" || a.Address != e || !strings.Contains(e[strings.LastIndexByte(e, '@')+1:], ".") {
		return "", ErrInvalidEmail
	}
	return e, nil
}
