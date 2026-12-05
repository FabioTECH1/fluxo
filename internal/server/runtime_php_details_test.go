package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fluxo/internal/services/php"
)

func TestPHPVersionDetailsRequireAuthentication(t *testing.T) {
	s := NewServer(nil, t.TempDir(), false)
	for _, token := range []string{"", "Bearer invalid"} {
		r := httptest.NewRequest("GET", "/api/v1/server/php/versions/8.4/details", nil)
		r.Header.Set("Authorization", token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("details are not protected: %d", w.Code)
		}
	}
}

func TestPHPVersionDetailsValidateBeforeInventoryAndExposeOnlyDetails(t *testing.T) {
	reads, modules := 0, 0
	var inventoryErr, extensionsErr error
	handler := phpVersionDetailsHandler(func(context.Context) (map[string]php.InstalledFPM, error) {
		reads++
		return map[string]php.InstalledFPM{"8.4": {FullVersion: "8.4.26", Available: true}}, inventoryErr
	}, func(_ context.Context, branch string) ([]string, error) {
		modules++
		if branch != "8.4" {
			t.Fatal("wrong extension branch")
		}
		return []string{"curl", "pdo_mysql"}, extensionsErr
	})
	request := func(branch, query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/details"+query, nil)
		r.SetPathValue("version", branch)
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	for _, branch := range []string{"8.4.26", "../8.4", "8.4;id", "--help", ""} {
		if w := request(branch, ""); w.Code != 400 {
			t.Fatalf("bad branch: %d", w.Code)
		}
	}
	if w := request("8.4", "?command=phpinfo"); w.Code != 400 {
		t.Fatalf("query accepted: %d", w.Code)
	}
	if reads != 0 || modules != 0 {
		t.Fatal("invalid input reached package inspection")
	}
	w := request("8.4", "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("wrong response: %d", w.Code)
	}
	var details map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &details); err != nil {
		t.Fatal(err)
	}
	if len(details) != 3 || string(details["full_version"]) != `"8.4.26"` || string(details["extensions"]) != `["curl","pdo_mysql"]` {
		t.Fatalf("not minimal: %s", w.Body.String())
	}
	if w := request("8.2", ""); w.Code != 404 || modules != 1 {
		t.Fatal("absent version queried extensions")
	}
	inventoryErr = errors.New("PRIVATE_DIAGNOSTIC")
	if w := request("8.4", ""); w.Code != 503 || strings.Contains(w.Body.String(), "PRIVATE_DIAGNOSTIC") {
		t.Fatal("inventory error was hidden or leaked")
	}
	inventoryErr = nil
	extensionsErr = errors.New("PRIVATE_DIAGNOSTIC")
	if w := request("8.4", ""); w.Code != 503 || strings.Contains(w.Body.String(), "PRIVATE_DIAGNOSTIC") {
		t.Fatal("extension error was hidden or leaked")
	}
}
