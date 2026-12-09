package notifications

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"time"

	"fluxo/internal/config"
	"fluxo/internal/safeinput"
)

type Manager struct {
	db       *sql.DB
	send     func(context.Context, Channel, AddressSettings, string, message) error
	telegram telegramConnections
}

func New(db *sql.DB) *Manager {
	sender := newSender()
	return &Manager{
		db: db, send: sender.send,
		telegram: telegramConnections{http: sender.http, pending: make(map[string]telegramAttempt)},
	}
}

var ErrChannelNotConfigured = errors.New("Save the channel settings before sending a test.")

func (m *Manager) SendTest(ctx context.Context, channel Channel) error {
	c, err := m.channel(ctx, channel)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrChannelNotConfigured
	}
	if err != nil {
		return errors.New("Could not read the channel settings. Try again.")
	}
	secret, err := config.DecryptSecret(c.secret)
	if err != nil {
		return errors.New("Could not read the saved password or token. Update the channel settings.")
	}
	return m.sendNotification(ctx, channel, c.AddressSettings, secret, message{
		title:     "Fluxo test notification",
		chatIcons: "🔔",
		body:      "This channel is ready to receive alerts from Fluxo.",
	})
}

func (m *Manager) sendNotification(ctx context.Context, channel Channel, address AddressSettings, secret string, msg message) error {
	address, err := m.resolveRecipients(ctx, channel, address)
	if err != nil {
		return err
	}
	return m.send(ctx, channel, address, secret, msg)
}

// Run delivers saved alerts on a single background worker. A transport failure
// never delays a deployment, backup, or renewal.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for ctx.Err() == nil {
			pending, err := m.deliverNext(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("Notification queue: %v", err)
				}
				break
			}
			if !pending {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type delivery struct {
	channel                                               Channel
	key, title, site, detail, path, commit, commitSubject string
	revision                                              int64
	attempts                                              int
}

func (m *Manager) deliverNext(ctx context.Context) (bool, error) {
	var d delivery
	err := m.db.QueryRowContext(ctx, `SELECT n.channel,n.event_key,n.title,n.site,n.detail,n.path,n.revision,n.attempts,
			COALESCE(deployment.commit_hash,''),COALESCE(deployment.commit_message,'')
		FROM notification_deliveries n
		LEFT JOIN deployments deployment ON deployment.id = CAST(substr(n.event_key,length('deployment:')+1) AS INTEGER)
			AND n.event_key = 'deployment:' || deployment.id
		WHERE n.done=0 AND n.due_at <= unixepoch() ORDER BY n.due_at, n.rowid LIMIT 1`).Scan(
		&d.channel, &d.key, &d.title, &d.site, &d.detail, &d.path, &d.revision, &d.attempts, &d.commit, &d.commitSubject)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	c, err := m.channel(ctx, d.channel)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!c.Enabled || c.Revision != d.revision) {
		_, err = m.db.ExecContext(ctx, `UPDATE notification_deliveries SET done=1 WHERE channel=? AND event_key=?`, d.channel, d.key)
		return true, err
	}
	if err != nil {
		return false, err
	}
	panel, err := m.panelOrigin(ctx)
	if err != nil {
		return false, err
	}
	// Recheck certificate expiry at dispatch also, because a queued alert may
	// outlive a successful renewal before delivery or retry.
	if strings.HasPrefix(d.key, "ssl:") {
		current, err := currentExpiryAlert(ctx, m.db, d)
		if err != nil {
			return false, err
		}
		if !current {
			_, err = m.db.ExecContext(ctx, `UPDATE notification_deliveries SET done=1 WHERE channel=? AND event_key=?`, d.channel, d.key)
			return true, err
		}
	}

	lastError := ""
	secret, err := config.DecryptSecret(c.secret)
	if err != nil {
		lastError = "Could not read the saved password or token. Update the channel settings."
	} else if err := m.sendNotification(ctx, d.channel, c.AddressSettings, secret, formatDelivery(d, panel)); err != nil {
		lastError = err.Error()
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return true, m.finishDelivery(ctx, d, lastError)
}

func formatDelivery(d delivery, panel string) message {
	var lines []string
	msg := message{title: d.title, chatIcons: "❌"}
	site := "your site"
	if safeinput.ValidateDomain(d.site) {
		msg.site = d.site
		site = d.site
	}
	switch {
	case strings.HasPrefix(d.key, "deployment:"):
		msg.chatIcons += " 🚀"
		if safeinput.ValidateGitRef(d.detail) {
			lines = append(lines, "Branch: "+d.detail)
		}
		msg.guidance = "Open Fluxo for the failure details."
		msg.emailSummary = "Your recent deployment for " + site + " didn’t complete."
		msg.emailNextStep = "Review the deployment log in Fluxo to see what stopped it before you retry."
		msg.emailAction = "View deployment"
		if len(d.commit) == 40 || len(d.commit) == 64 {
			if _, err := hex.DecodeString(d.commit); err == nil {
				msg.commit = strings.ToLower(d.commit[:7])
				msg.commitSubject = truncateCommitSubject(d.commitSubject)
			}
		}
	case strings.HasPrefix(d.key, "backup:"):
		msg.chatIcons += " 💾"
		msg.emailSummary = "Your scheduled backup for " + site + " didn’t complete."
		msg.emailNextStep = "Check the failed run in Fluxo’s backup history to see what went wrong."
		msg.emailAction = "View backups"
	case strings.HasPrefix(d.key, "ssl:"):
		msg.chatIcons += " 🔒"
		msg.emailSummary = "Fluxo couldn’t renew the Let’s Encrypt certificate for " + site + "."
		msg.emailNextStep = "Review the certificate settings in Fluxo and resolve the renewal issue before you retry."
		msg.emailAction = "View SSL settings"
		lines = append(lines, d.detail)
	}
	if panel != "" {
		msg.panelURL = panel + d.path
	}
	msg.body = strings.Join(lines, "\n")
	return msg
}

func truncateCommitSubject(subject string) string {
	const maxCharacters = 100
	if end := strings.IndexAny(subject, "\r\n"); end >= 0 {
		subject = subject[:end]
	}
	subject = strings.TrimSpace(subject)
	runes := []rune(subject)
	if len(runes) <= maxCharacters {
		return subject
	}
	return strings.TrimSpace(string(runes[:maxCharacters-1])) + "…"
}

func (m *Manager) finishDelivery(ctx context.Context, d delivery, lastError string) error {
	attempt := d.attempts + 1
	finished := lastError == "" || attempt >= 3
	delay := 60
	if attempt > 1 {
		delay = 300
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE notification_deliveries SET done=?, attempts=?, due_at=unixepoch()+?
		WHERE channel=? AND event_key=? AND done=0 AND revision=?`, finished, attempt, delay, d.channel, d.key, d.revision)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE notification_channels SET last_error=? WHERE channel=? AND revision=?", lastError, d.channel, d.revision); err != nil {
			return err
		}
	}
	return tx.Commit()
}
