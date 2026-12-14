package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/telaio/telaio/internal/api"
	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/downloader"
	"github.com/telaio/telaio/internal/engine"
	"github.com/telaio/telaio/internal/media"
	"github.com/telaio/telaio/internal/security"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
)

// Injected at build time via `-ldflags="-X main.version=v0.1.0"`.
var version = "v0.1.0"

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "-version" || arg == "--version" {
			fmt.Println(version)
			return
		}
		if arg == "-h" || arg == "--help" {
			fmt.Fprintf(os.Stderr, "telaio %s — Bare-metal WebUI for sfumato-ai/tela\n\nUsage:\n  telaio [flags]\n\nFlags:\n", version)
			config.PrintUsage(os.Stderr)
			return
		}
	}
	api.SetVersion(version)
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "telaio: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Parse(os.Args[1:], os.Getenv)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = st.Close() }()

	if recovered, err := st.RecoverInterruptedJobs(ctx); err != nil {
		logger.Warn("failed to recover interrupted jobs", "err", err)
	} else if recovered > 0 {
		logger.Info("recovered interrupted jobs from prior shutdown", "count", recovered)
	}

	auth, err := security.NewAuthenticator(cfg.Token)
	if err != nil {
		return fmt.Errorf("init auth: %w", err)
	}

	if !cfg.IsLoopbackListen() && !auth.Enabled() {
		logger.Warn("listening on non-loopback address without --token / TELAIO_TOKEN", "listen", cfg.Listen)
	}

	hub := sse.NewHub()

	var base engine.Backend
	modeLabel := "live"
	if cfg.Mock {
		base = engine.NewMockBackend(cfg, hub)
		modeLabel = "mock:" + cfg.MockProfile
	} else {
		base = engine.NewLiveBackend(cfg, hub)
	}
	sup := engine.NewSupervisor(cfg, hub, base, nil)
	defer func() { _ = sup.Close() }()

	jobs := engine.NewJobManager(cfg, st, hub, sup)
	defer jobs.Close()

	mediaMgr := media.NewManager(cfg, st, nil)
	go mediaMgr.StartJanitor(ctx)

	dlMgr := downloader.NewManager(cfg, st, hub, &downloader.Config{
		OnComplete: func(c context.Context) {
			_, _ = sup.Diagnose(c, true)
		},
	})
	defer dlMgr.Close()

	srv := api.NewServer(cfg, st, auth, hub, sup, jobs, mediaMgr, dlMgr, logger)
	httpSrv := srv.NewHTTPServer()

	go srv.StartTelemetryLoop(ctx)

	logger.Info("telaio starting",
		"version", api.Version,
		"listen", cfg.Listen,
		"mode", modeLabel,
		"auth", auth.Enabled(),
		"models_dir", cfg.ModelsDir,
		"data_dir", cfg.DataDir,
	)

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining server")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			return fmt.Errorf("http shutdown: %w", err)
		}
		return nil
	}
}
