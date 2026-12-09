package database

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
)

// NotificationSchema adds only application storage. Existing deployment, backup
// and execution-reader records keep their original DDL.
const NotificationSchema = `
CREATE TABLE IF NOT EXISTS notification_channels (
	channel TEXT PRIMARY KEY NOT NULL CHECK(channel IN ('telegram','slack','discord','email')),
	enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
	settings TEXT NOT NULL,
	secret TEXT NOT NULL,
	revision INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS notification_deliveries (
	channel TEXT NOT NULL REFERENCES notification_channels(channel) ON DELETE CASCADE,
	event_key TEXT NOT NULL,
	revision INTEGER NOT NULL,
	title TEXT NOT NULL,
	site TEXT NOT NULL,
	detail TEXT NOT NULL,
	path TEXT NOT NULL,
	created_at INTEGER NOT NULL DEFAULT (unixepoch()),
	due_at INTEGER NOT NULL DEFAULT (unixepoch()),
	attempts INTEGER NOT NULL DEFAULT 0,
	done INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (channel,event_key)
);
CREATE INDEX IF NOT EXISTS idx_notification_deliveries_due ON notification_deliveries(done,due_at);
`

const notificationObjects = "'notification_channels','notification_deliveries','idx_notification_deliveries_due'"

func absentNotificationSchema(ctx context.Context, q SchemaQueryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE lower(name) IN ("+notificationObjects+")").Scan(&count)
	return count == 0, err
}

func notificationObject(name string) bool {
	return strings.Contains(notificationObjects, "'"+name+"'")
}

// ValidateNotificationSecrets also works on a predecessor without these tables.
func ValidateNotificationSecrets(ctx context.Context, q SchemaQueryer, decrypt func(string) (string, error)) error {
	absent, err := absentNotificationSchema(ctx, q)
	if err != nil || absent {
		return err
	}
	rows, err := q.QueryContext(ctx, "SELECT secret FROM notification_channels")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var stored string
		if err := rows.Scan(&stored); err != nil {
			return err
		}
		if _, err := decrypt(stored); err != nil {
			return fmt.Errorf("notification settings require the original encryption key: %w", err)
		}
	}
	return rows.Err()
}

// RecordFailureWithAlerts keeps the event alongside its terminal result. A
// missing outbox on a predecessor or a notification storage error cannot
// prevent the primary failure record from being saved.
func RecordFailureWithAlerts(db *sql.DB, write func(*sql.Tx) ([]string, error), queue func(*sql.Tx, string) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ids, err := write(tx)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		absent, err := absentNotificationSchema(context.Background(), tx)
		if err != nil {
			log.Printf("Unable to check notification storage: %v", err)
		} else if !absent {
			for _, id := range ids {
				if err := queue(tx, id); err != nil {
					log.Printf("Unable to queue a failure notification: %v", err)
				}
			}
		}
	}
	return tx.Commit()
}

func failedRecordIDs(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func QueueDeploymentFailure(tx *sql.Tx, id string) error {
	_, err := tx.Exec(`INSERT INTO notification_deliveries(channel, event_key, revision, title, site, detail, path)
		SELECT n.channel, 'deployment:' || d.id, n.revision, 'Deployment failed', s.domain,
			substr(COALESCE(d.branch, ''), 1, 120), '/sites/' || s.id || '/deployments?deployment_id=' || d.id
		FROM notification_channels n JOIN deployments d ON d.id = ?
		JOIN sites s ON s.id = d.site_id
		WHERE n.enabled = 1 AND d.status = 'failed' AND COALESCE(d.trigger_source, 'manual') != 'repo_sync'
		ON CONFLICT(channel,event_key) DO NOTHING`, id)
	return err
}

func queueBackupFailure(tx *sql.Tx, id string) error {
	_, err := tx.Exec(`INSERT INTO notification_deliveries(channel, event_key, revision, title, site, detail, path)
		SELECT n.channel, 'backup:' || b.id, n.revision, 'Scheduled backup failed', b.site_domain, '', '/storage/backups'
		FROM notification_channels n JOIN backup_runs b ON b.id = ?
		WHERE n.enabled = 1 AND b.trigger = 'scheduled' AND b.status = 'failed'
		ON CONFLICT(channel,event_key) DO NOTHING`, id)
	return err
}
