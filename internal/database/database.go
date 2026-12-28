package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/hyssedev/steady/internal/monitor"
)

// wal + synchronous=normal: no fsync per commit
const pragmas = "_foreign_keys=on&_journal_mode=WAL&_synchronous=NORMAL"

const dayMs = int64(24 * time.Hour / time.Millisecond)

type Database struct {
	db          *sql.DB
	insertCheck *sql.Stmt
	upsertDay   *sql.Stmt
}

func Open(ctx context.Context, path string) (Database, error) {
	db, err := connect(ctx, path)
	if err != nil {
		return Database{}, err
	}

	if _, err = db.ExecContext(ctx, createTablesQuery); err != nil {
		return Database{}, errors.Join(fmt.Errorf("create tables: %w", err), db.Close())
	}

	if err = rebuildDailyStatsIfBehind(ctx, db); err != nil {
		return Database{}, errors.Join(err, db.Close())
	}

	insertCheck, err := db.PrepareContext(ctx, insertCheckQuery)
	if err != nil {
		return Database{}, errors.Join(fmt.Errorf("prepare insert check: %w", err), db.Close())
	}

	upsertDay, err := db.PrepareContext(ctx, upsertDailyStatsQuery)
	if err != nil {
		return Database{}, errors.Join(fmt.Errorf("prepare upsert daily stats: %w", err), db.Close())
	}

	return Database{
		db:          db,
		insertCheck: insertCheck,
		upsertDay:   upsertDay,
	}, nil
}

func (d Database) Close() error {
	return errors.Join(d.insertCheck.Close(), d.upsertDay.Close(), d.db.Close())
}

func rebuildDailyStatsIfBehind(ctx context.Context, db *sql.DB) error {
	var behind bool
	if err := db.QueryRowContext(ctx, dailyStatsBehindQuery, dayMs, math.MaxInt64).Scan(&behind); err != nil {
		return fmt.Errorf("check daily stats: %w", err)
	}

	if !behind {
		return nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rebuild daily stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, clearDailyStatsQuery); err != nil {
		return fmt.Errorf("clear daily stats: %w", err)
	}

	if _, err := tx.ExecContext(ctx, rebuildDailyStatsQuery, dayMs); err != nil {
		return fmt.Errorf("rebuild daily stats: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit rebuild daily stats: %w", err)
	}

	return nil
}

// SyncMonitors upserts the monitors and returns copies with their ids set.
func (d Database) SyncMonitors(ctx context.Context, monitors []monitor.Monitor) ([]monitor.Monitor, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin sync: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, deactivateMonitorsQuery); err != nil {
		return nil, fmt.Errorf("deactivate monitors: %w", err)
	}

	synced := slices.Clone(monitors)
	now := time.Now().UnixMilli()

	for i := range synced {
		if err := tx.QueryRowContext(ctx, syncMonitorQuery, synced[i].Name, synced[i].URL, now, i).
			Scan(&synced[i].ID); err != nil {
			return nil, fmt.Errorf("sync monitor %q: %w", synced[i].Name, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit sync: %w", err)
	}

	return synced, nil
}

// SaveChecks stores all results in one transaction, so either every result is saved or none.
func (d Database) SaveChecks(ctx context.Context, results []monitor.CheckResult) error {
	if len(results) == 0 {
		return nil
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin save checks: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	insert := tx.StmtContext(ctx, d.insertCheck)
	defer func() { _ = insert.Close() }()

	upsert := tx.StmtContext(ctx, d.upsertDay)
	defer func() { _ = upsert.Close() }()

	for i := range results {
		if err := saveResult(ctx, insert, upsert, &results[i]); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit save checks: %w", err)
	}

	return nil
}

// keeps rows small in the clustered checks table; the page only shows short reasons
const maxErrorBytes = 200

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}

	return s[:n]
}

// the daily counts are only bumped for a stored check, so an ignored duplicate is not counted twice
func saveResult(ctx context.Context, insert, upsert *sql.Stmt, r *monitor.CheckResult) error {
	stored, err := insertResult(ctx, insert, r)
	if err != nil || !stored {
		return err
	}

	var failed int64
	if !r.Success {
		failed = 1
	}

	if _, err := upsert.ExecContext(ctx, r.MonitorID, r.CheckedAt.UnixMilli()/dayMs, failed); err != nil {
		return fmt.Errorf("save daily stats: %w", err)
	}

	return nil
}

