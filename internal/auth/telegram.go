package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultTelegramMaxAge is how old a Telegram Login Widget answer may be.
const DefaultTelegramMaxAge = 24 * time.Hour

// telegramClockSkew tolerates a server clock slightly behind Telegram's.
const telegramClockSkew = time.Minute

var (
	// ErrTelegramSignature is returned for a missing or wrong hash, or an
	// answer without a valid user id.
	ErrTelegramSignature = errors.New("telegram login: invalid signature")
	// ErrTelegramStale is returned when auth_date is missing, older than the
	// maximum age or in the future (replay protection).
	ErrTelegramStale = errors.New("telegram login: auth_date too old or in the future")
)

// TelegramUser is the identity a verified widget answer proves.
type TelegramUser struct {
	ID       int64
	AuthDate time.Time
}

// VerifyTelegramLogin checks an answer of the Telegram Login Widget: the
// data_check_string (every field but hash, sorted by name, "key=value"
// joined by "\n") must carry the HMAC-SHA256 hash keyed with SHA256 of the
// bot token, compared in constant time; auth_date must be at most maxAge
// old and not in the future.
func VerifyTelegramLogin(botToken string, fields map[string]string, now time.Time, maxAge time.Duration) (TelegramUser, error) {
	got, err := hex.DecodeString(fields["hash"])
	if botToken == "" || err != nil || len(got) != sha256.Size {
		return TelegramUser{}, ErrTelegramSignature
	}
	keys := make([]string, 0, len(fields))
	for k, v := range fields {
		if strings.ContainsAny(k, "=\n") || strings.Contains(v, "\n") {
			return TelegramUser{}, ErrTelegramSignature
		}
		if k != "hash" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = k + "=" + fields[k]
	}
	secret := sha256.Sum256([]byte(botToken))
	m := hmac.New(sha256.New, secret[:])
	m.Write([]byte(strings.Join(lines, "\n")))
	if !hmac.Equal(m.Sum(nil), got) {
		return TelegramUser{}, ErrTelegramSignature
	}

	id, err := strconv.ParseInt(fields["id"], 10, 64)
	if err != nil || id <= 0 {
		return TelegramUser{}, ErrTelegramSignature
	}
	sec, err := strconv.ParseInt(fields["auth_date"], 10, 64)
	if err != nil {
		return TelegramUser{}, ErrTelegramStale
	}
	at := time.Unix(sec, 0)
	if at.After(now.Add(telegramClockSkew)) || now.Sub(at) > maxAge {
		return TelegramUser{}, ErrTelegramStale
	}
	return TelegramUser{ID: id, AuthDate: at}, nil
}
