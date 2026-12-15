package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/Ardoger/dailyworktime/internal/config"
)

// healthcheckTimeout bounds the whole check, below the 5 s the Dockerfile's
// HEALTHCHECK gives it.
const healthcheckTimeout = 4 * time.Second

// runHealthcheck asks the local server for GET /api/health and fails unless it
// answers 200. Docker and Compose run it as the container's HEALTHCHECK, so it
// needs no shell or curl in the image.
func runHealthcheck(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	if len(args) > 0 {
		return errors.New("healthcheck takes no arguments")
	}
	url, err := healthURL(cfg.HTTPAddr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	// Only the local server is asked: never follow a redirect elsewhere.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("health: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", res.Status)
	}
	_, err = fmt.Fprintln(stdout, "ok")
	return err
}

// healthURL is the /api/health URL of the server listening on addr
// (HTTP_ADDR); an empty or unspecified host is reached through loopback.
func healthURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return "", fmt.Errorf("HTTP_ADDR %q is not host:port", addr)
	}
	if ip, err := netip.ParseAddr(host); host == "" || (err == nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
		if err == nil && ip.Is6() && !ip.Is4In6() {
			host = "::1"
		}
	}
	return "http://" + net.JoinHostPort(host, port) + "/api/health", nil
}
