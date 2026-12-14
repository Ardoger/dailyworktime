package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionIgnoresInvalidConfig(t *testing.T) {
	t.Setenv("SMTP_PORT", "not-a-port")
	var out, errOut bytes.Buffer
	if code := run([]string{"version"}, &out, &errOut); code != 0 {
		t.Errorf("version with invalid config = %d (stderr %q)", code, errOut.String())
	}
	if code := run([]string{"migrate", "status"}, &out, &errOut); code != 1 {
		t.Errorf("migrate with invalid config = %d, want 1", code)
	}
}

func TestRunDispatch(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"version"}, &out, &errOut); code != 0 || !strings.HasPrefix(out.String(), "dailyworktime ") {
		t.Errorf("version = %d, %q (stderr %q)", code, out.String(), errOut.String())
	}

	errOut.Reset()
	if code := run([]string{"bogus"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown command") {
		t.Errorf("bogus = %d, %q", code, errOut.String())
	}

	errOut.Reset()
	if code := run(nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "migrate up|status") {
		t.Errorf("no args = %d, %q", code, errOut.String())
	}
}
