package render

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

const (
	// DefaultCaptureTimeout bounds one capture, browser start included.
	DefaultCaptureTimeout = 30 * time.Second
	// initialHeight is the viewport height before the full-page capture
	// measures the content.
	initialHeight = 900
)

// Browser captures pages with one headless Chromium shared by every capture:
// it starts on the first one and again after a failure. Each capture runs in
// its own tab with a timeout and no network: the page is set from memory and
// every request the tab tries is refused.
type Browser struct {
	opts    []chromedp.ExecAllocatorOption
	timeout time.Duration

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

// NewBrowser prepares a browser at execPath (CHROMIUM_PATH; empty looks for
// Chrome or Chromium in the usual places). Nothing starts until the first
// capture. timeout <= 0 uses DefaultCaptureTimeout.
//
// noSandbox (CHROMIUM_NO_SANDBOX) turns off Chromium's own sandbox. Only the
// Docker image sets it: Docker's default seccomp profile blocks the user
// namespaces the sandbox needs, so there the container (unprivileged user,
// default seccomp, no capabilities) is the boundary. The pages are always
// server-made HTML without scripts and with every network request refused.
func NewBrowser(execPath string, noSandbox bool, timeout time.Duration) *Browser {
	if timeout <= 0 {
		timeout = DefaultCaptureTimeout
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("disable-component-update", true),
		chromedp.Flag("disable-domain-reliability", true),
		// Docker gives /dev/shm only 64 MB by default: use the temp dir.
		chromedp.Flag("disable-dev-shm-usage", true),
	)
	if noSandbox {
		opts = append(opts, chromedp.NoSandbox)
	}
	if execPath != "" {
		opts = append(opts, chromedp.ExecPath(execPath))
	}
	return &Browser{opts: opts, timeout: timeout}
}

// start returns the running browser, starting it if needed.
func (b *Browser) start(ctx context.Context) (context.Context, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx != nil && b.ctx.Err() == nil {
		return b.ctx, nil
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), b.opts...)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	cancel := func() { cancelBrowser(); cancelAlloc() }

	// The browser outlives this call; only the start is bounded.
	done := make(chan error, 1)
	go func() { done <- chromedp.Run(browserCtx) }()
	select {
	case err := <-done:
		if err != nil {
			cancel()
			return nil, fmt.Errorf("start browser: %w", err)
		}
	case <-ctx.Done():
		cancel()
		return nil, fmt.Errorf("start browser: %w", ctx.Err())
	}
	b.ctx, b.cancel = browserCtx, cancel
	return browserCtx, nil
}

// reset stops the browser so the next capture starts a fresh one.
func (b *Browser) reset(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx == ctx && b.cancel != nil {
		b.cancel()
		b.ctx, b.cancel = nil, nil
	}
}

// Close stops the browser.
func (b *Browser) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		b.cancel()
		b.ctx, b.cancel = nil, nil
	}
}

// Capture renders html in a new tab Width pixels wide and returns the PNG of
// the whole page.
func (b *Browser) Capture(ctx context.Context, html []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	browserCtx, err := b.start(ctx)
	if err != nil {
		return nil, err
	}
	tab, closeTab := chromedp.NewContext(browserCtx)
	defer closeTab()
	// The tab follows the caller's deadline and cancellation.
	stop := context.AfterFunc(ctx, closeTab)
	defer stop()

	// Nothing is loaded from the network: the document is set from memory,
	// so every request the tab makes (an image, a font, a link) is refused.
	chromedp.ListenTarget(tab, func(ev any) {
		if e, ok := ev.(*fetch.EventRequestPaused); ok {
			go func() { _ = chromedp.Run(tab, fetch.FailRequest(e.RequestID, network.ErrorReasonBlockedByClient)) }()
		}
	})

	var png []byte
	err = chromedp.Run(tab,
		fetch.Enable(),
		chromedp.EmulateViewport(Width, initialHeight),
		chromedp.Navigate("about:blank"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			tree, err := page.GetFrameTree().Do(ctx)
			if err != nil {
				return err
			}
			return page.SetDocumentContent(tree.Frame.ID, string(html)).Do(ctx)
		}),
		// Quality 100 asks for a PNG of the full page.
		chromedp.FullScreenshot(&png, 100),
	)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = errors.Join(err, ctxErr)
		}
		// A browser that failed once may be gone: start a new one next time.
		b.reset(browserCtx)
		return nil, fmt.Errorf("capture page: %w", err)
	}
	return png, nil
}
