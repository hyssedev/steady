package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/hyssedev/steady/internal/api"
	"github.com/hyssedev/steady/internal/config"
	"github.com/hyssedev/steady/internal/database"
	"github.com/hyssedev/steady/internal/monitor"
	"github.com/hyssedev/steady/internal/scheduler"
	"github.com/hyssedev/steady/internal/worker"
)

const (
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 10 * time.Second
	workerCount       = 3
)

func NewServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}

func Run() error {
	cfg, err := config.ReadConfig("config.yaml")
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// bind first so a taken port fails before anything starts
	var lc net.ListenConfig

	ln, err := lc.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Listen, err)
	}

	defer func() { _ = ln.Close() }()

	db, err := database.Open(ctx, cfg.Database)
	if err != nil {
		return err
	}

	monitors, err := db.SyncMonitors(ctx, cfg.Monitors)
	if err != nil {
		return errors.Join(err, db.Close())
	}

	workerChan := make(chan monitor.Monitor, 1)

	var wg sync.WaitGroup

	sched := scheduler.New(cfg.Interval, monitors, workerChan)
	wg.Go(func() { sched.Run(ctx) })

	workerPool := worker.New(workerCount, cfg.Timeout, workerChan, db, logger)
	wg.Go(func() { workerPool.Run(ctx) })

	srv := NewServer(api.NewHandler())
	serverErr := make(chan error, 1)

	go func() {
		logger.Info("listening", "addr", ln.Addr().String())

		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("serve: %w", err)
		}
	}()

	var runErr error

	select {
	case <-ctx.Done():
	case runErr = <-serverErr:
		stop()
	}

	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("shut down server: %w", err))
	}

	wg.Wait()

	return errors.Join(runErr, db.Close())
}

func main() {
	if err := Run(); err != nil {
		slog.Error("steady exited", "err", err)
		os.Exit(1)
	}
}
