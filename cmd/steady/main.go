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
)

func NewServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}

func Run(logger *slog.Logger, level *slog.LevelVar) error {
	cfg, err := config.ReadConfig("config.yaml")
	if err != nil {
		return err
	}

	level.Set(cfg.LogLevel)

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

	handler, err := api.NewHandler(logger, db, cfg.Interval)
	if err != nil {
		return errors.Join(err, db.Close())
	}

	logger.Info("starting",
		"monitors", len(monitors),
		"interval", cfg.Interval,
		"timeout", cfg.Timeout,
		"workers", cfg.Workers,
		"database", cfg.Database,
	)

	workerChan := make(chan monitor.Monitor, 1)

	var wg sync.WaitGroup

	// the scheduler stops on signal and closes the channel, the workers then finish their running checks;
	// their own context is only cancelled if that takes longer than the shutdown timeout
	workerCtx, cancelWorkers := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWorkers()

	sched := scheduler.New(cfg.Interval, monitors, workerChan)
	wg.Go(func() { sched.Run(ctx) })

	// bounded so a slow disk applies backpressure to the workers instead of growing memory
	resultChan := make(chan monitor.CheckResult, cfg.Workers*worker.DefaultBatchSize)

	writer := worker.NewWriter(worker.DefaultBatchSize, worker.DefaultFlushInterval, resultChan, db, logger)
	wg.Go(writer.Run)

	workerPool := worker.New(cfg.Workers, cfg.Timeout, workerChan, resultChan, logger)
	wg.Go(func() { workerPool.Run(workerCtx) })

	srv := NewServer(handler)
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

	shutdownStart := time.Now()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("shut down server: %w", err))
	}

	stopBackstop := context.AfterFunc(shutdownCtx, cancelWorkers)

	wg.Wait()
	stopBackstop()

	closeErr := db.Close()

	logger.Info("stopped", "took", time.Since(shutdownStart))

	return errors.Join(runErr, closeErr)
}

func main() {
	var level slog.LevelVar

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: &level}))

	if err := Run(logger, &level); err != nil {
		logger.Error("steady exited", "err", err)
		os.Exit(1)
	}
}
