package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

func NewServer(cfg config.Config, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}

func Run() error {
	cfg, err := config.ReadConfig("config.yaml")
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.NewDatabase(ctx)
	if err != nil {
		return err
	}

	monitors, err := db.SyncMonitors(ctx, cfg.Monitors)
	if err != nil {
		return errors.Join(err, db.DB.Close())
	}

	workerChan := make(chan monitor.Monitor, 1)

	var wg sync.WaitGroup

	sched := scheduler.NewScheduler(ctx, cfg.Interval, monitors, workerChan)

	wg.Add(1)
	go func() {
		defer wg.Done()
		sched.Run()
	}()

	workerPool := worker.NewWorkerPool(ctx, cfg.Timeout, workerChan, db)
	workerPool.Work(&wg)

	srv := NewServer(cfg, api.NewHandler())
	serverErr := make(chan error, 1)

	go func() {
		slog.Info("listening", "addr", srv.Addr)

		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("listen and serve: %w", err)
		}
	}()

	var runErr error

	select {
	case <-ctx.Done():
	case runErr = <-serverErr:
		stop()
	}

	slog.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		runErr = errors.Join(runErr, fmt.Errorf("shut down server: %w", err))
	}

	wg.Wait()

	return errors.Join(runErr, db.DB.Close())
}

func main() {
	if err := Run(); err != nil {
		slog.Error("steady exited", "err", err)
		os.Exit(1)
	}
}
