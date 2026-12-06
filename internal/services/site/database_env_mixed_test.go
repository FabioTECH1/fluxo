package site

import (
	"fluxo/internal/services/laravelrust"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMixedNewlineEnvironmentsPreserveUnrelatedBytes(t *testing.T) {
	for _, engine := range []string{"", "mysql", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			path := t.TempDir()
			example := "\ufeff# heading\nDATABASE_URL=sqlite::memory:\r\nAPP_KEY=keep-existing\nCUSTOM=keep\r\n"
			if e := os.WriteFile(filepath.Join(path, ".env.example"), []byte(example), 0600); e != nil {
				t.Fatal(e)
			}
			root, e := os.OpenRoot(path)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			req := ProvisionRequest{Domain: "mixed.test", AppPort: 9079, DatabaseEngine: engine}
			if engine != "" {
				req.DatabaseName = "mixed"
				req.DatabaseUser = "user"
				req.DatabasePassword = "dummy"
			}
			result, e := new(LaravelRustApp).initialEnvironment(root, req)
			if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(result, "APP_KEY=keep-existing\nCUSTOM=keep\r\n") {
				t.Fatal("unrelated bytes changed")
			}
			if e = os.WriteFile(filepath.Join(path, ".env"), []byte(result), 0600); e != nil {
				t.Fatal(e)
			}
			value, e := laravelrust.EnvValue(path, "DATABASE_URL")
			if e != nil {
				t.Fatal(e)
			}
			if engine == "" && value != "" || engine != "" && !strings.HasPrefix(value, engine+"://") {
				t.Fatalf("managed database override failed for %s", engine)
			}
		})
	}
	before := "\ufeffAPP_URL=http://old.test\nAPP_KEY=keep-existing\r\nCUSTOM=keep"
	after := mergeDotEnvValues(before, map[string]string{"APP_URL": "https://new.test"})
	if after != "\ufeffAPP_URL=https://new.test\nAPP_KEY=keep-existing\r\nCUSTOM=keep" {
		t.Fatal("SSL edit changed unrelated bytes")
	}
	secret := "KEY='first\nAPP_URL=inside-secret\r\nlast'\r\nAPP_URL=http://old.test\nCUSTOM=x\r\n"
	if got := mergeDotEnvValues(secret, map[string]string{"APP_URL": "https://new.test"}); got != strings.Replace(secret, "APP_URL=http://old.test", "APP_URL=https://new.test", 1) {
		t.Fatal("multiline secret changed")
	}
	if got := mergeDotEnvValues(secret, map[string]string{}); got != secret {
		t.Fatal("empty merge failed byte roundtrip")
	}
}
