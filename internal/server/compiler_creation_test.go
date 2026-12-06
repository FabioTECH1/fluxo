package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/database"
)

func TestCreateSiteRejectsInvalidOrCrossRuntimeCompilerFields(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	s := &Server{}
	for _, tc := range []struct{ app, fields, rejected string }{
		{"laravel", `"go_version":"go1.27.4"`, "go_version"},
		{"laravel-go", `"go_version":"go1.27.04"`, "go_version"},
		{"laravel-go", `"go_version":null`, "go_version"},
		{"laravel-go", `"go_version":"go1.27.4","rust_version":"1.100.1"`, "rust_version"},
		{"laravel-rust", `"go_version":""`, "go_version"},
		{"laravel-rust", `"rust_version":"stable"`, "rust_version"},
		{"laravel-rust", `"rust_version":100`, "rust_version"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/sites",
			strings.NewReader(`{"domain":"compiler-create.test","app_type":"`+tc.app+`",`+tc.fields+`}`))
		w := httptest.NewRecorder()
		s.handleCreateSite()(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.rejected) {
			t.Errorf("%s %s: got %d %s", tc.app, tc.fields, w.Code, w.Body)
		}
	}
	var count int
	if err := database.DB.QueryRow("SELECT count(*) FROM sites").Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid compiler reached site provisioning: %d %v", count, err)
	}
}

func TestGoCompilerCreationInspectionIsExplicitAndValidatesItsQuery(t *testing.T) {
	for _, query := range []string{"versions=", "versions=0", "versions=1&versions=1"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/server/go/info?"+query, nil)
		(&Server{}).handleGoToolchainInfo(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid inspection query %q: %d", query, w.Code)
		}
	}
	t.Setenv("FLUXO_EXPERIMENTAL_LARAVEL_GO", "0")
	for _, query := range []string{"", "?versions=1"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/server/go/info"+query, nil)
		(&Server{}).handleGoToolchainInfo(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("disabled tool status: %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), `"compilers"`) != (query != "") {
			t.Fatal("ordinary runtime reads gained per-version probing")
		}
		if query != "" && !strings.Contains(w.Body.String(), `"create_enabled":false`) {
			t.Fatal("explicit disable did not guard creation")
		}
	}
}
