package database

import "context"

// NativeQueueSchema stores only compatible compiled Laravel worker options.
// Existing workers without a row retain their original command defaults.
const NativeQueueSchema = `
CREATE TABLE IF NOT EXISTS native_queue_workers (
 site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
 queues TEXT NOT NULL DEFAULT '',
 concurrency INTEGER NOT NULL DEFAULT 1 CHECK(concurrency BETWEEN 1 AND 64),
 sleep_seconds INTEGER NOT NULL DEFAULT 3 CHECK(sleep_seconds BETWEEN 0 AND 60),
 max_jobs INTEGER NOT NULL DEFAULT 0 CHECK(max_jobs BETWEEN 0 AND 1000000),
 max_time_seconds INTEGER NOT NULL DEFAULT 0 CHECK(max_time_seconds BETWEEN 0 AND 86400)
);
`

func absentNativeQueueSchema(ctx context.Context, q SchemaQueryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name='native_queue_workers'").Scan(&count)
	return count == 0, err
}

func nativeQueueObject(name string) bool { return name == "native_queue_workers" }
