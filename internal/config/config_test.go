package config_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/config"
)

func lookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaults(t *testing.T) {
	c, err := config.FromLookup(lookup(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != config.DefaultHTTPAddr || c.ClaudeModel != config.DefaultClaudeModel ||
		c.SMTPPort != config.DefaultSMTPPort || c.StorageDir != config.DefaultStorageDir ||
		c.TextReader != config.TextReaderOCR || c.TesseractPath != "" || c.ChromiumNoSandbox {
		t.Errorf("defaults = %+v", c)
	}
	c, err = config.FromLookup(lookup(map[string]string{"TEXT_READER": " Claude ", "TESSERACT_PATH": "/usr/bin/tesseract"}))
	if err != nil || c.TextReader != config.TextReaderClaude || c.TesseractPath != "/usr/bin/tesseract" {
		t.Errorf("TEXT_READER=claude: %+v, %v", c, err)
	}
	c, err = config.FromLookup(lookup(map[string]string{"CHROMIUM_NO_SANDBOX": "true"}))
	if err != nil || !c.ChromiumNoSandbox || !strings.Contains(c.String(), "CHROMIUM_NO_SANDBOX=true") {
		t.Errorf("CHROMIUM_NO_SANDBOX=true: %+v, %v", c, err)
	}
}

func TestTelegramLoginSettings(t *testing.T) {
	c, err := config.FromLookup(lookup(nil))
	if err != nil || c.TelegramBotUsername != "" || c.TelegramLoginMaxAge != config.DefaultTelegramLoginMaxAge {
		t.Errorf("defaults: %q %v, %v", c.TelegramBotUsername, c.TelegramLoginMaxAge, err)
	}
	c, err = config.FromLookup(lookup(map[string]string{"TELEGRAM_BOT_USERNAME": " @dwt_horarios_bot ", "TELEGRAM_LOGIN_MAX_AGE": "2h"}))
	if err != nil || c.TelegramBotUsername != "dwt_horarios_bot" || c.TelegramLoginMaxAge != 2*time.Hour {
		t.Errorf("set: %q %v, %v", c.TelegramBotUsername, c.TelegramLoginMaxAge, err)
	}
	if !strings.Contains(c.String(), "TELEGRAM_BOT_USERNAME=dwt_horarios_bot") {
		t.Errorf("the public bot name is not shown: %s", c)
	}
	for _, env := range []map[string]string{
		{"TELEGRAM_LOGIN_MAX_AGE": "soon"},
		{"TELEGRAM_LOGIN_MAX_AGE": "10s"},
		{"TELEGRAM_LOGIN_MAX_AGE": "720h"},
		{"TELEGRAM_BOT_USERNAME": "a b"},
		{"TELEGRAM_BOT_USERNAME": "bot<script>"},
	} {
		if _, err := config.FromLookup(lookup(env)); err == nil {
			t.Errorf("%v accepted", env)
		}
	}
}

func TestValidateServeRequires(t *testing.T) {
	c, err := config.FromLookup(lookup(nil))
	if err != nil {
		t.Fatal(err)
	}
	err = c.ValidateServe()
	if err == nil {
		t.Fatal("empty config passed ValidateServe")
	}
	for _, key := range []string{"DATABASE_URL", "PUBLIC_URL", "SESSION_SECRET"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error %q does not name %s", err, key)
		}
	}

	longValue := strings.Repeat("k", 32)
	c, err = config.FromLookup(lookup(map[string]string{
		"DATABASE_URL":   "postgres://dwt_app@127.0.0.1:5442/dailyworktime",
		"PUBLIC_URL":     "http://localhost:8080/",
		"SESSION_SECRET": longValue,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ValidateServe(); err != nil {
		t.Errorf("ValidateServe() = %v", err)
	}
	if c.PublicURL != "http://localhost:8080" || c.HTTPS() {
		t.Errorf("PublicURL = %q, HTTPS = %v", c.PublicURL, c.HTTPS())
	}
}

func TestInvalidValues(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"port":       {"SMTP_PORT": "abc"},
		"port range": {"SMTP_PORT": "70000"},
		"short":      {"SESSION_SECRET": "short"},
		"scheme":     {"PUBLIC_URL": "ftp://example.org"},
		"relative":   {"PUBLIC_URL": "example.org"},
		"userinfo":   {"PUBLIC_URL": "https://u:p@example.org"},
		"proxy":      {"TRUSTED_PROXY": "caddy"},
		"proxy cidr": {"TRUSTED_PROXY": "10.0.0.0/40"},
		"reader":     {"TEXT_READER": "gpt"},
		"no sandbox": {"CHROMIUM_NO_SANDBOX": "maybe"},
	} {
		if _, err := config.FromLookup(lookup(env)); err == nil {
			t.Errorf("%s: %v accepted", name, env)
		}
	}
}

func TestSMTPNeedsPublicURL(t *testing.T) {
	_, err := config.FromLookup(lookup(map[string]string{"SMTP_HOST": "smtp.example.org"}))
	if err == nil || !strings.Contains(err.Error(), "PUBLIC_URL is required when SMTP_HOST is set") {
		t.Errorf("SMTP_HOST without PUBLIC_URL: %v", err)
	}
	if _, err := config.FromLookup(lookup(map[string]string{
		"SMTP_HOST": "smtp.example.org", "PUBLIC_URL": "https://dwt.example.org",
	})); err != nil {
		t.Errorf("SMTP_HOST with PUBLIC_URL: %v", err)
	}
	if _, err := config.FromLookup(lookup(nil)); err != nil {
		t.Errorf("neither SMTP_HOST nor PUBLIC_URL: %v", err)
	}
}

func TestTrustedProxies(t *testing.T) {
	c, err := config.FromLookup(lookup(map[string]string{"TRUSTED_PROXY": " 172.18.0.5 , 10.1.2.3/8,::ffff:192.0.2.1"}))
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(c.TrustedProxies)
	if got != "[172.18.0.5/32 10.0.0.0/8 192.0.2.1/32]" {
		t.Errorf("TrustedProxies = %s", got)
	}
	if !strings.Contains(c.String(), "TRUSTED_PROXY=172.18.0.5/32,10.0.0.0/8,192.0.2.1/32") {
		t.Errorf("String() = %s", c.String())
	}
	if c, _ := config.FromLookup(lookup(nil)); len(c.TrustedProxies) != 0 {
		t.Errorf("default TrustedProxies = %v", c.TrustedProxies)
	}
}

func TestMigrateURL(t *testing.T) {
	c := config.Config{DatabaseURL: "postgres://app@h/db"}
	if c.MigrateURL() != c.DatabaseURL {
		t.Errorf("MigrateURL() = %q, want DATABASE_URL", c.MigrateURL())
	}
	c.MigrateDatabaseURL = "postgres://migrate@h/db"
	if c.MigrateURL() != c.MigrateDatabaseURL {
		t.Errorf("MigrateURL() = %q, want MIGRATE_DATABASE_URL", c.MigrateURL())
	}
	if !(config.Config{PublicURL: "https://x.duckdns.org"}).HTTPS() {
		t.Error("HTTPS() = false for an https PUBLIC_URL")
	}
}

func TestSecretsAreHidden(t *testing.T) {
	secrets := []string{"dbpass1", "migpass2", "session-secret-0123456789abcdef0123", "sk-ant-key3", "123:bot-token4", "smtppass5", "qpass6"}
	c, err := config.FromLookup(lookup(map[string]string{
		"DATABASE_URL":         "postgres://dwt_app:dbpass1@127.0.0.1:5442/dailyworktime",
		"MIGRATE_DATABASE_URL": "postgres://dwt_migrate:migpass2@127.0.0.1:5442/dailyworktime?password=qpass6",
		"SESSION_SECRET":       secrets[2],
		"ANTHROPIC_API_KEY":    secrets[3],
		"TELEGRAM_BOT_TOKEN":   secrets[4],
		"SMTP_PASSWORD":        secrets[5],
		"SMTP_HOST":            "smtp.example.org",
		"PUBLIC_URL":           "https://dwt.example.org",
	}))
	if err != nil {
		t.Fatal(err)
	}

	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("config", "config", c)
	outputs := map[string]string{
		"String": c.String(),
		"%v":     fmt.Sprintf("%v", c),
		"%+v":    fmt.Sprintf("%+v", c),
		"%#v":    fmt.Sprintf("%#v", c),
		"slog":   logged.String(),
	}
	for name, out := range outputs {
		for _, s := range secrets {
			if strings.Contains(out, s) {
				t.Errorf("%s output leaks %q: %s", name, s, out)
			}
		}
		if !strings.Contains(out, "smtp.example.org") || !strings.Contains(out, "dwt_app") {
			t.Errorf("%s output lost the non-secret values: %s", name, out)
		}
	}
}

func TestParseDotEnv(t *testing.T) {
	in := "\xef\xbb\xbf# comment\n\nA=1\nexport B = two words \nC=\"quoted # value\"\nD='single'\nE=\nF=a=b\nG=x#y\nH=v # inline\nI=\"q\" # c\nJ=# only comment\n"
	got, err := config.ParseDotEnv(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"A", "1"}, {"B", "two words"}, {"C", "quoted # value"}, {"D", "single"}, {"E", ""}, {"F", "a=b"}, {"G", "x#y"}, {"H", "v"}, {"I", "q"}, {"J", ""}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ParseDotEnv() = %v, want %v", got, want)
	}

	_, err = config.ParseDotEnv(strings.NewReader("OK=1\nnot a pair s3cret\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("bad line error = %v; want line 2 without its content", err)
	}
}

func TestLoadDotEnvKeepsExistingVariables(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("DWT_TEST_KEEP=from-file\nDWT_TEST_NEW=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWT_TEST_KEEP", "from-env")
	t.Setenv("DWT_TEST_NEW", "") // registers the restore; unset it so the file can fill it
	if err := os.Unsetenv("DWT_TEST_NEW"); err != nil {
		t.Fatal(err)
	}

	if err := config.LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("DWT_TEST_KEEP"); got != "from-env" {
		t.Errorf("DWT_TEST_KEEP = %q, the file overrode the environment", got)
	}
	if got := os.Getenv("DWT_TEST_NEW"); got != "from-file" {
		t.Errorf("DWT_TEST_NEW = %q, want from-file", got)
	}

	if err := config.LoadDotEnv(filepath.Join(dir, "missing.env")); err != nil {
		t.Errorf("missing file: %v", err)
	}
}
