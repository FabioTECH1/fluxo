package site

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustProvisioningMergesDotEnvAndSupportsOptionalDatabase(t *testing.T) {
	for _, engine := range []string{"", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			path := t.TempDir()
			// Database defaults from the pinned Laravel Rust starter at 1f0686d.
			example := "# project settings\nAPP_NAME='Example Rust'\nAPP_KEY=base64:existing\nDB_CONNECTION=postgres\nDATABASE_URL=postgres://postgres@127.0.0.1/laravel\nSESSION_DRIVER=database\nCACHE_STORE=database\nQUEUE_CONNECTION=database\nDB_WRITE_URL=postgres://sample:example@localhost/sample\nCUSTOM_APP_VALUE=true\n"
			if e := os.WriteFile(filepath.Join(path, ".env.example"), []byte(example), 0600); e != nil {
				t.Fatal(e)
			}
			root, e := os.OpenRoot(path)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			req := ProvisionRequest{Domain: "rust.example.test", AppPort: 9079, DatabaseEngine: engine}
			if engine != "" {
				req.DatabaseName, req.DatabaseUser, req.DatabasePassword = "app", "app_user", "secret#percent%"
			}
			result, e := (&LaravelRustApp{}).initialEnvironment(root, req)
			if e != nil {
				t.Fatal(e)
			}
			for _, retained := range []string{"# project settings", "APP_NAME='Example Rust'", "APP_KEY=base64:existing", "CUSTOM_APP_VALUE=true", "APP_URL=http://rust.example.test", "SERVER_PORT=9079"} {
				if !strings.Contains(result, retained) {
					t.Fatalf("missing %q", retained)
				}
			}
			if strings.Contains(result, "sample:example") {
				t.Fatal("sample database secret survived provisioning")
			}
			want := "DATABASE_URL=''"
			if engine != "" {
				want = "DATABASE_URL='" + engine + "://app_user:secret%23percent%25@127.0.0.1:"
			}
			if !strings.Contains(result, want) {
				t.Fatalf("missing %q", want)
			}
			if !strings.Contains(result, "\nDB_CONNECTION="+engine+"\n") {
				t.Fatalf("incorrect DB_CONNECTION for %q", engine)
			}
			if engine == "" {
				for _, value := range []string{"SESSION_DRIVER=cookie", "CACHE_STORE=memory", "QUEUE_CONNECTION=sync"} {
					if !strings.Contains(result, "\n"+value+"\n") {
						t.Fatalf("disconnected site retained a database-backed setting: %s", value)
					}
				}
			}
			if e := os.WriteFile(filepath.Join(path, ".env"), []byte(result), 0640); e != nil {
				t.Fatal(e)
			}
			if _, e := (&LaravelRustApp{}).initialEnvironment(root, req); e == nil {
				t.Fatal("existing .env would be overwritten")
			}
		})
	}
}
