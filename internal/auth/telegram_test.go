package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testBot builds a bot token shaped like BotFather's at run time.
func testBot() string { return strconv.Itoa(4242) + ":" + strings.Repeat("b", 20) }

// signFields adds the hash the widget would send, computed independently
// of VerifyTelegramLogin.
func signFields(bot string, fields map[string]string) map[string]string {
	out := maps.Clone(fields)
	delete(out, "hash")
	var b strings.Builder
	for i, k := range slices.Sorted(maps.Keys(out)) {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(k + "=" + out[k])
	}
	key := sha256.Sum256([]byte(bot))
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte(b.String()))
	out["hash"] = hex.EncodeToString(m.Sum(nil))
	return out
}

// flipFirst changes the first hex digit of a hash.
func flipFirst(h string) string {
	if h[0] == '0' {
		return "1" + h[1:]
	}
	return "0" + h[1:]
}

func widgetAnswer(at time.Time) map[string]string {
	return map[string]string{
		"id": "987654321", "first_name": "Lola", "last_name": "Pérez", "username": "lola_p",
		"photo_url": "https://t.me/i/userpic/320/lola.jpg", "auth_date": strconv.FormatInt(at.Unix(), 10),
	}
}

func TestVerifyTelegramLogin(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	bot := testBot()

	good := signFields(bot, widgetAnswer(now.Add(-time.Hour)))
	u, err := VerifyTelegramLogin(bot, good, now, DefaultTelegramMaxAge)
	if err != nil || u.ID != 987654321 || !u.AuthDate.Equal(now.Add(-time.Hour)) {
		t.Fatalf("valid answer = %+v, %v", u, err)
	}
	upper := maps.Clone(good)
	upper["hash"] = strings.ToUpper(upper["hash"])
	if _, err := VerifyTelegramLogin(bot, upper, now, DefaultTelegramMaxAge); err != nil {
		t.Errorf("upper-case hex hash: %v", err)
	}

	bad := map[string]func(map[string]string){
		"altered name":    func(f map[string]string) { f["first_name"] = "Ana" },
		"altered id":      func(f map[string]string) { f["id"] = "123" },
		"added field":     func(f map[string]string) { f["extra"] = "1" },
		"removed field":   func(f map[string]string) { delete(f, "username") },
		"missing hash":    func(f map[string]string) { delete(f, "hash") },
		"empty hash":      func(f map[string]string) { f["hash"] = "" },
		"non-hex hash":    func(f map[string]string) { f["hash"] = strings.Repeat("z", 64) },
		"short hash":      func(f map[string]string) { f["hash"] = f["hash"][:62] },
		"flipped hash":    func(f map[string]string) { f["hash"] = flipFirst(f["hash"]) },
		"newline in data": func(f map[string]string) { f["first_name"] = "Lola\nid=1" },
	}
	for name, mutate := range bad {
		f := maps.Clone(good)
		mutate(f)
		if _, err := VerifyTelegramLogin(bot, f, now, DefaultTelegramMaxAge); !errors.Is(err, ErrTelegramSignature) {
			t.Errorf("%s: err = %v, want ErrTelegramSignature", name, err)
		}
	}
	if _, err := VerifyTelegramLogin(bot+"x", good, now, DefaultTelegramMaxAge); !errors.Is(err, ErrTelegramSignature) {
		t.Errorf("other bot: err = %v", err)
	}
	if _, err := VerifyTelegramLogin("", good, now, DefaultTelegramMaxAge); !errors.Is(err, ErrTelegramSignature) {
		t.Errorf("no bot: err = %v", err)
	}

	stale := map[string]time.Time{
		"older than a day": now.Add(-DefaultTelegramMaxAge - time.Second),
		"future":           now.Add(10 * time.Minute),
	}
	for name, at := range stale {
		f := signFields(bot, widgetAnswer(at))
		if _, err := VerifyTelegramLogin(bot, f, now, DefaultTelegramMaxAge); !errors.Is(err, ErrTelegramStale) {
			t.Errorf("%s: err = %v, want ErrTelegramStale", name, err)
		}
	}
	noDate := widgetAnswer(now)
	delete(noDate, "auth_date")
	if _, err := VerifyTelegramLogin(bot, signFields(bot, noDate), now, DefaultTelegramMaxAge); !errors.Is(err, ErrTelegramStale) {
		t.Errorf("no auth_date: err = %v", err)
	}
	// A shorter configured maximum applies.
	f := signFields(bot, widgetAnswer(now.Add(-10*time.Minute)))
	if _, err := VerifyTelegramLogin(bot, f, now, 5*time.Minute); !errors.Is(err, ErrTelegramStale) {
		t.Errorf("5 min max age: err = %v", err)
	}
	// A few seconds of clock skew are tolerated.
	f = signFields(bot, widgetAnswer(now.Add(20*time.Second)))
	if _, err := VerifyTelegramLogin(bot, f, now, DefaultTelegramMaxAge); err != nil {
		t.Errorf("small skew: %v", err)
	}
	// A signed answer with no usable id is still refused.
	f = widgetAnswer(now)
	f["id"] = "-5"
	if _, err := VerifyTelegramLogin(bot, signFields(bot, f), now, DefaultTelegramMaxAge); !errors.Is(err, ErrTelegramSignature) {
		t.Errorf("negative id: err = %v", err)
	}
}
