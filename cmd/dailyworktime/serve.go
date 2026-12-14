package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/config"
	"github.com/Ardoger/dailyworktime/internal/httpapi"
	"github.com/Ardoger/dailyworktime/internal/store"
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

	handler := httpapi.NewRouter(httpapi.Deps{
		Logger:         slog.Default(),
		DB:             pool,
		HTTPS:          cfg.HTTPS(),
		Auth:           auth.New(store.New(pool)),
		Config:         store.New(pool),
		CSRFKey:        []byte(cfg.SessionSecret),
		TrustedProxies: cfg.TrustedProxies,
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

	errc := make(chan error, 1)
	go func() {
		slog.InfoContext(ctx, "listening", "addr", cfg.HTTPAddr, "public_url", cfg.PublicURL)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	slog.Info("stopped")
	return nil
}
