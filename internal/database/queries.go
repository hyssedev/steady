package database

const createTablesQuery = `
		CREATE TABLE IF NOT EXISTS monitors (
			id         INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			url        TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL,
			active     INTEGER NOT NULL DEFAULT 1,
			position   INTEGER NOT NULL DEFAULT 0
		) STRICT;

		-- clustered on (monitor_id, checked_at): rows are stored once, in the order every query reads them
		CREATE TABLE IF NOT EXISTS checks (
			monitor_id  INTEGER NOT NULL REFERENCES monitors(id),
			checked_at  INTEGER NOT NULL,
			success     INTEGER NOT NULL,
			status_code INTEGER,
			latency_ms  INTEGER NOT NULL,
			error       TEXT,
			PRIMARY KEY (monitor_id, checked_at)
		) STRICT, WITHOUT ROWID;

		CREATE TABLE IF NOT EXISTS daily_stats (
			monitor_id INTEGER NOT NULL REFERENCES monitors(id),
			day        INTEGER NOT NULL,
			checks     INTEGER NOT NULL,
			failed     INTEGER NOT NULL,
			PRIMARY KEY (monitor_id, day)
		) STRICT, WITHOUT ROWID;`

// a monitor removed from the config keeps its row and history, so adding its url back brings them back
const deactivateMonitorsQuery = `UPDATE monitors SET active = 0;`

const syncMonitorQuery = `
		INSERT INTO monitors (name, url, created_at, position)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET name = excluded.name, active = 1, position = excluded.position
		RETURNING id;`

const insertCheckQuery = `
		INSERT INTO checks (
			monitor_id,
			success,
			status_code,
			latency_ms,
			error,
			checked_at
		)
		VALUES (?, ?, ?, ?, ?, ?)
		-- a clock stepping back can repeat a timestamp; drop that check instead of failing the batch
		ON CONFLICT DO NOTHING;`

// day is the UTC day number, checked_at in milliseconds divided by the length of a day
const upsertDailyStatsQuery = `
		INSERT INTO daily_stats (monitor_id, day, checks, failed)
		VALUES (?, ?, 1, ?)
		ON CONFLICT DO UPDATE SET checks = checks + 1, failed = failed + excluded.failed;`

// true when some monitor has checks older than its oldest daily stats day, as in a database from before daily_stats
const dailyStatsBehindQuery = `
		SELECT EXISTS (
			SELECT 1 FROM monitors m
			WHERE (SELECT MIN(checked_at) FROM checks WHERE monitor_id = m.id) / ?
				< COALESCE((SELECT MIN(day) FROM daily_stats WHERE monitor_id = m.id), ?)
		);`

const clearDailyStatsQuery = `DELETE FROM daily_stats;`

const rebuildDailyStatsQuery = `
		INSERT INTO daily_stats (monitor_id, day, checks, failed)
		SELECT monitor_id, checked_at / ?, COUNT(*), COUNT(*) - SUM(success)
		FROM checks
		GROUP BY 1, 2;`

const listStatusesQuery = `
		SELECT m.id, m.name, m.url, c.success, c.status_code, c.latency_ms, c.error, c.checked_at
		FROM monitors m
		LEFT JOIN checks c ON c.monitor_id = m.id AND c.checked_at = (
			SELECT MAX(checked_at) FROM checks WHERE monitor_id = m.id
		)
		WHERE m.active = 1
		-- the config order; ids keep the order monitors were first added in
		ORDER BY m.position;`

// the cross join makes each monitor a seek on the (monitor_id, checked_at) key; a plain checked_at filter scans the table
const deleteOldChecksQuery = `
		DELETE FROM checks WHERE (monitor_id, checked_at) IN (
			SELECT c.monitor_id, c.checked_at
			FROM monitors m CROSS JOIN checks c ON c.monitor_id = m.id AND c.checked_at < ?
			LIMIT ?
		);`

// whole days only: the cutoff day keeps its row, it is the first bar and some of its checks are still stored
const deleteOldDailyStatsQuery = `DELETE FROM daily_stats WHERE day < ?;`

const dailyStatsQuery = `
		SELECT d.monitor_id, d.day, d.checks, d.failed
		FROM monitors m CROSS JOIN daily_stats d ON d.monitor_id = m.id AND d.day >= ?
		WHERE m.active = 1
		ORDER BY m.id, d.day;`
