package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/config"
)

type Channel string

const (
	Telegram Channel = "telegram"
	Slack    Channel = "slack"
	Discord  Channel = "discord"
	Email    Channel = "email"
)

var channels = []Channel{Telegram, Slack, Discord, Email}
var ErrConflict = errors.New("These settings changed. Reload and try again.")

type ValidationError string

func (e ValidationError) Error() string { return string(e) }

const errEmailRecipientRequired = ValidationError("Add a recipient email or set an admin email in General settings.")

func ValidChannel(channel Channel) bool {
	switch channel {
	case Telegram, Slack, Discord, Email:
		return true
	}
	return false
}

type AddressSettings struct {
	ChatID     string   `json:"chat_id,omitempty"`
	SMTPHost   string   `json:"smtp_host,omitempty"`
	SMTPPort   int      `json:"smtp_port,omitempty"`
	SMTPTLS    string   `json:"smtp_tls,omitempty"`
	Username   string   `json:"username,omitempty"`
	From       string   `json:"from,omitempty"`
	Recipients []string `json:"recipients,omitempty"`
}

type ChannelSettings struct {
	AddressSettings
	Channel   Channel `json:"channel"`
	Enabled   bool    `json:"enabled"`
	SecretSet bool    `json:"secret_set"`
	Revision  int64   `json:"revision"`
	LastError string  `json:"last_error,omitempty"`
}

type ChannelUpdate struct {
	AddressSettings
	Enabled  bool   `json:"enabled"`
	Revision int64  `json:"revision"`
	Secret   string `json:"secret"`
}

type Settings struct {
	Channels []ChannelSettings `json:"channels"`
}

type savedChannel struct {
	ChannelSettings
	secret string
}

const settingsColumns = "channel, enabled, settings, secret, revision, last_error"
const panelOriginKey = "notification_panel_origin"

func (m *Manager) Settings(ctx context.Context) (Settings, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+settingsColumns+" FROM notification_channels")
	if err != nil {
		return Settings{}, err
	}
	defer rows.Close()
	saved := make(map[Channel]ChannelSettings, len(channels))
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return Settings{}, err
		}
		saved[c.Channel] = c.ChannelSettings
	}
	settings := Settings{}
	for _, channel := range channels {
		c, ok := saved[channel]
		if !ok {
			c.Channel = channel
		}
		settings.Channels = append(settings.Channels, c)
	}
	return settings, rows.Err()
}

func scanChannel(row interface{ Scan(...any) error }) (savedChannel, error) {
	var c savedChannel
	var raw string
	err := row.Scan(&c.Channel, &c.Enabled, &raw, &c.secret, &c.Revision, &c.LastError)
	if err != nil {
		return c, err
	}
	c.SecretSet = c.secret != ""
	return c, json.Unmarshal([]byte(raw), &c.AddressSettings)
}

func (m *Manager) channel(ctx context.Context, channel Channel) (savedChannel, error) {
	return scanChannel(m.db.QueryRowContext(ctx, "SELECT "+settingsColumns+" FROM notification_channels WHERE channel=?", channel))
}

