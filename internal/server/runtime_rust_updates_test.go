package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/database"
)

func TestRustRoutesRequireAuthentication(t *testing.T) {
	s := NewServer(nil, t.TempDir(), false)
	for _, route := range []struct{ method, path string }{
		{"GET", "/server/rust/updates"}, {"POST", "/server/rust/updates/check"}, {"POST", "/server/rust/updates/review"},
		{"POST", "/server/rust/updates/apply"}, {"GET", "/server/rust/updates/operations/00000000-0000-4000-8000-000000000001"},
		{"POST", "/sites/1/rust/restart"},
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(route.method, "/api/v1"+route.path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d", route.method, route.path, w.Code)
		}
	}
}

func TestRustToolchainRequestsRejectUnreviewedFields(t *testing.T) {
	s := NewServer(nil, t.TempDir(), false)
	for _, body := range []string{
		`{"action":"install","version":"1.100.1","url":"https://example.test/rust.tar.gz"}`,
		`{"action":"select","version":"1.100.1","site_id":1,"compiler":"/opt/custom"}`,
		`{"action":"install","version":"1.100.1","sha256":"unreviewed"}`,
	} {
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/server/rust/updates/review", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("review accepted unreviewed fields: %d %s", w.Code, w.Body.String())
		}
	}
}

func TestRustFeatureUsesOuterSiteGateWithoutRecursiveLock(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust',18080)`); err != nil {
		t.Fatal(err)
	}
	s := NewServer(nil, t.TempDir(), false)
	w := httptest.NewRecorder()
	s.tinkerMutationGuard(s.mux).ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/sites/1/features/maintenance/enable", nil))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected unsupported Rust feature, got %d %s", w.Code, w.Body.String())
	}
}

func TestRustCheckRequiresEmptyObjectAndApplyDistinctUUIDs(t *testing.T) {
	s := NewServer(nil, t.TempDir(), false)
	for _, test := range []struct{ suffix, body string }{
		{"check", "null"},
		{"apply", `{"plan_id":"00000000-0000-4000-8000-000000000001","request_id":"00000000-0000-4000-8000-000000000001"}`},
		{"apply", `{"plan_id":"a0000000-0000-4000-8000-000000000001","request_id":"A0000000000040008000000000000001"}`},
	} {
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/server/rust/updates/"+test.suffix, strings.NewReader(test.body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s accepted invalid body: %d", test.suffix, w.Code)
		}
	}
}
