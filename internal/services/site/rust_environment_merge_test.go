package site

import (
	"fluxo/internal/services/laravelrust"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustEnvironmentMergeTracksWholeValueSyntax(t *testing.T) {
	for _, endings := range [][2]string{{"\n", "\r\n"}, {"\r\n", "\n"}} {
		a, b := endings[0], endings[1]
		for _, span := range [][2]string{{`CUSTOM=prefix"first`, `last"`}, {`CUSTOM='prefix'"first`, `last"`}, {`CUSTOM="prefix"'first`, `last'`}, {`CUSTOM=prefix'first`, `last'`}, {`CUSTOM="literal\"quote""first`, `last"`}} {
			for _, url := range []string{"https://example.test", "http://example.test"} {
				before := "\ufeff" + span[0] + a + "APP_URL=inside-value" + b + span[1] + a + "APP_KEY=keep" + b + "APP_URL=original" + a
				after, err := mergeRustDotEnvValues(before, map[string]string{"APP_URL": url})
				if err != nil {
					t.Fatal(err)
				}
				want := strings.Replace(before, "APP_URL=original", "APP_URL="+url, 1)
				if after != want {
					t.Fatal("SSL edit changed bytes outside the actual managed assignment")
				}
				first, err := laravelrust.ParseEnvValue([]byte(before), "CUSTOM")
				if err != nil {
					t.Fatal(err)
				}
				last, err := laravelrust.ParseEnvValue([]byte(after), "CUSTOM")
				if err != nil || first != last {
					t.Fatal("custom multiline value changed")
				}
				if got, err := mergeRustDotEnvValues(before, map[string]string{}); err != nil || got != before {
					t.Fatal("empty merge changed bytes")
				}
				if os.Getenv("FLUXO_TEST_RUST_DOTENV") != "" {
					if readPinnedRustValue(t, before, "CUSTOM") != readPinnedRustValue(t, after, "CUSTOM") {
						t.Fatal("pinned framework observed a different custom value")
					}
				}
			}
		}
	}
	for _, value := range []string{"\ufeffCUSTOM=keep", "# keep\r\nCUSTOM=keep\n"} {
		after, err := mergeRustDotEnvValues(value, map[string]string{"APP_URL": "https://example.test"})
		if err != nil || !strings.HasPrefix(after, value) {
			t.Fatal("missing-key insertion changed unrelated content")
		}
	}
	if _, err := mergeRustDotEnvValues("APP_URL=old\nCUSTOM=\"unclosed", map[string]string{"APP_URL": "https://example.test"}); err == nil {
		t.Fatal("invalid environment could be rewritten")
	}
}
func TestRustInitializationPreservesKeyAcrossManagedAliasChanges(t *testing.T) {
	const key = "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	for _, alias := range []string{"DB_WRITE_URL", "MATERIAL"} {
		path := t.TempDir()
		before := alias + "=" + key + "\nAPP_KEY=${" + alias + "}\nCUSTOM=keep\n"
		if err := os.WriteFile(filepath.Join(path, ".env.example"), []byte(before), 0600); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		after, err := new(LaravelRustApp).initialEnvironment(root, ProvisionRequest{Domain: "keys.test", AppPort: 8080})
		if err != nil {
			t.Fatal(err)
		}
		got, err := laravelrust.ParseEnvValue([]byte(after), "APP_KEY")
		if err != nil || got != key {
			t.Fatal("effective supplied key changed after production settings merge")
		}
		if os.Getenv("FLUXO_TEST_RUST_DOTENV") != "" && readPinnedRustValue(t, before, "APP_KEY") != readPinnedRustValue(t, after, "APP_KEY") {
			t.Fatal("pinned framework observed a changed supplied application key")
		}
		if alias == "MATERIAL" && !strings.Contains(after, "APP_KEY=${MATERIAL}\n") {
			t.Fatal("unchanged alias was unnecessarily rewritten")
		}
		if !strings.Contains(after, "CUSTOM=keep\n") {
			t.Fatal("custom bytes changed")
		}
		if err := os.WriteFile(filepath.Join(path, ".env"), []byte(after), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := new(LaravelRustApp).initialEnvironment(root, ProvisionRequest{Domain: "keys.test"}); err == nil {
			t.Fatal("existing key could be regenerated")
		}
		preserved, err := os.ReadFile(filepath.Join(path, ".env"))
		if err != nil || string(preserved) != after {
			t.Fatal("existing environment changed")
		}
	}
}

func readPinnedRustValue(t *testing.T, data, key string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Getenv("FLUXO_TEST_RUST_DOTENV"), path, key)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "LANG=C"}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal("pinned framework parser refused the environment fixture")
	}
	return string(output)
}
