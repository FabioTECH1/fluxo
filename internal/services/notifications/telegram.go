package notifications

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"fluxo/internal/config"
)

const (
	telegramLinkLifetime = 5 * time.Minute
	telegramCheckDelay   = 2 * time.Second
	telegramPendingLimit = 8
)

type TelegramConnection struct {
	ID     string `json:"id,omitempty"`
	URL    string `json:"url,omitempty"`
	ChatID string `json:"chat_id,omitempty"`
}

type telegramAttempt struct {
	owner     string
	tokenHash [32]byte
	expires   time.Time
	lastCheck time.Time
	chatID    string
}

type telegramConnections struct {
	http    *http.Client
	mu      sync.Mutex
	pending map[string]telegramAttempt
}

var (
	ErrTelegramLinkExpired = errors.New("This connection link expired. Get a new link and try again.")
	ErrTelegramLinkBusy    = errors.New("There are too many Telegram connections in progress. Try again in a few minutes.")
	telegramUsername       = regexp.MustCompile(`^[A-Za-z0-9_]{5,32}$`)
)

// ConnectTelegram starts a connection or checks for the matching /start message.
// The caller saves the completed destination through the existing settings flow.
func (m *Manager) ConnectTelegram(ctx context.Context, owner, secret, id string) (TelegramConnection, error) {
	if owner == "" {
		return TelegramConnection{}, ErrTelegramLinkExpired
	}
	if secret == "" {
		c, err := m.channel(ctx, Telegram)
		if errors.Is(err, sql.ErrNoRows) {
			return TelegramConnection{}, ValidationError("Enter the bot token from BotFather.")
		}
		if err != nil {
			return TelegramConnection{}, err
		}
		secret, err = config.DecryptSecret(c.secret)
		if err != nil {
			return TelegramConnection{}, ValidationError("Enter the bot token again to connect Telegram.")
		}
	}
	if !telegramToken.MatchString(secret) {
		return TelegramConnection{}, ValidationError("Enter a valid Telegram bot token.")
	}

	ctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	if id == "" {
		return m.telegram.start(ctx, owner, secret)
	}
	return m.telegram.check(ctx, owner, secret, id)
}

func (c *telegramConnections) start(ctx context.Context, owner, secret string) (TelegramConnection, error) {
	var bot struct {
		IsBot    bool   `json:"is_bot"`
		Username string `json:"username"`
	}
	if err := c.request(ctx, secret, "getMe", &bot); err != nil {
		return TelegramConnection{}, err
	}
	if !bot.IsBot || !telegramUsername.MatchString(bot.Username) {
		return TelegramConnection{}, ValidationError("Telegram did not recognize this bot. Check the token in BotFather.")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	tokenHash := sha256.Sum256([]byte(secret))
	for id, attempt := range c.pending {
		if !now.Before(attempt.expires) || attempt.owner == owner && attempt.tokenHash == tokenHash {
			delete(c.pending, id)
		}
	}
	if len(c.pending) >= telegramPendingLimit {
		return TelegramConnection{}, ErrTelegramLinkBusy
	}
	id := rand.Text()
	c.pending[id] = telegramAttempt{owner: owner, tokenHash: tokenHash, expires: now.Add(telegramLinkLifetime)}
	return TelegramConnection{ID: id, URL: "https://t.me/" + bot.Username + "?start=fluxo_" + id}, nil
}

func (c *telegramConnections) check(ctx context.Context, owner, secret, id string) (TelegramConnection, error) {
	c.mu.Lock()
	attempt, ok := c.pending[id]
	now := time.Now()
	if !ok || attempt.owner != owner || attempt.tokenHash != sha256.Sum256([]byte(secret)) || !now.Before(attempt.expires) {
		c.mu.Unlock()
		return TelegramConnection{}, ErrTelegramLinkExpired
	}
	if attempt.chatID != "" || now.Sub(attempt.lastCheck) < telegramCheckDelay {
		c.mu.Unlock()
		return TelegramConnection{ChatID: attempt.chatID}, nil
	}
	attempt.lastCheck = now
	c.pending[id] = attempt
	c.mu.Unlock()

	var updates []struct {
		Message struct {
			Text string `json:"text"`
			Chat struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"chat"`
			From struct {
				ID    int64 `json:"id"`
				IsBot bool  `json:"is_bot"`
			} `json:"from"`
		} `json:"message"`
	}
	// Leave the bot's update settings and queue untouched. Sending an offset
	// would acknowledge messages that another integration might still need.
	if err := c.request(ctx, secret, "getUpdates", &updates); err != nil {
		return TelegramConnection{}, err
	}
	var chatID string
	for _, update := range updates {
		msg := update.Message
		if msg.Text == "/start fluxo_"+id && msg.Chat.Type == "private" &&
			msg.Chat.ID > 0 && msg.From.ID == msg.Chat.ID && !msg.From.IsBot {
			match := strconv.FormatInt(msg.Chat.ID, 10)
			if chatID != "" && chatID != match {
				return TelegramConnection{}, ValidationError("More than one chat used this link. Get a new link and open it yourself.")
			}
			chatID = match
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	attempt, ok = c.pending[id]
	if !ok || !time.Now().Before(attempt.expires) {
		return TelegramConnection{}, ErrTelegramLinkExpired
	}
	if attempt.chatID == "" && chatID != "" {
		attempt.chatID = chatID
		c.pending[id] = attempt
	}
	return TelegramConnection{ChatID: attempt.chatID}, nil
}

func (c *telegramConnections) request(ctx context.Context, token, method string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+token+"/"+method, bytes.NewReader([]byte("{}")))
	if err != nil {
		return ValidationError("Check the bot token and try again.")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("Could not reach Telegram. Try again in a moment.")
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusNotFound:
		return ValidationError("Telegram did not accept this bot token. Check it in BotFather.")
	case http.StatusConflict:
		return ValidationError("This bot is already receiving messages in another app. Use a separate bot or enter the chat manually.")
	case http.StatusTooManyRequests:
		return errors.New("Telegram is limiting requests. Try again in a moment.")
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New("Telegram did not respond as expected. Try again in a moment.")
	}
	var body struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&body); err != nil || !body.OK ||
		len(body.Result) == 0 || strings.TrimSpace(string(body.Result)) == "null" || json.Unmarshal(body.Result, result) != nil {
		return errors.New("Could not read the Telegram response. Try again in a moment.")
	}
	return nil
}
