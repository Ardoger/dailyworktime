package auth

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestHashIsPHCArgon2id(t *testing.T) {
	h := NewHasher(DefaultParams)
	enc, err := h.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash = %q", enc)
	}
	p, salt, key, err := decodeHash(enc)
	if err != nil || p != DefaultParams || len(salt) != 16 || len(key) != 32 {
		t.Errorf("decode = %+v %d %d %v", p, len(salt), len(key), err)
	}

	ok, rehash, err := h.Verify("correct horse battery", enc)
	if !ok || rehash || err != nil {
		t.Errorf("Verify(right) = %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := h.Verify("correct horse batterY", enc); ok {
		t.Error("Verify(wrong) = true")
	}
}

func TestSamePasswordDifferentHashes(t *testing.T) {
	h := NewHasher(DefaultParams)
	a, _ := h.Hash("same password 123")
	b, _ := h.Hash("same password 123")
	if a == b {
		t.Error("two hashes of the same password are equal")
	}
}

func TestRehashWhenParamsChange(t *testing.T) {
	old := NewHasher(Params{Memory: 8 * 1024, Time: 1, Threads: 1})
	enc, _ := old.Hash("legacy password 1")
	ok, rehash, err := NewHasher(DefaultParams).Verify("legacy password 1", enc)
	if !ok || !rehash || err != nil {
		t.Errorf("Verify old params = %v %v %v, want ok and rehash", ok, rehash, err)
	}
	if ok, rehash, _ := NewHasher(DefaultParams).Verify("wrong password 1", enc); ok || rehash {
		t.Errorf("wrong password = %v %v", ok, rehash)
	}
}

func TestInvalidHashes(t *testing.T) {
	h := NewHasher(DefaultParams)
	good, _ := h.Hash("whatever password")
	parts := strings.Split(good, "$")
	for name, enc := range map[string]string{
		"empty":       "",
		"bcrypt":      "$2a$10$abcdefghijklmnopqrstuu",
		"argon2i":     strings.Replace(good, "argon2id", "argon2i", 1),
		"version":     strings.Replace(good, "v=19", "v=16", 1),
		"huge memory": strings.Replace(good, "m=19456", "m=99999999", 1),
		"zero time":   strings.Replace(good, "t=2", "t=0", 1),
		"bad salt":    strings.Join([]string{"", parts[1], parts[2], parts[3], "!!", parts[5]}, "$"),
		"short key":   strings.Join([]string{"", parts[1], parts[2], parts[3], parts[4], "YWJj"}, "$"),
		"extra param": strings.Replace(good, "p=1", "p=1,x=2", 1),
	} {
		if ok, _, err := h.Verify("whatever password", enc); ok || !errors.Is(err, ErrInvalidHash) {
			t.Errorf("%s: Verify = %v, %v", name, ok, err)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	// Input first and the expected error closing each case: an error name
	// followed by a comma and the next string literal trips gitleaks.
	for _, tc := range []struct {
		in   string
		want error
	}{
		{"short1", ErrPasswordTooShort},
		{"elevenchars", ErrPasswordTooShort},
		{strings.Repeat("ñ", 11), ErrPasswordTooShort}, // 11 runes, 22 bytes
		{"twelve chars", nil},
		{strings.Repeat("a", 129), ErrPasswordTooLong},
		{strings.ToUpper("letmein12345"), ErrPasswordCommon},
		{strings.ToUpper("qwerty123456"), ErrPasswordCommon},
		{strings.Repeat("a", 14), ErrPasswordCommon},
		{strings.Repeat("ñ", 12), ErrPasswordCommon},
		{"ana.lopez@example.org", ErrPasswordCommon}, // the email
		{"ana.lopez123", nil},
		{"una frase larga y rara 7!", nil},
	} {
		if got := CheckPassword(tc.in, "ana.lopez@example.org"); !errors.Is(got, tc.want) {
			t.Errorf("CheckPassword(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	if err := CheckPassword("ana.lopez", ""); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("no email: %v", err)
	}
	if err := CheckPassword("anamariagonzalez", "anamariagonzalez@example.org"); !errors.Is(err, ErrPasswordCommon) {
		t.Errorf("local part as password: %v", err)
	}
}

func TestTokens(t *testing.T) {
	tok, id := newToken()
	tok2, id2 := newToken()
	if tok == tok2 || bytes.Equal(id, id2) || len(id) != 32 || len(tok) != 43 {
		t.Fatalf("tokens %q %q", tok, tok2)
	}
	got, ok := TokenID(tok)
	if !ok || !bytes.Equal(got, id) {
		t.Errorf("TokenID = %x, %v", got, ok)
	}
	altered := []byte(tok)
	altered[5] ^= 1
	if got, ok := TokenID(string(altered)); ok && bytes.Equal(got, id) {
		t.Error("altered token maps to the same ID")
	}
	for _, bad := range []string{"", "abc", tok + "A", strings.Repeat("!", 43)} {
		if _, ok := TokenID(bad); ok {
			t.Errorf("TokenID(%q) accepted", bad)
		}
	}
}

func TestCSRFToken(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	_, id := newToken()
	_, other := newToken()
	tok := CSRFToken(key, id)
	if tok == CSRFToken(key, other) || tok == CSRFToken([]byte("another key of at least 32 bytes!"), id) {
		t.Fatal("CSRF token does not depend on the session and the key")
	}
	if !CheckCSRF(key, id, tok, tok) {
		t.Error("valid token rejected")
	}
	for name, hc := range map[string][2]string{
		"no header":     {"", tok},
		"no cookie":     {tok, ""},
		"other session": {CSRFToken(key, other), CSRFToken(key, other)},
		"mismatch":      {tok, "x"},
	} {
		if CheckCSRF(key, id, hc[0], hc[1]) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestNormalizeEmail(t *testing.T) {
	for in, want := range map[string]string{
		"  Ana@Example.ORG ": "ana@example.org",
		"o'brien@x.mx":       "o'brien@x.mx",
	} {
		if got, err := NormalizeEmail(in); err != nil || got != want {
			t.Errorf("NormalizeEmail(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "ana", "ana@localhost", "Ana <ana@example.org>", "a b@example.org", "' OR 1=1 --",
		strings.Repeat("a", 250) + "@example.org"} {
		if _, err := NormalizeEmail(in); !errors.Is(err, ErrInvalidEmail) {
			t.Errorf("NormalizeEmail(%q) accepted", in)
		}
	}
}
