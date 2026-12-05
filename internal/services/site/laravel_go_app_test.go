package site

import (
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoInitialEnvironmentPreservesProjectExampleAndManagedOverrides(t *testing.T) {
	for _, engine := range []string{"", "mysql", "mariadb", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			dir := t.TempDir()
			example := "# Application settings\r\nAPP_NAME='My project'\r\nAPP_KEY='existing-project-key'\r\nAPP_ENV=local\r\nAPP_DEBUG=true\r\nAPP_URL=http://localhost\r\nDATABASE_URL='postgres://sample:sample@localhost/example'\r\nSESSION_DRIVER=database\r\nCACHE_STORE=database\r\nQUEUE_CONNECTION=database\r\nSERVER_HOST=0.0.0.0\r\nSERVER_PORT=8000\r\nLOG_CHANNEL=custom\r\nCUSTOM_SETTING='keep me'\r\nMAIL_HOST=mail.example.test\r\n"
			if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte(example), 0644); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			req := ProvisionRequest{Domain: "go.example.test", AppPort: 18746}
			if engine != "" {
				req.DatabaseEngine = engine
				req.DatabaseName = "app_db"
				req.DatabaseUser = "app_user"
				req.DatabasePassword = "p'@#word"
			}
			content, err := (&LaravelGoApp{}).initialEnvironment(root, req)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"# Application settings\r\n", "APP_NAME='My project'", "APP_KEY='existing-project-key'", "APP_ENV=production", "APP_DEBUG=false", "APP_URL=http://go.example.test", "SERVER_HOST=127.0.0.1", "SERVER_PORT=18746", "CUSTOM_SETTING='keep me'", "MAIL_HOST=mail.example.test", "LOG_CHANNEL=custom"} {
				if !strings.Contains(content, want) {
					t.Fatalf("missing preserved/managed setting %q", want)
				}
			}
			if strings.Contains(content, "sample:sample") || strings.Contains(content, "DB_PASSWORD=") {
				t.Fatal("inherited an example database or PHP connection")
			}
			for _, key := range []string{"SESSION_DRIVER", "CACHE_STORE", "QUEUE_CONNECTION", "DATABASE_URL"} {
				for _, line := range strings.Split((&LaravelGoApp{}).DefaultEnv(req), "\n") {
					if strings.HasPrefix(line, key+"=") && !strings.Contains(content, line) {
						t.Fatalf("wrong %s override", key)
					}
				}
			}
		})
	}
}

func TestGoInitialEnvironmentFallbackGeneratesKeysAndNeverReplacesExistingEnvironment(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	app := &LaravelGoApp{}
	req := ProvisionRequest{Domain: "go.example.test", AppPort: 18746}
	first, err := app.initialEnvironment(root, req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.initialEnvironment(root, req)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("reused a generated application key")
	}
	for _, line := range strings.Split(first, "\n") {
		if strings.HasPrefix(line, "APP_KEY=base64:") {
			key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "APP_KEY=base64:"))
			if err != nil || len(key) != 32 {
				t.Fatal("invalid generated key")
			}
		}
	}
	for _, example := range []string{"APP_NAME=''\nAPP_KEY=\n", "APP_KEY=\"\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte(example), 0644); err != nil {
			t.Fatal(err)
		}
		content, err := app.initialEnvironment(root, req)
		if err != nil || !strings.Contains(content, "APP_KEY=base64:") || !strings.Contains(content, "APP_NAME=Fluxo") {
			t.Fatalf("blank example defaults not filled: %v", err)
		}
	}
	existing := []byte("APP_KEY=never-rotate\nCUSTOM=keep\n")
	if err := os.WriteFile(filepath.Join(dir, ".env"), existing, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := app.initialEnvironment(root, req); err == nil {
		t.Fatal("accepted replacing an existing environment")
	}
	got, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil || string(got) != string(existing) {
		t.Fatal("changed the existing environment")
	}
}

func TestGoEnvironmentRejectsUnsafeExampleFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			filename := filepath.Join(dir, ".env.example")
			switch kind {
			case "symlink":
				if err := os.Symlink("/etc/passwd", filename); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(filename, 0755); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.WriteFile(filename, make([]byte, (1<<20)+1), 0644); err != nil {
					t.Fatal(err)
				}
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if _, err := (&LaravelGoApp{}).initialEnvironment(root, ProvisionRequest{}); err == nil {
				t.Fatal("accepted unsafe example")
			}
		})
	}
}

func TestLaravelGoEnvironmentUsesSelectedDatabaseAndRetention(t *testing.T) {
	app := Resolve("laravel-go")
	if _, ok := app.(*LaravelGoApp); !ok {
		t.Fatalf("wrong provisioner: %T", app)
	}
	password := "quote' dollar$@/:#?&=\\backslash"
	for _, engine := range []string{"postgres", "mysql", "mariadb"} {
		t.Run(engine, func(t *testing.T) {
			env := app.DefaultEnv(ProvisionRequest{Domain: "go.example.test", AppPort: 18746, DatabaseEngine: engine, DatabaseName: "app_db", DatabaseUser: "app_user", DatabasePassword: password})
			var raw string
			for _, line := range strings.Split(env, "\n") {
				if strings.HasPrefix(line, "DATABASE_URL=") {
					raw = strings.Trim(strings.TrimPrefix(line, "DATABASE_URL="), "'")
				}
			}
			value, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := value.User.Password()
			if got != password || value.User.Username() != "app_user" || value.Path != "/app_db" || value.Scheme != engine {
				t.Fatalf("wrong application connection: %s", engine)
			}
			port := "3306"
			if engine == "postgres" {
				port = "5432"
			}
			if value.Host != "127.0.0.1:"+port {
				t.Fatalf("wrong endpoint: %s", value.Host)
			}
			if strings.Contains(env, "DB_PASSWORD=") || !strings.Contains(env, "QUEUE_CONNECTION=database") || !strings.Contains(env, "INERTIA_SSR=false") {
				t.Fatal("incorrect Go defaults")
			}
		})
	}
	if _, ok := Resolve("laravel").(*LaravelApp); !ok {
		t.Fatal("PHP Laravel provisioner changed")
	}
}

func TestLaravelGoWithoutAttachedDatabaseUsesDatabaseFreeDefaults(t *testing.T) {
	app := &LaravelGoApp{}
	env := app.DefaultEnv(ProvisionRequest{Domain: "go.example.test", AppPort: 18746})
	for _, want := range []string{"DATABASE_URL=''\n", "SESSION_DRIVER=cookie\n", "CACHE_STORE=memory\n", "QUEUE_CONNECTION=sync\n"} {
		if !strings.Contains(env, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(env, "=database") || strings.Contains(app.DefaultDeployScript("", "", ""), "./app migrate") {
		t.Fatal("database-free provisioning forces a database")
	}
}
