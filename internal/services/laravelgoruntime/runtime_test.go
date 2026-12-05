package laravelgoruntime

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestHealthRequiresActualSuccessfulResponse(t *testing.T) {
	for _, status := range []int{200, 302, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/up" {
					t.Error("wrong health path")
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
			n, _ := strconv.Atoi(port)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := Health(ctx, Site{Port: n})
			if (err == nil) != (status == 200) {
				t.Fatalf("status %d: %v", status, err)
			}
		})
	}
}
func TestPreviousRejectsPointersOutsideReleaseTree(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".fluxo-go")
	os.MkdirAll(dir, 0755)
	for _, target := range []string{"releases/good", "/tmp/bad", "releases/../../bad", "releases/a/nested"} {
		path := filepath.Join(dir, "current")
		os.Remove(path)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		got, err := Previous(Site{Path: root})
		if target == "releases/good" {
			if err != nil || got != target {
				t.Fatalf("valid pointer: %q %v", got, err)
			}
		} else if err == nil {
			t.Fatalf("accepted %q", target)
		}
	}
}
