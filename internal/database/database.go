package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
	_ "github.com/mattn/go-sqlite3"
)

// wal + synchronous=normal: no fsync per commit
const pragmas = "_foreign_keys=on&_journal_mode=WAL&_synchronous=NORMAL"

type Database struct {
	db          *sql.DB
	insertCheck *sql.Stmt
}

func Open(ctx context.Context, path string) (Database, error) {
	db, err := connect(ctx, path)
	if err != nil {
		return Database{}, err
	}

	if _, err := db.ExecContext(ctx, createTablesQuery); err != nil {
		return Database{}, errors.Join(fmt.Errorf("create tables: %w", err), db.Close())
	}

	insertCheck, err := db.PrepareContext(ctx, insertCheckQuery)
	if err != nil {
		return Database{}, errors.Join(fmt.Errorf("prepare insert check: %w", err), db.Close())
	}

	return Database{
		db:          db,
		insertCheck: insertCheck,
	}, nil
}

func (d Database) Close() error {
	return errors.Join(d.insertCheck.Close(), d.db.Close())
}

// SyncMonitors upserts the monitors and returns copies with their ids set.
func (d Database) SyncMonitors(ctx context.Context, monitors []monitor.Monitor) ([]monitor.Monitor, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin sync: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	synced := slices.Clone(monitors)
	now := time.Now().UnixMilli()

	for i := range synced {
		if err := tx.QueryRowContext(ctx, syncMonitorQuery, synced[i].Name, synced[i].URL, now).
			Scan(&synced[i].ID); err != nil {
			return nil, fmt.Errorf("sync monitor %q: %w", synced[i].Name, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit sync: %w", err)
	}

	return synced, nil
}

func (d Database) SaveCheck(ctx context.Context, r monitor.CheckResult) error {
	var status, errText any

	if r.StatusCode != 0 {
		status = r.StatusCode
	}

	if r.Err != nil {
		errText = r.Err.Error()
	}

	if _, err := d.insertCheck.ExecContext(
		ctx,
		r.MonitorID,
		r.Success,
		status,
		r.LatencyMs,
		errText,
		r.CheckedAt.UnixMilli(),
	); err != nil {
		return fmt.Errorf("save check: %w", err)
	}

	return nil
}

func connect(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", "file:"+path+"?"+pragmas)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("ping database: %w", err), db.Close())
	}

	return db, nil
}
