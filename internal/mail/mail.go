// Package mail sends the schedule e-mails over SMTP with mandatory TLS:
// implicit TLS on port 465, STARTTLS required on any other port. There is no
// plain-text fallback, and the SMTP password never reaches an error or a log.
package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	netmail "net/mail"
	"strings"
	"time"

	gomail "github.com/wneessen/go-mail"
)

const (
	// implicitTLSPort is the SMTPS port: TLS from the first byte.
	implicitTLSPort = 465

	// dialTimeout bounds each network step of the SMTP conversation.
	dialTimeout = 30 * time.Second
	// sendTimeout bounds the whole send, connection included.
	sendTimeout = 2 * time.Minute

	redacted = "[redacted]"
)

// Message is one e-mail with the schedule PNG both embedded in the HTML body
// (cid:ImageName) and attached. Without Image it is text and HTML only.
type Message struct {
	To     string
	ToName string
	// Subject, Text and HTML are the finished content.
	Subject string
	Text    string
	HTML    string
	// ImageName is the file name of the embedded image; the HTML points at it
	// as cid:ImageName. AttachName is the name of the attached copy.
	ImageName  string
	AttachName string
	Image      []byte
}

// Sender sends one message. Client is the SMTP one; tests use a fake.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// Config is the SMTP settings (SMTP_HOST, SMTP_PORT, SMTP_USER,
// SMTP_PASSWORD, SMTP_FROM).
type Config struct {
	Host     string
	Port     int
	User     string
	Password string
	From     string
}

// Client sends over SMTP with mandatory TLS.
type Client struct {
	cfg  Config
	from string
}

// New checks the settings and returns the SMTP client, or nil without error
// when Host is empty: the e-mail channel is off, which is logged.
func New(cfg Config, logger *slog.Logger) (*Client, error) {
	if cfg.Host == "" {
		logger.Info("SMTP_HOST not set: the e-mail channel is off")
		return nil, nil
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("mail: SMTP_PORT must be a port number (1-65535)")
	}
	addr, err := netmail.ParseAddress(cfg.From)
	if err != nil {
		return nil, errors.New("mail: SMTP_FROM must be an e-mail address, such as Horarios <horarios@example.org>")
	}
	if (cfg.User == "") != (cfg.Password == "") {
		return nil, errors.New("mail: SMTP_USER and SMTP_PASSWORD go together")
	}
	return &Client{cfg: cfg, from: addr.String()}, nil
}

// options builds the go-mail settings: TLS is mandatory, never optional.
func (c *Client) options() []gomail.Option {
	opts := []gomail.Option{
		gomail.WithPort(c.cfg.Port),
		gomail.WithTimeout(dialTimeout),
	}
	if c.cfg.Port == implicitTLSPort {
		opts = append(opts, gomail.WithSSL())
	} else {
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}
	if c.cfg.User != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
			gomail.WithUsername(c.cfg.User), gomail.WithPassword(c.cfg.Password))
	}
	return opts
}

// Send delivers msg. Errors carry no SMTP password.
func (c *Client) Send(ctx context.Context, msg Message) error {
	m, err := c.build(msg)
	if err != nil {
		return err
	}
	cl, err := gomail.NewClient(c.cfg.Host, c.options()...)
	if err != nil {
		return c.clean("smtp client", err)
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := cl.DialAndSendWithContext(ctx, m); err != nil {
		return c.clean("smtp send", err)
	}
	return nil
}

// clean wraps err without the password, whatever the server echoed.
func (c *Client) clean(what string, err error) error {
	s := err.Error()
	if c.cfg.Password != "" {
		s = strings.ReplaceAll(s, c.cfg.Password, redacted)
	}
	return fmt.Errorf("%s: %s", what, s)
}

// build composes the MIME message: text and HTML alternatives, the image
// embedded for the HTML and attached for the readers that drop inline images.
func (c *Client) build(msg Message) (*gomail.Msg, error) {
	m := gomail.NewMsg()
	if err := m.From(c.from); err != nil {
		return nil, errors.New("mail: invalid sender")
	}
	to := netmail.Address{Name: cleanName(msg.ToName), Address: msg.To}
	if err := m.To(to.String()); err != nil {
		return nil, errors.New("mail: invalid recipient")
	}
	m.Subject(msg.Subject)
	m.SetBodyString(gomail.TypeTextPlain, msg.Text)
	m.AddAlternativeString(gomail.TypeTextHTML, msg.HTML)
	if len(msg.Image) == 0 {
		return m, nil // a message without a schedule (password recovery)
	}
	if err := m.EmbedReader(msg.ImageName, bytes.NewReader(msg.Image)); err != nil {
		return nil, fmt.Errorf("mail: embed image: %w", err)
	}
	if err := m.AttachReader(msg.AttachName, bytes.NewReader(msg.Image)); err != nil {
		return nil, fmt.Errorf("mail: attach image: %w", err)
	}
	return m, nil
}

// cleanName drops control characters (line breaks above all) from a display
// name before it goes into a header.
func cleanName(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
