package notifications

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTelegramConnectionMatchesOnlyItsPrivateChat(t *testing.T) {
	ctx := t.Context()
	m := New(nil)
	const token = "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var id, updates string
	var checks int
	m.telegram.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "api.telegram.org" || r.URL.RawQuery != "" || r.Method != http.MethodPost {
			t.Fatal("unexpected Telegram request", r.Method, r.URL.Host)
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "{}" {
			t.Fatal("connection must leave the update queue and settings unchanged")
		}
		var result string
		switch r.URL.Path {
		case "/bot" + token + "/getMe":
			result = `{"is_bot":true,"username":"fluxo_test_bot"}`
		case "/bot" + token + "/getUpdates":
			checks++
			result = updates
		default:
			t.Fatal("unexpected Telegram method")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + `}`))}, nil
	})

	link, err := m.ConnectTelegram(ctx, "admin", token, "")
	if err != nil || link.ID == "" {
		t.Fatalf("could not create a connection: %v", err)
	}
	id = link.ID
	u, err := url.Parse(link.URL)
	if err != nil || u.Scheme != "https" || u.Host != "t.me" || u.Path != "/fluxo_test_bot" ||
		u.Query().Get("start") != "fluxo_"+id || strings.Contains(link.URL, token) {
		t.Fatal("wrong Telegram connection link")
	}
	if _, err := m.ConnectTelegram(ctx, "someone else", token, id); !errors.Is(err, ErrTelegramLinkExpired) {
		t.Fatal("a different session owner could check the link", err)
	}
	if _, err := m.ConnectTelegram(ctx, "admin", "987654321:ABCDEFGHIJKLMNOPQRSTUVWXYZ", id); !errors.Is(err, ErrTelegramLinkExpired) {
		t.Fatal("a different token could check the link", err)
	}

	updates = `[
		{"message":{"text":"/start","chat":{"id":777,"type":"private"},"from":{"id":777}}},
		{"message":{"text":"/start fluxo_` + id + `","chat":{"id":-99,"type":"group"},"from":{"id":777}}},
		{"message":{"text":"/start fluxo_` + id + `","chat":{"id":666,"type":"private"},"from":{"id":777}}}
	]`
	pending, err := m.ConnectTelegram(ctx, "admin", token, id)
	if err != nil || pending.ChatID != "" || checks != 1 {
		t.Fatal("an unrelated message matched the connection", pending, err)
	}

	updates = `[{"message":{"text":"/start fluxo_` + id + `","chat":{"id":900719925474099,"type":"private"},"from":{"id":900719925474099}}}]`
	attempt := m.telegram.pending[id]
	attempt.lastCheck = time.Time{}
	m.telegram.pending[id] = attempt
	connected, err := m.ConnectTelegram(ctx, "admin", token, id)
	if err != nil || connected.ChatID != "900719925474099" || checks != 2 {
		t.Fatal("the matching message did not connect", connected, err)
	}
	raw, err := json.Marshal(connected)
	if err != nil || string(raw) != `{"chat_id":"900719925474099"}` {
		t.Fatal("the response did not isolate the matching chat", string(raw))
	}
	if retry, err := m.ConnectTelegram(ctx, "admin", token, id); err != nil || retry != connected || checks != 2 {
		t.Fatal("retry changed the paired destination", retry, err)
	}
}

func TestTelegramConnectionExpiryAndProviderErrors(t *testing.T) {
	m := New(nil)
	const token = "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var status = http.StatusOK
	m.telegram.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := `{"ok":true,"result":{"is_bot":true,"username":"fluxo_test_bot"}}`
		if status != http.StatusOK {
			body = `{"ok":false,"description":"` + token + `"}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	link, err := m.ConnectTelegram(t.Context(), "admin", token, "")
	if err != nil {
		t.Fatal(err)
	}
	old := m.telegram.pending[link.ID]
	old.expires = time.Now()
	m.telegram.pending[link.ID] = old
	if _, err := m.ConnectTelegram(t.Context(), "admin", token, link.ID); !errors.Is(err, ErrTelegramLinkExpired) {
		t.Fatal("expired connection was accepted", err)
	}
	link, err = m.ConnectTelegram(t.Context(), "admin", token, "")
	if err != nil {
		t.Fatal(err)
	}
	status = http.StatusConflict
	if _, err := m.ConnectTelegram(t.Context(), "admin", token, link.ID); err == nil ||
		!strings.Contains(err.Error(), "another app") || strings.Contains(err.Error(), token) {
		t.Fatal("provider conflict needs a safe message")
	}
}
