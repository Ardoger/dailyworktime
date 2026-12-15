package render

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"testing"
	"time"
)

// TestCaptureReal renders German's page with the real browser. It needs
// CHROMIUM_PATH (the project suite points it at Edge on Windows).
func TestCaptureReal(t *testing.T) {
	path := os.Getenv("CHROMIUM_PATH")
	if path == "" {
		t.Skip("CHROMIUM_PATH not set")
	}
	b := NewBrowser(path, false, 60*time.Second)
	t.Cleanup(b.Close)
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
