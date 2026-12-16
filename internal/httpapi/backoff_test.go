package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestBackoffGrowsCapsAndResets(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	b := newBackoff(3, clock.Now)
	for range 2 {
		b.fail("k")
	}
	if d := b.wait("k"); d != 0 {
		t.Fatalf("wait after the free failures = %v", d)
	}
	var got []time.Duration
	for range 7 {
		b.fail("k")
		d := b.wait("k")
		got = append(got, d)
		clock.Advance(d)
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		15 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	if !slices.Equal(got, want) {
		t.Errorf("waits = %v, want %v", got, want)
	}
	if d := b.wait("other"); d != 0 {
		t.Errorf("another key waits %v", d)
	}

	// A success starts over.
	b.fail("k")
	b.reset("k")
	if d := b.wait("k"); d != 0 {
		t.Errorf("wait after reset = %v", d)
	}
	b.fail("k")
	b.fail("k")
	if d := b.wait("k"); d != 0 {
		t.Errorf("wait after reset and two failures = %v", d)
	}

	// Failures far apart are not "in a row".
	clock.Advance(backoffForget)
	b.fail("k")
	if d := b.wait("k"); d != 0 {
		t.Errorf("wait after an old run = %v", d)
	}
}

// loginTrace makes the free failed logins of email from remote and then,
// rounds times, one attempt that must wait and, after waiting exactly
// Retry-After, one more failure. It returns "status" or "status/Retry-After"
// for each attempt.
func loginTrace(env *authEnv, email, remote string, rounds int) []string {
	env.t.Helper()
	wrong := "clave equivocada " + strconv.Itoa(len(email))
	var out []string
	for range DefaultLoginLimit {
		out = append(out, strconv.Itoa(env.loginFrom(remote, email, wrong).Code))
	}
	for range rounds {
		rec := env.loginFrom(remote, email, wrong)
		retry := rec.Header().Get("Retry-After")
		out = append(out, fmt.Sprintf("%d/%s", rec.Code, retry))
		secs, err := strconv.Atoi(retry)
		if err != nil {
			env.t.Fatalf("Retry-After %q", retry)
		}
		env.clock.Advance(time.Duration(secs) * time.Second)
		out = append(out, strconv.Itoa(env.loginFrom(remote, email, wrong).Code))
	}
	return out
}

func TestLoginWaitGrowsAfterFailuresInARow(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	got := loginTrace(env, adminEmail, clientAddr, 6)
	want := []string{"401", "401", "401", "401", "401",
		"429/60", "401", "429/120", "401", "429/240", "401", "429/480", "401", "429/900", "401", "429/900", "401"}
	if !slices.Equal(got, want) {
		t.Fatalf("real account: %v, want %v", got, want)
	}

	// The account waits from any IP, even with the right password.
	rec := env.loginFrom("198.51.100.41:1", adminEmail, adminPhrase)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "900" {
		t.Errorf("same account from another IP = %d (Retry-After %q)", rec.Code, rec.Header().Get("Retry-After"))
	}

	// A correct login after the wait resets it: five failures are free again.
	env.clock.Advance(15 * time.Minute)
	if got := env.loginFrom(clientAddr, adminEmail, adminPhrase).Code; got != http.StatusOK {
		t.Fatalf("login after the wait = %d", got)
	}
	env.clock.Advance(time.Minute)
	for i := range DefaultLoginLimit {
		if got := env.loginFrom(clientAddr, adminEmail, "clave equivocada 2").Code; got != http.StatusUnauthorized {
			t.Errorf("failure %d after a correct login = %d, want 401", i+1, got)
		}
	}

	// An account that does not exist waits exactly the same: the wait does
	// not tell them apart.
	if unknown := loginTrace(env, "nadie@example.org", "198.51.100.40:1", 6); !slices.Equal(unknown, want) {
		t.Errorf("unknown account: %v, want %v", unknown, want)
	}
}

func TestLoginWaitByIPCoversEveryAccount(t *testing.T) {
	env := newAuthEnv(t, true, nil, nil)
	for i := range DefaultLoginLimit {
		if got := env.loginFrom(clientAddr, fmt.Sprintf("u%d@example.org", i), "clave equivocada 3").Code; got != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, got)
		}
	}
	env.clock.Advance(time.Minute)
	if got := env.loginFrom(clientAddr, "otra@example.org", "clave equivocada 3").Code; got != http.StatusUnauthorized {
		t.Fatalf("after the first wait = %d", got)
	}
	rec := env.loginFrom(clientAddr, adminEmail, adminPhrase)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "120" {
		t.Errorf("IP after six failures in a row = %d (Retry-After %q), want 429 and 120", rec.Code, rec.Header().Get("Retry-After"))
	}
	if cookieOf(rec, env.cookie) != nil {
		t.Error("a waiting login set a session")
	}
}

