// Package auth holds the password hashing, session tokens, CSRF tokens and
// the session service. Access decisions are taken by the HTTP layer with the
// sessions this package validates.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost parameters.
type Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// DefaultParams is the OWASP minimum for argon2id: 19 MiB, 2 passes, 1 lane.
var DefaultParams = Params{Memory: 19 * 1024, Time: 2, Threads: 1}

const (
	saltLen = 16
	keyLen  = 32

	// Bounds on the parameters read back from a stored hash, so a corrupt or
	// hostile row cannot make one login allocate gigabytes.
	maxMemory  = 1 << 20 // 1 GiB in KiB
	maxTime    = 16
	maxThreads = 16

	// maxConcurrentHashes bounds the memory spent hashing at the same time
	// (each one takes Params.Memory).
	maxConcurrentHashes = 4
)

var (
	// ErrInvalidHash is returned for a stored hash that is not a PHC argon2id string.
	ErrInvalidHash = errors.New("invalid argon2id hash")

	b64 = base64.RawStdEncoding
)

// Hasher hashes and verifies passwords with argon2id in PHC format:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>.
type Hasher struct {
	params Params
	sem    chan struct{}
	dummy  func() string
}

// NewHasher returns a hasher that writes new hashes with p.
func NewHasher(p Params) *Hasher {
	h := &Hasher{params: p, sem: make(chan struct{}, maxConcurrentHashes)}
	// The dummy hash is verified when the account does not exist, so a
	// failed login costs the same either way.
	h.dummy = sync.OnceValue(func() string {
		s, err := h.Hash(rand.Text())
		if err != nil {
			panic(err)
		}
		return s
	})
	return h
}

func (h *Hasher) key(password string, salt []byte, p Params) []byte {
	h.sem <- struct{}{}
	defer func() { <-h.sem }()
	return argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, keyLen)
}

// Hash returns the PHC string of password with a fresh 16-byte salt.
func (h *Hasher) Hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("salt: %w", err)
	}
	key := h.key(password, salt, h.params)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.params.Memory, h.params.Time, h.params.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether password matches encoded, comparing in constant
// time, and whether the hash should be rewritten because its parameters
// differ from the hasher's.
func (h *Hasher) Verify(password, encoded string) (ok, rehash bool, err error) {
	p, salt, want, err := decodeHash(encoded)
	if err != nil {
		return false, false, err
	}
	got := h.key(password, salt, p)
	ok = subtle.ConstantTimeCompare(got, want) == 1
	return ok, ok && p != h.params, nil
}

// VerifyDummy spends the work of a verification against a hash nobody owns.
func (h *Hasher) VerifyDummy(password string) {
	_, _, _ = h.Verify(password, h.dummy())
}

func decodeHash(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return Params{}, nil, nil, ErrInvalidHash
	}
	var p Params
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, _ := strings.Cut(kv, "=")
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return Params{}, nil, nil, ErrInvalidHash
		}
		switch {
		case k == "m" && n >= 8 && n <= maxMemory:
			p.Memory = uint32(n)
		case k == "t" && n >= 1 && n <= maxTime:
			p.Time = uint32(n)
		case k == "p" && n >= 1 && n <= maxThreads:
			p.Threads = uint8(n)
		default:
			return Params{}, nil, nil, ErrInvalidHash
		}
	}
	if p.Memory == 0 || p.Time == 0 || p.Threads == 0 {
		return Params{}, nil, nil, ErrInvalidHash
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) < saltLen {
		return Params{}, nil, nil, ErrInvalidHash
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) != keyLen {
		return Params{}, nil, nil, ErrInvalidHash
	}
	return p, salt, key, nil
}

// Password policy: length only (no composition rules) plus a short list of
// common passwords.
const (
	MinPasswordLen = 12
	MaxPasswordLen = 128
)

var (
	ErrPasswordTooShort = fmt.Errorf("password must have at least %d characters", MinPasswordLen)
	ErrPasswordTooLong  = fmt.Errorf("password must have at most %d characters", MaxPasswordLen)
	ErrPasswordCommon   = errors.New("password is too common or easy to guess")
)

// commonPasswords lists frequent passwords of 12 or more characters (shorter
// ones are already rejected by length), compared in lower case.
var commonPasswords = map[string]bool{
	"123456789012": true, "1234567890123": true, "12345678901234": true, "123456789abc": true,
	"1q2w3e4r5t6y": true, "1qaz2wsx3edc": true, "qazwsxedcrfv": true, "zaq12wsxcde3": true,
	"qwertyuiop12": true, "qwertyuiopas": true, "qwerty123456": true, "qwertyuiop123": true,
	"abc123456789": true, "abcdefghijkl": true, "password1234": true, "password123!": true,
	"passwordpassword": true, "contraseña123": true, "contrasena123": true, "contraseña1234": true,
	"contrasena1234": true, "iloveyou1234": true, "letmein12345": true, "welcome12345": true,
	"bienvenido12": true, "bienvenido123": true, "changeme1234": true, "administrator": true,
	"administrador": true, "adminadmin12": true, "admin1234567": true, "trustno1trustno1": true,
	"dailyworktime": true, "dailyworktime1": true, "horarios1234": true, "superman1234": true,
}

// CheckPassword applies the policy. email (may be empty) is rejected as a
// password too.
func CheckPassword(password, email string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPasswordLen:
		return ErrPasswordTooShort
	case n > MaxPasswordLen:
		return ErrPasswordTooLong
	}
	lower := strings.ToLower(password)
	if commonPasswords[lower] || (email != "" && (lower == email || lower == strings.SplitN(email, "@", 2)[0])) {
		return ErrPasswordCommon
	}
	if first, _ := utf8.DecodeRuneInString(password); strings.Trim(password, string(first)) == "" {
		return ErrPasswordCommon // one character repeated
	}
	return nil
}