func insertResult(ctx context.Context, stmt *sql.Stmt, r *monitor.CheckResult) (bool, error) {
	var status, errText any

	if r.StatusCode != 0 {
		status = r.StatusCode
	}

	if r.Err != nil {
		errText = truncate(r.Err.Error(), maxErrorBytes)
	}

	res, err := stmt.ExecContext(
		ctx,
		r.MonitorID,
		r.Success,
		status,
		r.LatencyMs,
		errText,
		r.CheckedAt.UnixMilli(),
	)
	if err != nil {
		return false, fmt.Errorf("save check: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("save check: %w", err)
	}

	return n > 0, nil
}

func (d Database) ListStatuses(ctx context.Context) ([]monitor.Status, error) {
	rows, err := d.db.QueryContext(ctx, listStatusesQuery)
	if err != nil {
		return nil, fmt.Errorf("list statuses: %w", err)
	}
	defer func() { _ = rows.Close() }()

	statuses := []monitor.Status{}

	for rows.Next() {
		var (
			s         monitor.Status
			success   sql.NullBool
			code      sql.NullInt64
			latency   sql.NullInt64
			errText   sql.NullString
			checkedAt sql.NullInt64
		)

		err = rows.Scan(&s.ID, &s.Name, &s.URL, &success, &code, &latency, &errText, &checkedAt)
		if err != nil {
			return nil, fmt.Errorf("scan status: %w", err)
		}

		if checkedAt.Valid {
			s.LastCheckedAt = time.UnixMilli(checkedAt.Int64)
			s.LastSuccess = success.Bool
			s.LastStatusCode = int(code.Int64)
			s.LastLatencyMs = latency.Int64
			s.LastError = errText.String
		}

		statuses = append(statuses, s)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("list statuses: %w", err)
	}

	return statuses, nil
}

// deleting in batches keeps each write short, so check writes are not blocked behind a large cleanup
const deleteBatchSize = 5000

func (d Database) DeleteBefore(ctx context.Context, before time.Time) (int64, error) {
	deleted, err := d.deleteChecksBefore(ctx, before, deleteBatchSize)
	if err != nil {
		return deleted, err
	}

	if _, err := d.db.ExecContext(ctx, deleteOldDailyStatsQuery, before.UnixMilli()/dayMs); err != nil {
		return deleted, fmt.Errorf("delete old daily stats: %w", err)
	}

	return deleted, nil
}

func (d Database) deleteChecksBefore(ctx context.Context, before time.Time, batchSize int64) (int64, error) {
	var total int64

	for {
		res, err := d.db.ExecContext(ctx, deleteOldChecksQuery, before.UnixMilli(), batchSize)
		if err != nil {
			return total, fmt.Errorf("delete old checks: %w", err)
		}

		n, err := res.RowsAffected()
		if err != nil {
			return total, fmt.Errorf("delete old checks: %w", err)
		}

		total += n
		if n < batchSize {
			return total, nil
		}
	}
}

func (d Database) DailyStats(ctx context.Context, since time.Time) ([]monitor.DayStats, error) {
	rows, err := d.db.QueryContext(ctx, dailyStatsQuery, since.UnixMilli()/dayMs)
	if err != nil {
		return nil, fmt.Errorf("daily stats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	stats := []monitor.DayStats{}

	for rows.Next() {
		var (
			s   monitor.DayStats
			day int64
		)

		if err = rows.Scan(&s.MonitorID, &day, &s.Checks, &s.Failed); err != nil {
			return nil, fmt.Errorf("scan daily stats: %w", err)
		}

		s.Day = time.UnixMilli(day * dayMs).UTC()
		stats = append(stats, s)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("daily stats: %w", err)
	}

	return stats, nil
}

func connect(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?"+pragmas)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("ping database: %w", err), db.Close())
	}

	return db, nil
}
