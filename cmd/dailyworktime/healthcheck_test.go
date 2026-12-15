package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthURL(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1:8080": "http://127.0.0.1:8080/api/health",
		":8080":          "http://127.0.0.1:8080/api/health",
		"0.0.0.0:9000":   "http://127.0.0.1:9000/api/health",
		"[::]:8080":      "http://[::1]:8080/api/health",
		"[::1]:8080":     "http://[::1]:8080/api/health",
		"app:8080":       "http://app:8080/api/health",
	} {
		if got, err := healthURL(addr); err != nil || got != want {
			t.Errorf("healthURL(%q) = %q, %v; want %q", addr, got, err, want)
		}
	}
	for _, addr := range []string{"", "8080", "127.0.0.1", "127.0.0.1:"} {
		if got, err := healthURL(addr); err == nil {
			t.Errorf("healthURL(%q) = %q, want an error", addr, got)
		}
	}
}

// healthServer answers /api/health with status and returns its HTTP_ADDR.
func healthServer(t *testing.T, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func TestHealthcheck(t *testing.T) {
	// A port nothing listens on: bind one and release it.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	_ = l.Close()

	for name, tc := range map[string]struct {
		addr string
		want int
	}{
		"healthy":        {healthServer(t, http.StatusOK), 0},
		"database down":  {healthServer(t, http.StatusServiceUnavailable), 1},
		"redirect":       {healthServer(t, http.StatusFound), 1},
		"not listening":  {closed, 1},
		"invalid addr":   {"no-port", 1},
		"wildcard local": {"0.0.0.0:" + portOf(t, healthServer(t, http.StatusOK)), 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HTTP_ADDR", tc.addr)
			var out, errOut bytes.Buffer
			if code := run([]string{"healthcheck"}, &out, &errOut); code != tc.want {
				t.Errorf("healthcheck on %s = %d, want %d (stdout %q)", tc.addr, code, tc.want, out.String())
			}
		})
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"healthcheck", "extra"}, &out, &errOut); code != 1 {
		t.Errorf("healthcheck with arguments = %d, want 1", code)
	}
}

func portOf(t *testing.T, addr string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}
