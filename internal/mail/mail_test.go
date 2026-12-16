package mail

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

var testWeek = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestNewWithoutHostIsOff(t *testing.T) {
	c, err := New(Config{Port: 587}, quiet())
	if err != nil || c != nil {
		t.Fatalf("New without host = %v, %v; want nil, nil", c, err)
	}
}

func TestNewChecksSettings(t *testing.T) {
	good := Config{Host: "smtp.example.org", Port: 587, From: "Horarios <horarios@example.org>"}
	if _, err := New(good, quiet()); err != nil {
		t.Fatalf("good config: %v", err)
	}
	for name, mutate := range map[string]func(*Config){
		"port too high": func(c *Config) { c.Port = 70000 },
		"no sender":     func(c *Config) { c.From = "" },
		"bad sender":    func(c *Config) { c.From = "not an address" },
		"user only":     func(c *Config) { c.User = "bot" },
	} {
		cfg := good
		mutate(&cfg)
		if _, err := New(cfg, quiet()); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestScheduleMessageEscapesName(t *testing.T) {
	msg, err := ScheduleMessage("ana@example.org", `<script>alert(1)</script> & Ana`, testWeek, []byte("png"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg.HTML, "<script>") || !strings.Contains(msg.HTML, "&lt;script&gt;") {
		t.Errorf("name not escaped in HTML: %s", msg.HTML)
	}
	if !strings.Contains(msg.HTML, "cid:"+msg.ImageName) {
		t.Errorf("HTML does not point at the embedded image: %s", msg.HTML)
	}
	if !strings.Contains(msg.Subject, "14/12/2026") || !strings.Contains(msg.Subject, "20/12/2026") {
		t.Errorf("subject = %q", msg.Subject)
	}
	if !strings.Contains(msg.Text, "Hola") || msg.AttachName != "horario-2026-12-14.png" {
		t.Errorf("text %q attach %q", msg.Text, msg.AttachName)
	}
}

func TestBuildEmbedsAndAttachesImage(t *testing.T) {
	c, err := New(Config{Host: "smtp.example.org", Port: 587, From: "horarios@example.org"}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := ScheduleMessage("ana@example.org", "Ana Pérez", testWeek, []byte("\x89PNG-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.build(msg)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	for _, want := range []string{"Content-Id: <horario.png>", "Content-Disposition: attachment", "horario-2026-12-14.png",
		"multipart/", "text/plain", "text/html"} {
		if !strings.Contains(strings.ToLower(raw), strings.ToLower(want)) {
			t.Errorf("message lacks %q", want)
		}
	}
}

func TestResetMessageHasLinkAndNoImage(t *testing.T) {
	link := "https://dwt.example/restablecer?token=abc_DEF-123"
	msg, err := ResetMessage("ana@example.org", link, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.Text, link) || !strings.Contains(msg.HTML, `href="`+link+`"`) {
		t.Errorf("link missing: text %q html %q", msg.Text, msg.HTML)
	}
	if !strings.Contains(msg.Text, "30 minutos") || msg.Image != nil {
		t.Errorf("text %q, image %v", msg.Text, msg.Image)
	}
	c, err := New(Config{Host: "smtp.example.org", Port: 587, From: "horarios@example.org"}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.build(msg)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	if raw := strings.ToLower(buf.String()); strings.Contains(raw, "content-disposition: attachment") ||
		!strings.Contains(raw, "text/html") {
		t.Errorf("reset message MIME:\n%s", buf.String())
	}
}

func TestCleanHidesPassword(t *testing.T) {
	pw := strings.Repeat("ab", 6) + "-xyz"
	c := &Client{cfg: Config{Password: pw}}
	err := c.clean("smtp send", errors.New("535 auth failed for "+pw))
	if strings.Contains(err.Error(), pw) || !strings.Contains(err.Error(), redacted) {
		t.Errorf("password leaked: %v", err)
	}
}

func TestCleanNameDropsLineBreaks(t *testing.T) {
	if got := cleanName("Ana\r\nBcc: x@example.org"); strings.ContainsAny(got, "\r\n") {
		t.Errorf("cleanName = %q", got)
	}
}