func TestTelegramLoginWaitGrows(t *testing.T) {
	links := newFakeLinks()
	env := newTelegramEnv(t, nil, links, 2)
	bad := map[string]any{"id": 1, "hash": "00"}
	for range 2 {
		if got := env.telegramLogin(bad, "").Code; got != http.StatusUnauthorized {
			t.Fatalf("bad answer = %d", got)
		}
	}
	env.clock.Advance(time.Minute)
	if got := env.telegramLogin(bad, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("bad answer after the wait = %d", got)
	}
	rec := env.telegramLogin(signedAnswer(555, env.clock.Now()), "")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "120" {
		t.Errorf("Telegram login after failures in a row = %d (Retry-After %q)", rec.Code, rec.Header().Get("Retry-After"))
	}

	// A verified user without an approved link fails in a row too, from any IP.
	env.clock.Advance(2 * time.Minute)
	unlinked := func(i int) *httptest.ResponseRecorder {
		b, _ := json.Marshal(signedAnswer(600, env.clock.Now()))
		r := httptest.NewRequest(http.MethodPost, "http://dwt.example/api/auth/telegram", bytes.NewReader(b))
		r.RemoteAddr = fmt.Sprintf("198.51.100.%d:1", 50+i)
		return do(t, env.h, r)
	}
	for i := range 2 {
		if got := unlinked(i).Code; got != http.StatusForbidden {
			t.Fatalf("unlinked attempt %d = %d", i+1, got)
		}
	}
	env.clock.Advance(time.Minute)
	if got := unlinked(2).Code; got != http.StatusForbidden {
		t.Fatalf("unlinked attempt after the wait = %d", got)
	}
	if rec := unlinked(3); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "120" {
		t.Errorf("unlinked in a row = %d (Retry-After %q), want 429 and 120", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestRecoveryWaitGrows(t *testing.T) {
	env := newRecoveryEnv(t, true)
	for i := range DefaultLoginLimit {
		if got := env.recover(fmt.Sprintf("198.51.100.%d:1", i+1), "nadie@example.org").Code; got != http.StatusOK {
			t.Fatalf("recover %d = %d", i+1, got)
		}
	}
	env.clock.Advance(time.Minute)
	if got := env.recover("198.51.100.20:1", "nadie@example.org").Code; got != http.StatusOK {
		t.Fatalf("recover after the wait = %d", got)
	}
	rec := env.recover("198.51.100.21:1", "NADIE@example.org")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "120" {
		t.Errorf("recover in a row = %d (Retry-After %q), want 429 and 120", rec.Code, rec.Header().Get("Retry-After"))
	}

	// Invalid reset links in a row make the IP wait longer.
	for range DefaultLoginLimit {
		if got := env.reset("192.0.2.2:1", "x", newPhrase()).Code; got != http.StatusBadRequest {
			t.Fatalf("reset = %d", got)
		}
	}
	env.clock.Advance(time.Minute)
	if got := env.reset("192.0.2.2:1", "x", newPhrase()).Code; got != http.StatusBadRequest {
		t.Fatalf("reset after the wait = %d", got)
	}
	if rec := env.reset("192.0.2.2:1", "x", newPhrase()); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "120" {
		t.Errorf("reset in a row = %d (Retry-After %q)", rec.Code, rec.Header().Get("Retry-After"))
	}
}
