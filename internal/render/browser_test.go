package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// realBrowser prepares the real browser of CHROMIUM_PATH (the project suite
// points it at Edge on Windows, the CI at the runner's Chrome) and skips the
// test without it.
func realBrowser(t *testing.T) *Browser {
	t.Helper()
	path := os.Getenv("CHROMIUM_PATH")
	if path == "" {
		t.Skip("CHROMIUM_PATH not set")
	}
	b := NewBrowser(path, false, 60*time.Second)
	t.Cleanup(b.Close)
	return b
}

// shortPage is a page lower than the first viewport.
var shortPage = []byte(`<!DOCTYPE html><html><body style="margin:0"><p>hola</p></body></html>`)

// checkCapture captures html and returns the height of a valid PNG of Width.
func checkCapture(ctx context.Context, b *Browser, html []byte) (int, error) {
	data, err := b.Capture(ctx, html)
	if err != nil {
		return 0, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, fmt.Errorf("not a PNG: %w", err)
	}
	if img.Bounds().Dx() != Width {
		return 0, fmt.Errorf("PNG is %d wide, want %d", img.Bounds().Dx(), Width)
	}
	return img.Bounds().Dy(), nil
}

func TestCaptureFullPage(t *testing.T) {
	b := realBrowser(t)
	html := []byte(`<!DOCTYPE html><html><body style="margin:0"><div style="height:3000px;background:#08c"></div></body></html>`)
	height, err := checkCapture(t.Context(), b, html)
	if err != nil {
		t.Fatal(err)
	}
	if height < 3000 {
		t.Errorf("height = %d, want the whole 3000 px page", height)
	}
}

// TestCaptureSendsNoRequests points a page at a local server that would
// answer: nothing may reach it.
func TestCaptureSendsNoRequests(t *testing.T) {
	b := realBrowser(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	html := strings.ReplaceAll(`<!DOCTYPE html><html><head><link rel="stylesheet" href="SRV/x.css"></head>`+
		`<body style="margin:0;background:url(SRV/bg.png)"><img src="SRV/x.png"><iframe src="SRV/frame"></iframe><p>hola</p></body></html>`,
		"SRV", srv.URL)
	for i := range 2 {
		if _, err := checkCapture(t.Context(), b, []byte(html)); err != nil {
			t.Fatalf("capture %d: %v", i+1, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the page made %d requests, want none", n)
	}
}

// TestCaptureStopsWithCaller ends the caller's context before the start,
// during it and during a capture: each one fails soon and the next works.
func TestCaptureStopsWithCaller(t *testing.T) {
	b := realBrowser(t)
	const soon = 15 * time.Second
	fails := func(name string, ctx context.Context, want error) {
		t.Helper()
		began := time.Now()
		_, err := b.Capture(ctx, shortPage)
		if !errors.Is(err, want) {
			t.Errorf("%s: error = %v, want %v", name, err, want)
		}
		if d := time.Since(began); d > soon {
			t.Errorf("%s: took %s", name, d)
		}
	}
	works := func(name string) {
		t.Helper()
		if _, err := checkCapture(t.Context(), b, shortPage); err != nil {
			t.Fatalf("capture after %s: %v", name, err)
		}
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	fails("canceled before the start", canceled, context.Canceled)

	expiring, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	fails("expired during the start", expiring, context.DeadlineExceeded)
	works("an expired start")

	// The browser runs now: these end the capture itself.
	fails("canceled with the browser running", canceled, context.Canceled)
	works("a canceled capture")
	expiring, cancel = context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	fails("expired during the capture", expiring, context.DeadlineExceeded)
	works("an expired capture")
}

func TestCaptureParallel(t *testing.T) {
	b := realBrowser(t)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			want := 1500 + 500*i
			html := fmt.Sprintf(`<!DOCTYPE html><html><body style="margin:0"><div style="height:%dpx"></div></body></html>`, want)
			height, err := checkCapture(t.Context(), b, []byte(html))
			if err != nil || height != want {
				t.Errorf("capture %d: height %d, %v, want %d", i+1, height, err, want)
			}
		})
	}
	wg.Wait()
}

// TestCaptureAfterClose checks that Close leaves neither the process nor
// goroutines behind and that a later capture starts a new browser.
func TestCaptureAfterClose(t *testing.T) {
	b := realBrowser(t)
	before := runtime.NumGoroutine()
	for i := range 2 {
		if _, err := checkCapture(t.Context(), b, shortPage); err != nil {
			t.Fatalf("capture %d: %v", i+1, err)
		}
		process := chromedp.FromContext(b.ctx).Browser.Process()
		if process == nil {
			t.Fatal("no browser process")
		}
		b.Close()
		waitFor(t, "the browser process to end", func() bool {
			// Signal 0 only probes: done once the process has been waited for.
			return errors.Is(process.Signal(syscall.Signal(0)), os.ErrProcessDone)
		})
		waitFor(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// TestNoSandboxOnlyOnRequest starts a fake browser that records its arguments
// and exits: the capture fails and --no-sandbox is there only if asked for.
func TestNoSandboxOnlyOnRequest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake browser is a shell script")
	}
	for _, noSandbox := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "browser")
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$0.args\"\nexit 1\n"
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		b := NewBrowser(path, noSandbox, 10*time.Second)
		t.Cleanup(b.Close)
		if _, err := b.Capture(t.Context(), shortPage); err == nil {
			t.Error("a browser that exits at once captured a page")
		}
		args, err := os.ReadFile(path + ".args")
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(strings.Split(string(args), "\n"), "--no-sandbox"); got != noSandbox {
			t.Errorf("noSandbox %t: --no-sandbox present = %t", noSandbox, got)
		}
	}
}

// TestCaptureReal renders German's page with the real browser.
func TestCaptureReal(t *testing.T) {
	b := realBrowser(t)
	html, err := HTML(germanPage(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := range 2 { // the second capture reuses the browser
		data, err := b.Capture(ctx, html)
		if err != nil {
			t.Fatalf("capture %d: %v", i+1, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("capture %d is not a PNG: %v", i+1, err)
		}
		// Seven rows, a header and a footer are taller than the first viewport.
		if cfg.Width != Width || cfg.Height < 900 {
			t.Fatalf("capture %d is %dx%d, want %d wide and the full page tall", i+1, cfg.Width, cfg.Height, Width)
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("capture %d does not decode: %v", i+1, err)
		}
	}

	// A page asking for external resources still renders: the requests are
	// refused, not waited for.
	external := []byte(`<!DOCTYPE html><html><body style="margin:0"><img src="https://example.invalid/x.png">` +
		`<link rel="stylesheet" href="http://127.0.0.1:9/x.css"><p>hola</p></body></html>`)
	data, err := b.Capture(ctx, external)
	if err != nil {
		t.Fatalf("capture with external resources: %v", err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != Width {
		t.Fatalf("capture with external resources: %+v, %v", cfg, err)
	}
}
