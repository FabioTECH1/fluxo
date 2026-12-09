package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/config"
	"fluxo/internal/database"
	"fluxo/internal/services/notifications"
)

func TestNotificationRoutesRequireAuthenticationAndHideSavedSecrets(t *testing.T) {
	previous := database.DB
	root := t.TempDir()
	if err := database.InitBaseDB(filepath.Join(root, "fluxo.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = previous })
	if err := config.InitEncryption(root); err != nil {
		t.Fatal(err)
	}
	s := NewServer(nil, root, false)
	const route = "/api/v1/settings/notifications"
	for _, tc := range [][2]string{{"GET", route}, {"PUT", route + "/email"}, {"POST", route + "/email/test"}, {"POST", route + "/telegram/connect"}} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(tc[0], tc[1], nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s allowed unauthenticated: %d", tc[0], tc[1], w.Code)
		}
	}
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "https://203.0.113.10:9595"+route+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://203.0.113.10:9595")
		s.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, wanted %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	call("POST", "/email/test", "", http.StatusConflict)
	call("PUT", "/email", `{"enabled":true,"revision":0,"secret":"fake-private-secret","smtp_host":"example.test","smtp_port":587,
		"smtp_tls":"starttls","username":"panel","from":"panel@example.test","recipients":["first@example.test","second@example.test"]}`, http.StatusOK)
	var origin string
	if err := database.DB.QueryRow("SELECT value FROM system_metadata WHERE key='notification_panel_origin'").Scan(&origin); err != nil || origin != "https://203.0.113.10:9595" {
		t.Fatal("direct panel address was not captured", origin, err)
	}
	call("PUT", "/email", `{"enabled":true,"revision":0}`, http.StatusConflict)
	call("PUT", "/discord", `{"enabled":true,"secret":"https://not-discord.example/api/webhooks/12/token"}`, http.StatusBadRequest)
	call("PUT", "/slack", `{"site_id":123}`, http.StatusBadRequest)
	result := call("GET", "", "", http.StatusOK)
	var got notifications.Settings
	if err := json.Unmarshal(result.Body.Bytes(), &got); err != nil || len(got.Channels) != 4 || result.Header().Get("Cache-Control") != "no-store" ||
		strings.Contains(result.Body.String(), "fake-private-secret") {
		t.Fatal("notification settings exposed a credential or were incomplete", err)
	}
	email := got.Channels[3]
	if email.Channel != notifications.Email || !email.Enabled || !email.SecretSet || len(email.Recipients) != 2 {
		t.Fatal("email recipients not preserved", email)
	}
}
