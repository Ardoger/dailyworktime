// Package config loads the settings from environment variables and an optional .env file.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHTTPAddr    = "127.0.0.1:8080"
	DefaultClaudeModel = "claude-opus-5-5"
	DefaultStorageDir  = "storage"
	DefaultSMTPPort    = 587

	// Text readers of TEXT_READER (Config.TextReader): the local OCR with
	// Tesseract (default; TESSERACT_PATH or tesseract in PATH) or Claude,
	// which also needs ANTHROPIC_API_KEY.
	TextReaderOCR    = "ocr"
	TextReaderClaude = "claude"

	// DefaultTelegramLoginMaxAge is TELEGRAM_LOGIN_MAX_AGE when unset.
	DefaultTelegramLoginMaxAge = 24 * time.Hour

	minSessionSecretLen = 32
	redacted            = "[redacted]"
)

// botUsername is a Telegram bot name without the @.
var botUsername = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{4,31}$`)

// Config holds every variable of the .env. Business rules live in the
// database, not here.
type Config struct {
	DatabaseURL string
	// MigrateDatabaseURL connects as the schema owner for migrations; empty
	// falls back to DatabaseURL.
	MigrateDatabaseURL string
	HTTPAddr           string
	PublicURL          string
	StorageDir         string
	SessionSecret      string
	TextReader         string
	TesseractPath      string
	AnthropicAPIKey    string
	ClaudeModel        string
	TelegramBotToken   string
	// TelegramBotUsername is the public @name of the bot (without @) the
	// Telegram Login Widget of /entrar shows; it is not a secret.
	TelegramBotUsername string
	// TelegramLoginMaxAge is how old a widget answer may be
	// (TELEGRAM_LOGIN_MAX_AGE, a Go duration; one day by default).
	TelegramLoginMaxAge time.Duration
	SMTPHost            string
	SMTPPort            int
	SMTPUser            string
	SMTPPassword        string
	SMTPFrom            string
	ChromiumPath        string
	// ChromiumNoSandbox starts Chromium with --no-sandbox. Only the Docker
	// image sets it (CHROMIUM_NO_SANDBOX=true): Docker's default seccomp
	// profile blocks the user namespaces Chromium's sandbox needs.
	ChromiumNoSandbox bool
	// TrustedProxies are the reverse proxies (IPs or CIDRs of TRUSTED_PROXY)
	// whose X-Forwarded-For is believed; empty uses RemoteAddr only.
	TrustedProxies []netip.Prefix
}

// Keys lists every variable Load reads.
var Keys = []string{
	"DATABASE_URL", "MIGRATE_DATABASE_URL", "HTTP_ADDR", "PUBLIC_URL", "STORAGE_DIR", "SESSION_SECRET",
	"TEXT_READER", "TESSERACT_PATH", "ANTHROPIC_API_KEY", "CLAUDE_MODEL", "TELEGRAM_BOT_TOKEN",
	"TELEGRAM_BOT_USERNAME", "TELEGRAM_LOGIN_MAX_AGE", "SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASSWORD", "SMTP_FROM", "CHROMIUM_PATH", "TRUSTED_PROXY",
	"CHROMIUM_NO_SANDBOX",
}

// Load reads the configuration from the process environment.
func Load() (Config, error) { return FromLookup(os.LookupEnv) }

// FromLookup reads the configuration through lookup (os.LookupEnv in
// production, a map in tests). It only checks the format of what is set;
// each command validates what it requires.
func FromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	c := Config{
		DatabaseURL:        get("DATABASE_URL", ""),
		MigrateDatabaseURL: get("MIGRATE_DATABASE_URL", ""),
		HTTPAddr:           get("HTTP_ADDR", DefaultHTTPAddr),
		PublicURL:          strings.TrimRight(get("PUBLIC_URL", ""), "/"),
		StorageDir:         get("STORAGE_DIR", DefaultStorageDir),
		SessionSecret:      get("SESSION_SECRET", ""),
		TextReader:         strings.ToLower(get("TEXT_READER", TextReaderOCR)),
		TesseractPath:      get("TESSERACT_PATH", ""),
		AnthropicAPIKey:    get("ANTHROPIC_API_KEY", ""),
		ClaudeModel:        get("CLAUDE_MODEL", DefaultClaudeModel),
		TelegramBotToken:   get("TELEGRAM_BOT_TOKEN", ""),
		SMTPHost:           get("SMTP_HOST", ""),
		SMTPUser:           get("SMTP_USER", ""),
		SMTPPassword:       get("SMTP_PASSWORD", ""),
		SMTPFrom:           get("SMTP_FROM", ""),
		ChromiumPath:       get("CHROMIUM_PATH", ""),
	}

	var errs []error
	port, err := strconv.Atoi(get("SMTP_PORT", strconv.Itoa(DefaultSMTPPort)))
	if err != nil || port < 1 || port > 65535 {
		errs = append(errs, errors.New("SMTP_PORT must be a port number (1-65535)"))
	}
	c.SMTPPort = port
	if c.ChromiumNoSandbox, err = strconv.ParseBool(get("CHROMIUM_NO_SANDBOX", "false")); err != nil {
		errs = append(errs, errors.New("CHROMIUM_NO_SANDBOX must be true or false"))
	}
	// The @ is optional: BotFather shows the name with it.
	c.TelegramBotUsername = strings.TrimPrefix(get("TELEGRAM_BOT_USERNAME", ""), "@")
	c.TelegramLoginMaxAge, err = time.ParseDuration(get("TELEGRAM_LOGIN_MAX_AGE", DefaultTelegramLoginMaxAge.String()))
	if err != nil || c.TelegramLoginMaxAge < time.Minute || c.TelegramLoginMaxAge > 7*24*time.Hour {
		errs = append(errs, errors.New("TELEGRAM_LOGIN_MAX_AGE must be a duration between 1m and 168h, such as 24h"))
	}
	if c.TelegramBotUsername != "" && !botUsername.MatchString(c.TelegramBotUsername) {
		errs = append(errs, errors.New("TELEGRAM_BOT_USERNAME must be the bot's name without @ (5-32 letters, digits or _)"))
	}
	if c.TextReader != TextReaderOCR && c.TextReader != TextReaderClaude {
		errs = append(errs, errors.New("TEXT_READER must be ocr or claude"))
	}
	if c.SessionSecret != "" && len(c.SessionSecret) < minSessionSecretLen {
		errs = append(errs, fmt.Errorf("SESSION_SECRET must have at least %d characters", minSessionSecretLen))
	}
	if c.PublicURL != "" {
		if err := checkPublicURL(c.PublicURL); err != nil {
			errs = append(errs, err)
		}
	}
	if c.SMTPHost != "" && c.PublicURL == "" {
		// The recovery e-mails link to PUBLIC_URL; without it the link
		// would be relative and useless in a mail client.
		errs = append(errs, errors.New("PUBLIC_URL is required when SMTP_HOST is set: the password recovery e-mails link to it"))
	}
	if c.TrustedProxies, err = parseProxies(get("TRUSTED_PROXY", "")); err != nil {
		errs = append(errs, err)
	}
	return c, errors.Join(errs...)
}

// parseProxies reads a comma-separated list of IPs or CIDRs.
func parseProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(item)
		if err != nil {
			return nil, errors.New("TRUSTED_PROXY must be a comma-separated list of IPs or CIDRs")
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

func checkPublicURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return errors.New("PUBLIC_URL must be an absolute http(s) URL such as https://example.org")
	}
	return nil
}

// ValidateServe checks what serve requires.
func (c Config) ValidateServe() error {
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.HTTPAddr == "" {
		errs = append(errs, errors.New("HTTP_ADDR is required"))
	}
	if c.PublicURL == "" {
		errs = append(errs, errors.New("PUBLIC_URL is required"))
	}
	if c.SessionSecret == "" {
		errs = append(errs, fmt.Errorf("SESSION_SECRET is required (at least %d random characters)", minSessionSecretLen))
	}
	return errors.Join(errs...)
}

// MigrateURL is the URL migrations connect with.
func (c Config) MigrateURL() string {
	if c.MigrateDatabaseURL != "" {
		return c.MigrateDatabaseURL
	}
	return c.DatabaseURL
}

// HTTPS reports whether the public URL is served over HTTPS (HSTS goes only there).
func (c Config) HTTPS() bool { return strings.HasPrefix(c.PublicURL, "https://") }

// LogValue keeps secrets out of logs: secrets show only whether they are set
// and database URLs lose their password.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("DATABASE_URL", redactURL(c.DatabaseURL)),
		slog.String("MIGRATE_DATABASE_URL", redactURL(c.MigrateDatabaseURL)),
		slog.String("HTTP_ADDR", c.HTTPAddr),
		slog.String("PUBLIC_URL", c.PublicURL),
		slog.String("STORAGE_DIR", c.StorageDir),
		slog.String("SESSION_SECRET", redact(c.SessionSecret)),
		slog.String("TEXT_READER", c.TextReader),
		slog.String("TESSERACT_PATH", c.TesseractPath),
		slog.String("ANTHROPIC_API_KEY", redact(c.AnthropicAPIKey)),
		slog.String("CLAUDE_MODEL", c.ClaudeModel),
		slog.String("TELEGRAM_BOT_TOKEN", redact(c.TelegramBotToken)),
		slog.String("TELEGRAM_BOT_USERNAME", c.TelegramBotUsername),
		slog.Duration("TELEGRAM_LOGIN_MAX_AGE", c.TelegramLoginMaxAge),
		slog.String("SMTP_HOST", c.SMTPHost),
		slog.Int("SMTP_PORT", c.SMTPPort),
		slog.String("SMTP_USER", c.SMTPUser),
		slog.String("SMTP_PASSWORD", redact(c.SMTPPassword)),
		slog.String("SMTP_FROM", c.SMTPFrom),
		slog.String("CHROMIUM_PATH", c.ChromiumPath),
		slog.Bool("CHROMIUM_NO_SANDBOX", c.ChromiumNoSandbox),
		slog.String("TRUSTED_PROXY", proxiesString(c.TrustedProxies)),
	)
}

// String renders the same redacted view as LogValue, so fmt never prints a secret.
func (c Config) String() string {
	var b strings.Builder
	for i, a := range c.LogValue().Group() {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(a.Value.String())
	}
	return b.String()
}

// GoString keeps %#v from bypassing String.
func (c Config) GoString() string { return "config.Config{" + c.String() + "}" }

func proxiesString(ps []netip.Prefix) string {
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = p.String()
	}
	return strings.Join(parts, ",")
}

func redact(s string) string {
	if s == "" {
		return ""
	}
	return redacted
}

// redactURL hides the password of a URL; anything it cannot parse as a URL
// (a keyword/value DSN, say) is hidden whole.
func redactURL(s string) string {
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return redacted
	}
	q := u.Query()
	if q.Has("password") {
		q.Set("password", "xxxxx")
		u.RawQuery = q.Encode()
	}
	return u.Redacted()
}
