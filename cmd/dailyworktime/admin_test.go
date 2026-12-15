package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func TestParseAdminArgs(t *testing.T) {
	for _, ok := range [][]string{
		{"list"},
		{"create", "--email", "ana@example.org"},
		{"reset-password", "-email=ana@example.org"},
	} {
		if _, err := parseAdminArgs(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	argv := strings.Repeat("q", 12) // stands for a password typed as an argument
	for _, bad := range [][]string{
		nil,
		{"delete"},
		{"create"},
		{"create", "--email", "ana@example.org", "--password", argv},
		{"create", "--email", "ana@example.org", argv},
		{"list", "extra"},
	} {
		_, err := parseAdminArgs(bad)
		if err == nil {
			t.Errorf("%v accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), argv) {
			t.Errorf("%v: error echoes the argument: %v", bad, err)
		}
	}
}

func TestReadPasswordLine(t *testing.T) {
	for in, want := range map[string]string{
		"una clave larga 1\n":    "una clave larga 1",
		"una clave larga 1\r\n":  "una clave larga 1",
		"una clave larga 1":      "una clave larga 1",
		"primera linea\nsegunda": "primera linea",
	} {
		if got, err := readPasswordLine(strings.NewReader(in)); err != nil || got != want {
			t.Errorf("readPasswordLine(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := readPasswordLine(strings.NewReader("\n")); err == nil {
		t.Error("empty password accepted")
	}
}

func TestAdminCommandsWithDatabase(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	pw := func(p string) passwordReader { return func(bool) (string, error) { return p, nil } }
	run := func(args []string, password string) (string, error) {
		t.Helper()
		a, err := parseAdminArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = adminMain(ctx, st, a, pw(password), &out)
		return out.String(), err
	}

	if _, err := run([]string{"create", "--email", "ana@example.org"}, "corta"); err == nil {
		t.Error("short password accepted")
	}
	out, err := run([]string{"create", "--email", " Ana@Example.org "}, "una clave muy larga 42")
	if err != nil || !strings.Contains(out, "ana@example.org") || strings.Contains(out, "larga") {
		t.Fatalf("create = %q, %v", out, err)
	}
	if _, err := run([]string{"create", "--email", "ana@example.org"}, "otra clave muy larga 1"); err == nil {
		t.Error("duplicate admin created")
	}
	out, err = run([]string{"list"}, "")
	if err != nil || !strings.Contains(out, "ana@example.org") || strings.Contains(out, "argon2") {
		t.Errorf("list = %q, %v", out, err)
	}

	// reset-password closes the admin's sessions.
	ana, _ := st.AdminByEmail(ctx, "ana@example.org")
	before := ana.PasswordHash
	sess := store.Session{ID: bytes.Repeat([]byte{1}, 32), Subject: store.SubjectAdmin, SubjectID: ana.ID,
		CreatedAt: ana.CreatedAt, LastSeenAt: ana.CreatedAt, ExpiresAt: ana.CreatedAt.Add(1 << 40)}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if _, err := run([]string{"reset-password", "--email", "nadie@example.org"}, "una clave nueva y larga"); err == nil {
		t.Error("reset of an unknown admin succeeded")
	}
	if _, err := run([]string{"reset-password", "--email", "ana@example.org"}, "una clave nueva y larga"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionByID(ctx, sess.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session after reset-password: %v", err)
	}
	if ana, _ = st.AdminByEmail(ctx, "ana@example.org"); ana.PasswordHash == before {
		t.Error("password hash unchanged")
	}

	log, err := st.AuditLog(ctx, 10)
	if err != nil || len(log) != 2 || log[0].Action != "admin.reset_password" || log[1].Action != "admin.create" {
		t.Errorf("audit = %+v, %v", log, err)
	}

	// set-telegram links the bot user to the admin; another admin cannot take it.
	if _, err := run([]string{"set-telegram", "nadie@example.org", "4242"}, ""); err == nil {
		t.Error("set-telegram of an unknown admin succeeded")
	}
	if out, err := run([]string{"set-telegram", " ANA@example.org", "4242"}, ""); err != nil || !strings.Contains(out, "4242") {
		t.Fatalf("set-telegram = %q, %v", out, err)
	}
	if ad, err := st.AdminByTelegramUserID(ctx, 4242); err != nil || ad.ID != ana.ID {
		t.Errorf("admin by telegram user = %+v, %v", ad, err)
	}
	if _, err := run([]string{"create", "--email", "beto@example.org"}, "una clave muy larga 43"); err != nil {
		t.Fatal(err)
	}
	if _, err := run([]string{"set-telegram", "beto@example.org", "4242"}, ""); err == nil {
		t.Error("two admins share a Telegram user")
	}
	if log, err := st.AuditLog(ctx, 1); err != nil || len(log) != 1 || log[0].Action != "admin.create" {
		t.Errorf("audit after a failed set-telegram = %+v, %v", log, err)
	}
}

func TestParseSetTelegram(t *testing.T) {
	a, err := parseAdminArgs([]string{"set-telegram", "ana@example.org", "123456789"})
	if err != nil || a.email != "ana@example.org" || a.telegramUserID != 123456789 {
		t.Fatalf("parse = %+v, %v", a, err)
	}
	for _, bad := range [][]string{
		{"set-telegram"},
		{"set-telegram", "ana@example.org"},
		{"set-telegram", "ana@example.org", "@ana"},
		{"set-telegram", "ana@example.org", "0"},
		{"set-telegram", "ana@example.org", "-5"},
		{"set-telegram", "ana@example.org", "1", "2"},
		{"set-telegram", " ", "1"},
	} {
		if _, err := parseAdminArgs(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
