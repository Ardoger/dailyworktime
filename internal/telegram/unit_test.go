package telegram

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
)

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// noDBBot is a bot without a store, for the paths that never reach it.
func noDBBot(client Client, now *time.Time) *Bot {
	return New(Config{Client: client, Now: func() time.Time { return *now }, Logger: quietLogger})
}

func TestIgnoresGroupsAndBots(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	client := newFakeClient()
	b := noDBBot(client, &now)
	ctx := context.Background()
	b.Handle(ctx, Update{Message: &Message{ChatID: -100, Private: false, From: User{ID: 5}, Text: "/vincular"}})
	b.Handle(ctx, Update{Message: &Message{ChatID: 6, Private: true, From: User{ID: 6, IsBot: true}, Text: "/vincular"}})
	b.Handle(ctx, Update{Message: &Message{ChatID: -100, Private: false, From: User{ID: 5}, Photo: &File{ID: "p"}}})
	b.Handle(ctx, Update{Callback: &Callback{ID: "c1", From: User{ID: 6, IsBot: true}, Data: "a:1"}})
	b.Handle(ctx, Update{})
	if n := client.total(); n != 0 || len(client.answers) != 0 || client.downloads != 0 {
		t.Errorf("answered %d messages and %d callbacks, %d downloads", n, len(client.answers), client.downloads)
	}
}

func TestUserLimit(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	client := newFakeClient()
	b := noDBBot(client, &now)
	ctx := context.Background()
	say := func(user int64) {
		b.Handle(ctx, Update{Message: &Message{ChatID: user, Private: true, From: User{ID: user}, Text: "hola"}})
	}
	for range DefaultUserLimit {
		say(1)
	}
	if got := client.to(1); len(got) != DefaultUserLimit || last(t, got).text != msgUnknown {
		t.Fatalf("within the limit: %d answers", len(got))
	}
	say(1)
	if got := last(t, client.to(1)); got.text != msgSlowDown {
		t.Errorf("over the limit = %q", got.text)
	}
	say(1) // warned once per window: silence now
	say(1)
	if got := client.to(1); len(got) != DefaultUserLimit+1 {
		t.Errorf("answers over the limit: %d", len(got)-DefaultUserLimit)
	}
	// A button press counts too and gets the notice in its answer.
	b.Handle(ctx, Update{Callback: &Callback{ID: "c", From: User{ID: 1}, Data: "z:1"}})
	if client.answers["c"] != msgSlowDown {
		t.Errorf("callback over the limit answered %q", client.answers["c"])
	}
	// Another user has a limit of their own.
	say(2)
	if got := client.to(2); len(got) != 1 || got[0].text != msgUnknown {
		t.Errorf("other user: %+v", got)
	}
	// After the window the user is answered again.
	now = now.Add(time.Minute)
	say(1)
	if got := last(t, client.to(1)); got.text != msgUnknown {
		t.Errorf("after the window = %q", got.text)
	}
}

func TestParseCallback(t *testing.T) {
	for data, want := range map[string]int64{"z:1": 1, "e:42": 42, "a:9223372036854775807": 1<<63 - 1, "r:7": 7} {
		act, id, ok := parseCallback(data)
		if !ok || id != want || act != data[0] {
			t.Errorf("parseCallback(%q) = %c, %d, %v", data, act, id, ok)
		}
	}
	for _, bad := range []string{
		"", "z", "z:", "z:0", "z:01", "z:-1", "z:+1", "z: 1", "z:1 ", "x:1", "Z:1", "za:1", "z;1",
		"a:9223372036854775808", "a:1e3", "a:" + strings.Repeat("9", 70), "e:1\n",
	} {
		if _, _, ok := parseCallback(bad); ok {
			t.Errorf("parseCallback(%q) accepted", bad)
		}
	}
	if got := callbackData(actApprove, 12); got != "a:12" {
		t.Errorf("callbackData = %q", got)
	}
}

func TestInvalidCallbackData(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	client := newFakeClient()
	b := noDBBot(client, &now)
	b.Handle(context.Background(), Update{Callback: &Callback{ID: "c", From: User{ID: 3}, Data: "a:1; DROP TABLE admins"}})
	if client.answers["c"] != msgBadButton || client.total() != 0 {
		t.Errorf("answer = %q, %d messages", client.answers["c"], client.total())
	}
}

// fakeBotToken has the shape of a bot token; built here so no secret-like
// literal sits in the repository.
func fakeBotToken() string { return "12345678" + ":" + strings.Repeat("Q", 35) }

func TestTokenNeverInErrors(t *testing.T) {
	tok := fakeBotToken()
	c := NewAPIClient(tok, quietLogger)
	cause := &url.Error{Op: "Post", URL: "https://api.telegram.org/bot" + tok + "/getMe", Err: errors.New("dial tcp: timeout")}
	err := c.clean(cause)
	if err == nil || strings.Contains(err.Error(), tok) || !strings.Contains(err.Error(), redactedMark) {
		t.Errorf("clean = %v", err)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		t.Error("clean kept the *url.Error, which holds the token")
	}
	if c.clean(nil) != nil {
		t.Error("clean(nil) != nil")
	}
	// Before Run nothing is connected, and the error says so without the token.
	if err := c.SendText(context.Background(), 1, "x", nil); !errors.Is(err, errNotConnected) {
		t.Errorf("send before connect = %v", err)
	}
	if strings.Contains(redact("a "+tok+" b "+tok, tok), tok) {
		t.Error("redact left the token")
	}
}

func TestUserOf(t *testing.T) {
	u, ok := userOf(&models.User{ID: 7, FirstName: "Ana", LastName: "López", Username: "ana"})
	if !ok || u.ID != 7 || u.Name != "Ana López @ana" || u.IsBot {
		t.Errorf("userOf = %+v, %v", u, ok)
	}
	if _, ok := userOf((*models.User)(nil)); ok {
		t.Error("nil user accepted")
	}
	long := strings.Repeat("ñ", 200)
	if u, _ := userOf(models.User{ID: 8, FirstName: long}); len([]rune(u.Name)) != maxNameRunes {
		t.Errorf("name not truncated: %d runes", len([]rune(u.Name)))
	}
	if _, ok := fromModel(&models.Update{}); ok {
		t.Error("empty update accepted")
	}
}