func (m *Manager) SaveChannel(ctx context.Context, channel Channel, request ChannelUpdate, origin string) (ChannelSettings, error) {
	if !ValidChannel(channel) {
		return ChannelSettings{}, ValidationError("Choose a notification channel.")
	}
	current, err := m.channel(ctx, channel)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ChannelSettings{}, err
	}
	if request.Revision != current.Revision {
		return ChannelSettings{}, ErrConflict
	}

	clear, err := config.DecryptSecret(current.secret)
	if request.Secret != "" {
		clear, err = request.Secret, nil
	}
	if err != nil {
		return ChannelSettings{}, err
	}
	address, err := validateChannel(channel, request.AddressSettings, clear)
	if err != nil {
		return ChannelSettings{}, err
	}
	// Turning off an existing channel must still work if its admin email was removed.
	if request.Enabled || current.Revision == 0 {
		if _, err := m.resolveRecipients(ctx, channel, address); err != nil {
			return ChannelSettings{}, err
		}
	}
	secret := current.secret
	if request.Secret != "" {
		secret, err = config.EncryptSecret(clear)
		if err != nil {
			return ChannelSettings{}, err
		}
	}
	raw, err := json.Marshal(address)
	if err != nil {
		return ChannelSettings{}, err
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return ChannelSettings{}, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var result sql.Result
	if current.Revision == 0 {
		result, err = tx.ExecContext(ctx, `INSERT INTO notification_channels
			(channel,enabled,settings,secret,revision,updated_at) VALUES(?,?,?,?,1,?)
			ON CONFLICT(channel) DO NOTHING`, channel, request.Enabled, string(raw), secret, now)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE notification_channels
			SET enabled=?, settings=?, secret=?, revision=revision+1, updated_at=?, last_error=''
			WHERE channel=? AND revision=?`, request.Enabled, string(raw), secret, now, channel, request.Revision)
	}
	if err != nil {
		return ChannelSettings{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return ChannelSettings{}, err
	}
	if n != 1 {
		return ChannelSettings{}, ErrConflict
	}
	// Retain event identity for deduplication while suppressing messages
	// queued for the previous destination.
	if _, err := tx.ExecContext(ctx, "UPDATE notification_deliveries SET done=1 WHERE channel=? AND done=0", channel); err != nil {
		return ChannelSettings{}, err
	}
	if origin := validPanelOrigin(origin); origin != "" {
		// A configured panel domain is canonical. Remember a browser origin
		// only when links would otherwise have no address.
		if _, err := tx.ExecContext(ctx, `INSERT INTO system_metadata(key,value)
			SELECT ?,? FROM panel_domain WHERE id=1 AND (domain='' OR ssl_provider='')
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, panelOriginKey, origin); err != nil {
			return ChannelSettings{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ChannelSettings{}, err
	}
	return ChannelSettings{AddressSettings: address, Channel: channel, Enabled: request.Enabled, SecretSet: secret != "", Revision: request.Revision + 1}, nil
}

func (m *Manager) panelOrigin(ctx context.Context) (string, error) {
	var observed, domain, provider string
	if err := m.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM system_metadata WHERE key=?),''), domain, ssl_provider
		FROM panel_domain WHERE id=1`, panelOriginKey).Scan(&observed, &domain, &provider); err != nil {
		return "", err
	}
	if domain != "" && provider != "" {
		return validPanelOrigin("https://" + domain), nil
	}
	return validPanelOrigin(observed), nil
}

func (m *Manager) resolveRecipients(ctx context.Context, channel Channel, address AddressSettings) (AddressSettings, error) {
	if channel != Email || len(address.Recipients) > 0 {
		return address, nil
	}
	var adminEmail sql.NullString
	err := m.db.QueryRowContext(ctx, "SELECT admin_email FROM users ORDER BY id ASC LIMIT 1").Scan(&adminEmail)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return address, errors.New("Could not read the admin email. Try again.")
	}
	recipient, ok := emailAddress(adminEmail.String)
	if !ok {
		return address, errEmailRecipientRequired
	}
	address.Recipients = []string{recipient}
	return address, nil
}

var (
	telegramToken  = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)
	telegramChat   = regexp.MustCompile(`^-?[1-9][0-9]{0,19}$|^@[A-Za-z0-9_]{5,32}$`)
	slackWebhook   = regexp.MustCompile(`^/services/[A-Za-z0-9]+/[A-Za-z0-9]+/[A-Za-z0-9_-]+$`)
	discordWebhook = regexp.MustCompile(`^/api/(v[0-9]+/)?webhooks/[0-9]+/[A-Za-z0-9_-]+$`)
	hostname       = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func validateChannel(channel Channel, address AddressSettings, secret string) (AddressSettings, error) {
	switch channel {
	case Telegram:
		chat := strings.TrimSpace(address.ChatID)
		if !telegramToken.MatchString(secret) {
			return AddressSettings{}, ValidationError("Enter a valid Telegram bot token.")
		}
		if !telegramChat.MatchString(chat) {
			return AddressSettings{}, ValidationError("Enter a Telegram chat ID or a public channel username.")
		}
		return AddressSettings{ChatID: chat}, nil
	case Slack, Discord:
		u, err := url.Parse(secret)
		if err == nil && len(secret) <= 512 && u.Scheme == "https" && u.User == nil && u.RawQuery == "" &&
			!u.ForceQuery && u.Fragment == "" && u.RawPath == "" && u.String() == secret {
			if channel == Slack && u.Host == "hooks.slack.com" && slackWebhook.MatchString(u.Path) ||
				channel == Discord && (u.Host == "discord.com" || u.Host == "discordapp.com") && discordWebhook.MatchString(u.Path) {
				return AddressSettings{}, nil
			}
		}
		return AddressSettings{}, ValidationError("Enter a valid HTTPS webhook URL for this channel.")
	case Email:
		return validateEmail(address, secret)
	default:
		return AddressSettings{}, ValidationError("Choose a notification channel.")
	}
}

func validateEmail(a AddressSettings, secret string) (AddressSettings, error) {
	host := strings.ToLower(strings.TrimSpace(a.SMTPHost))
	if len(host) > 253 || !hostname.MatchString(host) ||
		a.SMTPTLS != "starttls" && a.SMTPTLS != "tls" || a.SMTPPort < 1 || a.SMTPPort > 65535 {
		return AddressSettings{}, ValidationError("Enter your SMTP hostname, port, and encryption type.")
	}
	username := strings.TrimSpace(a.Username)
	if username == "" || len(username) > 320 || len(secret) == 0 || len(secret) > 4096 || strings.ContainsRune(username+secret, '\x00') || strings.ContainsAny(username, "\r\n") {
		return AddressSettings{}, ValidationError("Enter your SMTP username and password.")
	}
	from, ok := emailAddress(a.From)
	if !ok {
		return AddressSettings{}, ValidationError("Enter a valid sender email address.")
	}
	if len(a.Recipients) > 25 {
		return AddressSettings{}, ValidationError("Enter up to 25 recipient email addresses.")
	}
	recipients := make([]string, 0, len(a.Recipients))
	seen := make(map[string]bool)
	for _, raw := range a.Recipients {
		address, ok := emailAddress(raw)
		if !ok {
			return AddressSettings{}, ValidationError("Check the recipient email addresses.")
		}
		if !seen[address] {
			recipients = append(recipients, address)
			seen[address] = true
		}
	}
	return AddressSettings{SMTPHost: host, SMTPPort: a.SMTPPort, SMTPTLS: a.SMTPTLS, Username: username, From: from, Recipients: recipients}, nil
}

func emailAddress(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	address, err := mail.ParseAddress(raw)
	return raw, err == nil && len(raw) <= 254 && address.Address == raw && !strings.ContainsAny(raw, "\r\n")
}

func validPanelOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || u.Scheme != "https" && u.Scheme != "http" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" || u.String() != raw ||
		net.ParseIP(u.Hostname()) == nil && !hostname.MatchString(u.Hostname()) && u.Hostname() != "localhost" {
		return ""
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return ""
		}
	}
	return raw
}
