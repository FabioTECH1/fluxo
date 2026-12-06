package site

import (
	"encoding/base64"
	"fluxo/internal/services/laravelrust"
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

func TestCompiledTemplateBOMCannotOverrideManagedValues(t *testing.T) {
	for _, engine := range []string{"", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			path := t.TempDir()
			example := "\ufeffDATABASE_URL=sqlite::memory:\r\nAPP_KEY=base64:keep\r\nCUSTOM='keep me'\r\n"
			if err := os.WriteFile(filepath.Join(path, ".env.example"), []byte(example), 0600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(path)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			req := ProvisionRequest{Domain: "bom.test", AppPort: 8081, DatabaseEngine: engine}
			if engine != "" {
				req.DatabaseName = "app"
				req.DatabaseUser = "app_user"
				req.DatabasePassword = "example"
			}
			app := &LaravelRustApp{}
			result, err := app.initialEnvironment(root, req)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(result, "DATABASE_URL=") != 1 || !strings.HasPrefix(result, "\ufeff") || !strings.Contains(result, "CUSTOM='keep me'\r\n") || !strings.Contains(result, "APP_KEY=base64:keep") {
				t.Fatal("BOM merge duplicated assignment or changed custom settings")
			}
			if err := os.WriteFile(filepath.Join(path, ".env"), []byte(result), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := laravelrust.EnvValue(path, "DATABASE_URL")
			if err != nil {
				t.Fatal(err)
			}
			line := strings.Split(strings.Split(app.DefaultEnv(req), "DATABASE_URL=")[1], "\n")[0]
			if got != strings.Trim(line, "'") {
				t.Fatalf("template overrode selected database: %q", got)
			}
			if _, err := app.initialEnvironment(root, req); err == nil {
				t.Fatal("existing environment was regenerated")
			}
			if after, err := os.ReadFile(filepath.Join(path, ".env")); err != nil || string(after) != result {
				t.Fatal("existing environment bytes changed")
			}
		})
	}
	for _, key := range []string{"APP_NAME", "APP_KEY"} {
		if !hasDotEnvValue("\ufeff"+key+"='keep'\n", key) {
			t.Fatalf("BOM hid existing %s", key)
		}
	}
	for _, scheme := range []string{"https://", "http://"} {
		before := "\ufeffAPP_URL=http://old.test\r\nCUSTOM=keep\r\n"
		after := mergeDotEnvValues(before, map[string]string{"APP_URL": scheme + "bom.test"})
		if after != "\ufeffAPP_URL="+scheme+"bom.test\r\nCUSTOM=keep\r\n" {
			t.Fatal("BOM URL transition failed")
		}
	}
}

func TestRustTemplateUsesFirstEffectiveApplicationValues(t *testing.T) {
	for _, firstEmpty := range []bool{false, true} {
		for _, newline := range []string{"\n", "\r\n"} {
			path := t.TempDir()
			first, last := "base64:existing-project-key", ""
			if firstEmpty {
				first, last = last, first
			}
			example := "\ufeffAPP_KEY=" + first + newline + "APP_KEY=" + last + newline + "APP_NAME=First" + newline + "APP_NAME=" + newline + "CUSTOM=preserved" + newline
			if err := os.WriteFile(filepath.Join(path, ".env.example"), []byte(example), 0600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(path)
			if err != nil {
				t.Fatal(err)
			}
			result, err := new(LaravelRustApp).initialEnvironment(root, ProvisionRequest{Domain: "keys.test", AppPort: 8081})
			root.Close()
			if err != nil {
				t.Fatal(err)
			}
			key, err := laravelrust.ParseEnvValue([]byte(result), "APP_KEY")
			if err != nil {
				t.Fatal(err)
			}
			if firstEmpty {
				raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(key, "base64:"))
				if err != nil || len(raw) != 32 {
					t.Fatal("missing first key did not receive a generated application key")
				}
			} else if key != first {
				t.Fatal("populated first application key was replaced")
			}
			if name, err := laravelrust.ParseEnvValue([]byte(result), "APP_NAME"); err != nil || name != "First" {
				t.Fatal("first application name was replaced")
			}
			if !strings.Contains(result, "CUSTOM=preserved"+newline) {
				t.Fatal("unrelated bytes changed")
			}
			if err := os.WriteFile(filepath.Join(path, ".env"), []byte(result), 0600); err != nil {
				t.Fatal(err)
			}
			root, err = os.OpenRoot(path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = new(LaravelRustApp).initialEnvironment(root, ProvisionRequest{Domain: "keys.test", AppPort: 8081})
			root.Close()
			if err == nil {
				t.Fatal("existing application environment could be regenerated")
			}
			after, err := os.ReadFile(filepath.Join(path, ".env"))
			if err != nil || string(after) != result {
				t.Fatal("existing key or bytes changed")
			}
		}
	}
	// The shared Go initializer keeps its independently verified last-value policy.
	if hasDotEnvValue("APP_NAME=first\nAPP_NAME=\n", "APP_NAME") {
		t.Fatal("Go/PHP helper changed duplicate precedence")
	}
}
