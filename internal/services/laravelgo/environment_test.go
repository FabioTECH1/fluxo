package laravelgo

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestQueueConnectionReadsOnlyBoundedRegularEnvironment(t *testing.T) {
	for _, kind := range []string{"regular", "symlink", "fifo", "oversized", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			name := filepath.Join(dir, ".env")
			var err error
			switch kind {
			case "regular":
				err = os.WriteFile(name, []byte("# comment\r\nexport QUEUE_CONNECTION='database'\r\nDATABASE_PASSWORD=local-test-only\n"), 0600)
			case "symlink":
				err = os.Symlink("missing-target", name)
			case "fifo":
				err = syscall.Mkfifo(name, 0600)
			case "oversized":
				err = os.WriteFile(name, []byte(strings.Repeat("x", (1<<20)+1)), 0600)
			case "directory":
				err = os.Mkdir(name, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			type result struct {
				value string
				err   error
			}
			done := make(chan result, 1)
			go func() { value, err := QueueConnection(dir); done <- result{value, err} }()
			select {
			case got := <-done:
				if kind == "regular" {
					if got.err != nil || got.value != "database" {
						t.Fatalf("value=%q err=%v", got.value, got.err)
					}
				} else if got.err == nil || got.value != "" {
					t.Fatalf("accepted %s environment", kind)
				}
			case <-time.After(time.Second):
				t.Fatalf("blocked reading %s environment", kind)
			}
		})
	}
}

func TestQueueConnectionUsesFrameworkDuplicateAndExpansionRules(t *testing.T) {
	for _, tc := range []struct{ content, want string }{
		{"QUEUE_CONNECTION=sync\nQUEUE_CONNECTION=redis\n", "redis"},
		{"DRIVER=sqs\nQUEUE_CONNECTION=${DRIVER}\n", "sqs"},
		{"CUSTOM=\"first\nQUEUE_CONNECTION=sqs\nlast\"\nQUEUE_CONNECTION=database\n", "database"},
		{"QUEUE_CONNECTION=redis # comment\n", "redis"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(tc.content), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := QueueConnection(dir)
		if err != nil || got != tc.want {
			t.Fatalf("connection %q, error %v; want %q", got, err, tc.want)
		}
	}
}
