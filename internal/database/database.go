package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
	_ "github.com/mattn/go-sqlite3"
)

// wal + synchronous=normal: no fsync per commit
const dsn = "file:steady.db?_foreign_keys=on&_journal_mode=WAL&_synchronous=NORMAL"

type Database struct {
	DB *sql.DB

	insertCheck *sql.Stmt
}

func NewDatabase(ctx context.Context) (Database, error) {
	db, err := open(ctx)
	if err != nil {
		return Database{}, err
	}

	if err := createTables(ctx, db); err != nil {
		db.Close()
		return Database{}, err
	}

	insertCheck, err := db.PrepareContext(ctx, insertCheckQuery)
	if err != nil {
		db.Close()
		return Database{}, err
	}

	return Database{
		DB:          db,
		insertCheck: insertCheck,
	}, nil
}

func (db Database) Close() error {
	return errors.Join(db.insertCheck.Close(), db.DB.Close())
}

func (db Database) SyncMonitors(ctx context.Context, monitors []monitor.Monitor) ([]monitor.Monitor, error) {
	tx, err := db.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UnixMilli()

	for i := range monitors {
		if err := tx.QueryRowContext(ctx, syncMonitorQuery, monitors[i].Name, monitors[i].URL, now).
			Scan(&monitors[i].ID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return monitors, nil
}

func (db Database) SaveCheck(
	ctx context.Context,
	monitorID int64,
	success bool,
	statusCode *int,
	latencyMs int64,
	checkErr error,
) error {
	now := time.Now().UnixMilli()

	successInt := 0
	if success {
		successInt = 1
	}

	var checkError any
	if checkErr != nil {
		checkError = checkErr.Error()
	}

	if _, err := db.insertCheck.ExecContext(
		ctx,
		monitorID,
		successInt,
		statusCode,
		latencyMs,
		checkError,
		now,
	); err != nil {
		return err
	}

	return nil
}

func open(ctx context.Context) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}

func createTables(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, createTablesQuery)

	return err
}
