package site

import (
	"net/url"
	"strings"
	"testing"
)

func TestLaravelGoEnvironmentUsesDedicatedPostgresAndRetention(t *testing.T) {
	app := Resolve("laravel-go")
	if _, ok := app.(*LaravelGoApp); !ok {
		t.Fatalf("wrong provisioner: %T", app)
	}
	password := "quote' dollar$@/:#"
	env := app.DefaultEnv(ProvisionRequest{Domain: "go.example.test", AppPort: 18746, DatabaseName: "app_db", DatabaseUser: "app_user", DatabasePassword: password})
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
	if got != password {
		t.Fatalf("password did not roundtrip")
	}
	if value.User.Username() != "app_user" || value.Path != "/app_db" {
		t.Fatal("wrong application identity")
	}
	if strings.Contains(env, "DB_PASSWORD=") || !strings.Contains(env, "QUEUE_CONNECTION=database") || !strings.Contains(env, "INERTIA_SSR=false") {
		t.Fatal("incorrect Go defaults")
	}
	if _, ok := Resolve("laravel").(*LaravelApp); !ok {
		t.Fatal("PHP Laravel provisioner changed")
	}
}
