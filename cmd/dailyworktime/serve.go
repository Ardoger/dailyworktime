package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/config"
	"github.com/Ardoger/dailyworktime/internal/httpapi"
	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/jobs"
	"github.com/Ardoger/dailyworktime/internal/mail"
	"github.com/Ardoger/dailyworktime/internal/ocr"
	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/telegram"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

const shutdownTimeout = 15 * time.Second

func runServe(ctx context.Context, cfg config.Config, args []string, _ io.Writer) error {
	if len(args) > 0 {
		return errors.New("serve takes no arguments")
	}
	if err := cfg.ValidateServe(); err != nil {
		return err
	}
	slog.InfoContext(ctx, "starting", "version", versionString(), "config", cfg)

	// The originals live here, outside anything the server serves (it only
	// serves the embedded UI); os.Root confines every write to this tree.
	if err := os.MkdirAll(cfg.StorageDir, 0o700); err != nil {
		return fmt.Errorf("create STORAGE_DIR: %w", err)
	}
	storage, err := os.OpenRoot(cfg.StorageDir)
	if err != nil {
		return fmt.Errorf("open STORAGE_DIR: %w", err)
	}
	defer func() { _ = storage.Close() }()

	// The pool connects lazily: the server starts even while Postgres is down
	// and /api/health answers 503 until it is back.
	pool, err := store.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Ping(ctx, pool); err != nil {
		slog.WarnContext(ctx, "database unreachable at startup", "error", err)
	}

	reader, err := textReader(ctx, cfg)
	if err != nil {
		return err
	}

	st := store.New(pool)
	// One headless Chromium, started on the first image, renders the PNGs
	// under STORAGE_DIR/renders. Without CHROMIUM_PATH chromedp looks for
	// Chrome or Chromium in the usual places.
	if cfg.ChromiumNoSandbox {
		slog.WarnContext(ctx, "CHROMIUM_NO_SANDBOX=true: Chromium runs without its sandbox; the container is the boundary")
	}
	browser := render.NewBrowser(cfg.ChromiumPath, cfg.ChromiumNoSandbox, render.DefaultCaptureTimeout)
	defer browser.Close()
	renders := render.NewService(st, browser, storage, slog.Default())
	// The Telegram client exists before the queue: the deliver job sends the
	// PNGs through it. It only connects once startTelegram runs it.
	var tgClient *telegram.APIClient
	jobCfg := jobs.Config{Store: st, Originals: storage, Reader: reader, Renderer: renders, Logger: slog.Default()}
	if cfg.TelegramBotToken != "" {
		tgClient = telegram.NewAPIClient(cfg.TelegramBotToken, slog.Default())
		jobCfg.Sender = tgClient
	}
	// Without SMTP_HOST the e-mail channel is off (mail.New logs it); a nil
	// *mail.Client must not become a non-nil Mailer.
	mailer, err := mail.New(mail.Config{
		Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom,
	}, slog.Default())
	if err != nil {
		return err
	}
	// The recovery links go through the same SMTP client; without it the
	// CLI reset-password is the only way to reset an admin password.
	var resetSender mail.Sender
	if mailer != nil {
		jobCfg.Mailer = mailer
		resetSender = mailer
	}
	recovery := auth.NewRecovery(auth.RecoveryConfig{
		Repo: st, Sender: resetSender, PublicURL: cfg.PublicURL, Logger: slog.Default(),
	})
	queue, err := jobs.New(pool, jobCfg)
	if err != nil {
		return err
	}
	var tbot *telegram.Bot
	var links httpapi.LinkNotifier
	if tgClient != nil {
		tbot = telegram.New(telegram.Config{
			Client:    tgClient,
			Store:     st,
			Uploads:   intake.New(st, queue.EnqueueExtract, storage, nil, slog.Default()),
			SKUs:      intake.NewSKUs(st, storage, nil, slog.Default()),
			Renders:   renders,
			PublicURL: cfg.PublicURL,
			Logger:    slog.Default(),
		})
		links = tbot
	}
	// The Login Widget answers are signed with the bot token: without it
	// /entrar hides the Telegram button and nobody signs in that way.
	tgLogin := httpapi.TelegramLogin{
		BotToken:    cfg.TelegramBotToken,
		BotUsername: cfg.TelegramBotUsername,
		MaxAge:      cfg.TelegramLoginMaxAge,
		Links:       st,
	}
	handler := httpapi.NewRouter(httpapi.Deps{
		Logger:         slog.Default(),
		DB:             pool,
		HTTPS:          cfg.HTTPS(),
		Auth:           auth.New(st),
		Recovery:       recovery,
		Config:         st,
		CSRFKey:        []byte(cfg.SessionSecret),
		TrustedProxies: cfg.TrustedProxies,
		Jobs:           queue,
		Storage:        storage,
		Renders:        renders,
		Links:          links,
		Telegram:       tgLogin,
	})
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}

	// The signal context only triggers the orderly stop below: cancelling the
	// context River starts with would abort the running jobs.
	if err := queue.Start(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	botDone := startTelegram(ctx, tgClient, tbot)
	errc := make(chan error, 1)
	go func() {
		slog.InfoContext(ctx, "listening", "addr", cfg.HTTPAddr, "public_url", cfg.PublicURL)
		errc <- srv.ListenAndServe()
	}()

	var serveErr error
	select {
	case err := <-errc:
		serveErr = fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if serveErr == nil {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			serveErr = fmt.Errorf("shutdown: %w", err)
		} else if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr = fmt.Errorf("http server: %w", err)
		}
	}
	// Running jobs get what is left of the shutdown time; River retries the
	// ones it has to cancel on the next start.
	if err := queue.Stop(shutdownCtx); err != nil {
		serveErr = errors.Join(serveErr, err)
	}
	// The bot stops polling with ctx; wait for the update in hand, if any.
	select {
	case <-botDone:
	case <-shutdownCtx.Done():
	}
	// Recovery e-mails on their way get what is left too.
	recoveryDone := make(chan struct{})
	go func() {
		recovery.Wait()
		close(recoveryDone)
	}()
	select {
	case <-recoveryDone:
	case <-shutdownCtx.Done():
	}
	if serveErr != nil {
		return serveErr
	}
	slog.Info("stopped")
	return nil
}

