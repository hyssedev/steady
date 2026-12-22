package database

const createTablesQuery = `
		CREATE TABLE IF NOT EXISTS monitors (
			id         INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			url        TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS checks (
			id          INTEGER PRIMARY KEY,
			monitor_id  INTEGER NOT NULL REFERENCES monitors(id),
			success     INTEGER NOT NULL,
			status_code INTEGER,
			latency_ms  INTEGER NOT NULL,
			error       TEXT,
			checked_at  INTEGER NOT NULL
		);

		CREATE INDEX IF NOT EXISTS checks_monitor_checked_at
		ON checks (monitor_id, checked_at);`

const syncMonitorQuery = `
		INSERT INTO monitors (name, url, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET name = excluded.name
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
		VALUES (?, ?, ?, ?, ?, ?);`

// the subquery picks each monitor's newest check through the (monitor_id, checked_at) index
const listStatusesQuery = `
		SELECT m.id, m.name, m.url, c.success, c.status_code, c.latency_ms, c.error, c.checked_at
		FROM monitors m
		LEFT JOIN checks c ON c.id = (
			SELECT id FROM checks WHERE monitor_id = m.id ORDER BY checked_at DESC LIMIT 1
		)
		ORDER BY m.id;`

// the cross join makes each monitor an index seek on (monitor_id, checked_at); a plain checked_at filter scans the table
const deleteOldChecksQuery = `
		DELETE FROM checks WHERE id IN (
			SELECT c.id
			FROM monitors m CROSS JOIN checks c ON c.monitor_id = m.id AND c.checked_at < ?
			LIMIT ?
		);`

// day buckets are integer divisions of the millisecond timestamp, so they are UTC days
const dailyStatsQuery = `
		SELECT monitor_id, checked_at / ? AS day, COUNT(*), COUNT(*) - SUM(success)
		FROM checks
		WHERE checked_at >= ?
		GROUP BY monitor_id, day
		ORDER BY monitor_id, day;`
