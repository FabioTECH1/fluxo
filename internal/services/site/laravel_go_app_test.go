package site

import (
	"net/url"
	"strings"
	"testing"
)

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
