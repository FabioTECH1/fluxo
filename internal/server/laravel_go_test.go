package server

import (
	"fluxo/internal/database"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestLaravelGoCompatibilityDoesNotReusePHPOrNodeStrategies(t *testing.T) {
	t.Setenv("FLUXO_EXPERIMENTAL_LARAVEL_GO", "")
	if validateDeploymentCompatibility("laravel-go", "standard", "owner/repo", 18746, "") == nil {
		t.Fatal("missing Go runtime gate")
	}
	t.Setenv("FLUXO_EXPERIMENTAL_LARAVEL_GO", "1")
	for _, tc := range []struct {
		app, strategy, repo string
		port                int
		mode                string
		valid               bool
	}{
		{"laravel-go", "standard", "owner/repo", 18746, "", true},
		{"laravel-go", "zero-downtime", "owner/repo", 18746, "", false},
		{"laravel-go", "standard", "", 18746, "", false},
		{"laravel-go", "standard", "owner/repo", 0, "", false},
		{"laravel", "zero-downtime", "owner/repo", 0, "", true},
		{"node", "standard", "owner/repo", 3000, "server", true},
		{"node", "standard", "owner/repo", 0, "server", false},
		{"php", "standard", "", 0, "", true},
	} {
		if got := validateDeploymentCompatibility(tc.app, tc.strategy, tc.repo, tc.port, tc.mode) == nil; got != tc.valid {
			t.Fatalf("%+v got=%v", tc, got)
		}
	}
	if err := validateSiteDatabaseCredentials(CreateSiteRequest{AppType: "laravel-go"}); err != nil {
		t.Fatalf("database-free Go site rejected: %v", err)
	}
	if err := validateSiteDatabaseCredentials(CreateSiteRequest{AppType: "laravel-go", DBEngine: "postgres", DatabaseName: "app_db", DatabaseUser: "app_user", DatabasePassword: "quote'works"}); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"mysql", "postgres"} {
		for _, user := range []string{"", "root", "postgres", "fluxo", "app_user"} {
			req := CreateSiteRequest{AppType: "laravel-go", DBEngine: engine, DatabaseName: "app_db", DatabaseUser: user, DatabasePassword: "quote'works"}
			if valid := validateSiteDatabaseCredentials(req) == nil; valid != (user == "app_user") {
				t.Fatalf("engine=%s user=%s valid=%v", engine, user, valid)
			}
		}
	}
	if validateSiteDatabaseCredentials(CreateSiteRequest{AppType: "laravel-go", DatabasePassword: "orphan"}) == nil {
		t.Fatal("credentials without a database accepted")
	}
	if validateSiteDatabaseCredentials(CreateSiteRequest{AppType: "wordpress"}) == nil {
		t.Fatal("database-free WordPress accepted")
	}

}

func TestLaravelGoRejectsPHPFeatureCleanupWithoutChangingPort(t *testing.T) {
	previous := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = previous })
	_, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(991,'go.example.test','/home/fluxo/go.example.test','laravel-go',18746)")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{mux: http.NewServeMux()}
	server.routes()
	for _, feature := range []string{"horizon", "nightwatch", "octane"} {
		for _, action := range []string{"enable", "disable"} {
			request := httptest.NewRequest("POST", "/api/v1/sites/991/features/"+feature+"/"+action, nil)
			response := httptest.NewRecorder()
			server.mux.ServeHTTP(response, request)
			if response.Code != 422 {
				t.Fatalf("unsupported PHP feature %s/%s: %d %s", feature, action, response.Code, response.Body.String())
			}
		}
	}
	var port int
	database.DB.QueryRow("SELECT app_port FROM sites WHERE id=991").Scan(&port)
	if port != 18746 {
		t.Fatal("PHP feature cleanup changed Go port")
	}
	if _, _, err := tinkerSite(991); err == nil {
		t.Fatal("Laravel Go must not qualify for PHP Tinker")
	}
}
