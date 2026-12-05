package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/site"
)

func TestSiteLogListPlacesLaravelApplicationFirst(t *testing.T) {
	s, id := setupCommandsTest(t)
	// Give the queue the earlier ID: ordering must identify the app's role,
	// rather than treating whichever daemon was created first as the app.
	for _, item := range []struct{ name, kind string }{{"Laravel Go Queue Worker", laravelgo.QueueKind}, {"Laravel Go", laravelgo.AppKind}} {
		if _, err := database.DB.Exec("INSERT INTO daemons(site_id,name,managed_kind,command,directory) VALUES(?,?,?,?,?)", id, item.name, item.kind, "fixture", "/tmp"); err != nil {
			t.Fatal(err)
		}
	}
	for _, appType := range []string{"laravel-go", "laravel", "node"} {
		t.Run(appType, func(t *testing.T) {
			if _, err := database.DB.Exec("UPDATE sites SET app_type=? WHERE id=?", appType, id); err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.SetPathValue("id", fmt.Sprint(id))
			response := httptest.NewRecorder()
			s.handleSiteLogSourcesWithReader(func(path string) bool {
				return strings.Contains(path, "fluxo-daemon-") || strings.Contains(path, "/example.com.") || strings.HasSuffix(path, "/storage/logs/laravel.log")
			}).ServeHTTP(response, request)
			if response.Code != 200 {
				t.Fatalf("list: %d %s", response.Code, response.Body.String())
			}
			var logs []site.LogSource
			if err := json.Unmarshal(response.Body.Bytes(), &logs); err != nil {
				t.Fatal(err)
			}
			if len(logs) < 3 {
				t.Fatalf("missing sources: %+v", logs)
			}
			switch appType {
			case "laravel-go":
				if logs[0].Label != "Laravel Go Log" || logs[1].ID != "site-nginx-error" || logs[2].ID != "site-nginx-access" {
					t.Fatalf("Go application log is not first: %+v", logs)
				}
			case "laravel":
				if logs[0].ID != "laravel-log" {
					t.Fatal("changed PHP Laravel log order")
				}
			case "node":
				if logs[0].ID != "site-nginx-error" {
					t.Fatal("changed Node log order")
				}
			}
		})
	}
}