// startTelegram runs the bot on long polling when there is one (it exists
// only with TELEGRAM_BOT_TOKEN) and returns a channel closed once it stopped
// (at once without a bot). Images sent to the bot go through the same intake
// as the web uploads.
func startTelegram(ctx context.Context, client *telegram.APIClient, tbot *telegram.Bot) <-chan struct{} {
	done := make(chan struct{})
	if client == nil {
		slog.InfoContext(ctx, "TELEGRAM_BOT_TOKEN not set: the Telegram bot is off")
		close(done)
		return done
	}
	go func() {
		defer close(done)
		client.Run(ctx, tbot.Handle)
	}()
	return done
}

// textReader picks who reads the image text: Claude only when TEXT_READER is
// claude and there is an API key, else the local OCR. Without Tesseract the
// server still starts; each upload then reaches the review with a clear
// warning and the admin captures the text.
func textReader(ctx context.Context, cfg config.Config) (vision.Reader, error) {
	if cfg.TextReader == config.TextReaderClaude {
		if cfg.AnthropicAPIKey != "" {
			return vision.New(vision.Options{APIKey: cfg.AnthropicAPIKey, Model: cfg.ClaudeModel})
		}
		slog.WarnContext(ctx, "TEXT_READER=claude without ANTHROPIC_API_KEY: using the local OCR")
	}
	r := ocr.New(ocr.Options{Path: cfg.TesseractPath})
	if err := r.Err(); err != nil {
		slog.WarnContext(ctx, "OCR unavailable: uploads will not have their text read until Tesseract is installed", "error", err)
	}
	return r, nil
}
