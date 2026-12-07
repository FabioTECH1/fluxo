package site

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func queueEnvironmentFixture(t *testing.T, content string) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, path
}

func TestQueueEnvironmentPreservesOtherStatementsAndRestoresExactBytes(t *testing.T) {
	for _, app := range []string{"laravel-go", "laravel-rust"} {
		for _, connection := range []string{"database", "redis", "sqs"} {
			t.Run(app+"/"+connection, func(t *testing.T) {
				before := "# keep\r\nAPP_KEY='unchanged'\nCUSTOM=\"first\nQUEUE_CONNECTION=inside\r\nlast\"\nQUEUE_CONNECTION=sync\r\nOTHER='value'\nQUEUE_CONNECTION=database\n"
				if app == "laravel-rust" {
					before = "\ufeff" + before
				}
				root, path := queueEnvironmentFixture(t, before)
				change, err := changeQueueEnvironmentAt(root, app, connection)
				if err != nil {
					t.Fatal(err)
				}
				after, _ := os.ReadFile(path)
				if !strings.Contains(string(after), "QUEUE_CONNECTION="+connection) || !strings.Contains(string(after), "CUSTOM=\"first\nQUEUE_CONNECTION=inside\r\nlast\"") || !strings.Contains(string(after), "APP_KEY='unchanged'") || !strings.Contains(string(after), "OTHER='value'") {
					t.Fatal("queue merge changed unrelated statements")
				}
				info, _ := os.Stat(path)
				if info.Mode().Perm() != 0600 {
					t.Fatal("queue merge broadened the file permissions")
				}
				if err := change.Verify(); err != nil {
					t.Fatal(err)
				}
				if err := change.Rollback(); err != nil {
					t.Fatal(err)
				}
				restored, _ := os.ReadFile(path)
				if string(restored) != before {
					t.Fatal("rollback did not restore the exact original file")
				}
			})
		}
	}
}

func TestQueueEnvironmentRollbackPreservesLaterUserEdits(t *testing.T) {
	root, path := queueEnvironmentFixture(t, "QUEUE_CONNECTION=sync\nCUSTOM=initial\n")
	change, err := changeQueueEnvironmentAt(root, "laravel-rust", "redis")
	if err != nil {
		t.Fatal(err)
	}
	current, _ := os.ReadFile(path)
	newer := string(current) + "USER_EDIT=keep-this\n"
	if err := os.WriteFile(path, []byte(newer), 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(change.Verify(), ErrQueueEnvironmentChanged) || !errors.Is(change.Rollback(), ErrQueueEnvironmentChanged) {
		t.Fatal("a newer environment was silently accepted or overwritten")
	}
	after, _ := os.ReadFile(path)
	if string(after) != newer {
		t.Fatal("rollback overwrote a newer user edit")
	}
}

func TestQueueEnvironmentRefusesKeyAndDatabaseAliasesWithoutWriting(t *testing.T) {
	for _, app := range []string{"laravel-go", "laravel-rust"} {
		for _, key := range []string{"APP_KEY", "DATABASE_URL"} {
			t.Run(app+"/"+key, func(t *testing.T) {
				before := "QUEUE_CONNECTION=database\n" + key + "=${QUEUE_CONNECTION}\n"
				root, path := queueEnvironmentFixture(t, before)
				if _, err := changeQueueEnvironmentAt(root, app, "redis"); err == nil {
					t.Fatal("queue selection would silently change a key or database setting")
				}
				after, _ := os.ReadFile(path)
				if string(after) != before {
					t.Fatal("refused queue selection wrote the environment")
				}
			})
		}
	}
}

func TestQueueEnvironmentRefusesSymlinksAndReadsLatestContents(t *testing.T) {
	root, path := queueEnvironmentFixture(t, "QUEUE_CONNECTION=sync\nCUSTOM=first\n")
	latest := "QUEUE_CONNECTION=sync\nCUSTOM=latest\n"
	if err := os.WriteFile(path, []byte(latest), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := changeQueueEnvironmentAt(root, "laravel-go", "sqs"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "CUSTOM=latest") {
		t.Fatal("queue selection used an old browser snapshot")
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".env.saved", path); err != nil {
		t.Fatal(err)
	}
	if _, err := changeQueueEnvironmentAt(root, "laravel-go", "redis"); err == nil {
		t.Fatal("queue selection followed a replaced environment symlink")
	}
	preserved, _ := os.ReadFile(path + ".saved")
	if string(preserved) != string(after) {
		t.Fatal("refused queue selection changed the symlink target")
	}
}
