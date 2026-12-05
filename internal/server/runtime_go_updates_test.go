package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/database"
)

func TestGoCompilerReviewRoutesRequireAuthentication(t *testing.T) {
	s := NewServer(nil, t.TempDir(), false)
	for _, route := range []struct{ method, suffix string }{
		{"GET", ""}, {"POST", "/check"}, {"POST", "/review"}, {"POST", "/apply"},
		{"GET", "/operations/00000000-0000-4000-8000-000000000001"},
	} {
		res := httptest.NewRecorder()
		s.ServeHTTP(res, httptest.NewRequest(route.method, "/api/v1/server/go/updates"+route.suffix, nil))
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s returned %d", route.method, route.suffix, res.Code)
		}
	}
}

func TestGoCompilerRequestsRejectCallerProvidedArtifactDetails(t *testing.T) {
	s := NewServer(nil, t.TempDir(), false)
	for _, request := range []struct{ suffix, body string }{
		{"/review", `{"action":"install","version":"go1.27.4","url":"https://example.test/archive"}`},
		{"/review", `{"action":"install","version":"go1.27.4","sha256":"unreviewed"}`},
		{"/review", `{"action":"select","site_id":1,"go":"/opt/unreviewed"}`},
		{"/review", `{"action":"install","version":"go1.28.0"}`},
		{"/apply", `{"plan_id":"00000000-0000-4000-8000-000000000001","request_id":"00000000-0000-4000-8000-000000000002","environment":"automatic"}`},
		{"/check", `{} {}`},
	} {
		res := httptest.NewRecorder()
		s.mux.ServeHTTP(res, httptest.NewRequest("POST", "/api/v1/server/go/updates"+request.suffix, strings.NewReader(request.body)))
		if res.Code != http.StatusBadRequest {
			t.Fatalf("%s accepted invalid request: %d %s", request.suffix, res.Code, res.Body.String())
		}
	}
}

func TestGoCompilerStatusReadsCacheAndKeepsOtherRuntimeAdmission(t *testing.T) {
	previous := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = previous })
	t.Setenv("FLUXO_EXPERIMENTAL_LARAVEL_GO", "0")
	s := NewServer(nil, t.TempDir(), false)
	res := httptest.NewRecorder()
	s.mux.ServeHTTP(res, httptest.NewRequest("GET", "/api/v1/server/go/updates", nil))
	if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" || !strings.Contains(res.Body.String(), `"checked_at":0`) {
		t.Fatalf("status was not cache-only: %d %s", res.Code, res.Body.String())
	}
	if _, err := database.DB.Exec(`INSERT INTO node_update_generations(id,head,state,payload) VALUES('proof','proof','recovery_required','{}')`); err != nil {
		t.Fatal(err)
	}
	handler := s.phpMaintenanceGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("Go runtime mutation crossed existing Node recovery admission")
	}))
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest("POST", "/api/v1/server/go/updates/apply", strings.NewReader("{}")))
	if res.Code != http.StatusConflict {
		t.Fatalf("update admission returned %d", res.Code)
	}
}
