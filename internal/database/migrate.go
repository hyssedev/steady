package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"
)

const userVersionQuery = `PRAGMA user_version;`

const hasTablesQuery = `SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table');`

// index i moves a database from version i to i+1; append new steps, never edit old ones
func migrations() []string {
	return []string{schemaV1Query}
}

func migrate(ctx context.Context, db *sql.DB, steps []string, log *slog.Logger) error {
	var version int
	if err := db.QueryRowContext(ctx, userVersionQuery).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	if version > len(steps) {
		return fmt.Errorf("database schema is version %d, this build only knows up to %d", version, len(steps))
	}

	if version == len(steps) {
		return nil
	}

	if version == 0 {
		var hasTables bool
		if err := db.QueryRowContext(ctx, hasTablesQuery).Scan(&hasTables); err != nil {
			return fmt.Errorf("look for tables: %w", err)
		}

		if hasTables {
			return errors.New("database has tables but no schema version, it was made by an older build")
		}
	}

	log.InfoContext(ctx, "migrating database", "from", version, "to", len(steps))

	start := time.Now()
	if err := runSteps(ctx, db, steps, version); err != nil {
		return err
	}

	log.InfoContext(ctx, "database migrated", "version", len(steps), "took", time.Since(start))

	return nil
}

func runSteps(ctx context.Context, db *sql.DB, steps []string, from int) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for i := from; i < len(steps); i++ {
		if _, err := tx.ExecContext(ctx, steps[i]); err != nil {
			return fmt.Errorf("migrate to version %d: %w", i+1, err)
		}
	}

	// pragmas take no parameters
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(len(steps))); err != nil {
		return fmt.Errorf("set schema version: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}

	return nil
}
