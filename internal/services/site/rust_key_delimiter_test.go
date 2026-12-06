package site

import (
	"fluxo/internal/services/laravelrust"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRustKeyLiteralizationDelimiterSafety(t *testing.T) {
	for _, tc := range []struct {
		name, tail string
		unsafe     bool
	}{
		{"plain", "X", false},
		{"one-backslash", "\\", true},
		{"two-backslashes", "\\\\", false},
		{"three-backslashes", "\\\\\\", true},
		{"apostrophe", "'", true},
	} {
		for _, alias := range []string{"DB_WRITE_URL", "MATERIAL", ""} {
			label := alias
			if label == "" {
				label = "literal"
			}
			t.Run(tc.name+"/"+label, func(t *testing.T) {
				key := strings.Repeat("k", 32-len(tc.tail)) + tc.tail
				before := "APP_KEY=" + strconv.Quote(key) + "\nCUSTOM=keep\n"
				if alias != "" {
					before = alias + "=" + strconv.Quote(key) + "\nAPP_KEY=${" + alias + "}\nCUSTOM=keep\n"
				}
				got, err := laravelrust.ParseEnvValue([]byte(before), "APP_KEY")
				if err != nil || got != key {
					t.Fatal("invalid input fixture")
				}
				var pinnedBefore string
				if os.Getenv("FLUXO_TEST_RUST_DOTENV") != "" {
					pinnedBefore = readPinnedRustValue(t, before, "APP_KEY")
				}
				path := t.TempDir()
				example := filepath.Join(path, ".env.example")
				if err := os.WriteFile(example, []byte(before), 0600); err != nil {
					t.Fatal(err)
				}
				root, err := os.OpenRoot(path)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				after, err := new(LaravelRustApp).initialEnvironment(root, ProvisionRequest{Domain: "keys.test", AppPort: 8080})
				if alias == "DB_WRITE_URL" && tc.unsafe {
					if err == nil || after != "" {
						t.Fatal("unsafe key conversion returned writable bytes")
					}
				} else {
					if err != nil {
						t.Fatal("supported unchanged or safe key refused")
					}
					got, err = laravelrust.ParseEnvValue([]byte(after), "APP_KEY")
					if err != nil || got != key {
						t.Fatal("effective key changed")
					}
					if os.Getenv("FLUXO_TEST_RUST_DOTENV") != "" && pinnedBefore != readPinnedRustValue(t, after, "APP_KEY") {
						t.Fatal("pinned framework observed a changed key")
					}
					if alias == "MATERIAL" && !strings.Contains(after, "APP_KEY=${MATERIAL}\n") {
						t.Fatal("unchanged alias rewritten")
					}
				}
				if _, err := os.Lstat(filepath.Join(path, ".env")); !os.IsNotExist(err) {
					t.Fatal("initializer created an environment file")
				}
				current, err := os.ReadFile(example)
				if err != nil || string(current) != before {
					t.Fatal("template was changed")
				}
				if err := os.WriteFile(filepath.Join(path, ".env"), []byte(before), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := new(LaravelRustApp).initialEnvironment(root, ProvisionRequest{Domain: "keys.test"}); err == nil {
					t.Fatal("existing environment admitted")
				}
				current, err = os.ReadFile(filepath.Join(path, ".env"))
				if err != nil || string(current) != before {
					t.Fatal("existing environment changed")
				}
			})
		}
	}
}
