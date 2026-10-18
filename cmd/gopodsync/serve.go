package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/buildinfo"
	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/web"
)

func newLogger(cfg *config.Config) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel)) // validated by config
	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// setup loads config, the logger and the database shared by most subcommands.
func setup(ctx context.Context) (*config.Config, *slog.Logger, *db.DB, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	log := newLogger(cfg)
	slog.SetDefault(log)
	d, err := db.Open(ctx, cfg.DBFile, db.Options{JournalMode: cfg.SQLiteJournalMode})
	if err != nil {
		return nil, nil, nil, err
	}
	return cfg, log, d, nil
}

func runServe(ctx context.Context, _ []string) error {
	cfg, log, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           web.New(cfg, d, log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	var bg sync.WaitGroup
	defer bg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bg.Go(func() { auth.NewSessions(d).RunSweeper(ctx, time.Hour, log) })

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Listen, "version", buildinfo.Version)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
