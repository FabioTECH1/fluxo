package nginx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSymlinkPublication(t *testing.T) {
	for _, name := range []string{"example.test", panelSiteName, "fluxo-phpmyadmin"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			enabled := filepath.Join(dir, "sites-enabled")
			if err := os.Mkdir(enabled, 0700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(enabled, name)
			// The old staging name could itself belong to a different site.
			if err := os.WriteFile(link+".tmp", []byte("# unrelated site"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := ReplaceSymlink("../old", link); err != nil {
				t.Fatal(err)
			}
			orphan, err := stageSymlink("../missing", link)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Dir(orphan) != dir || !strings.HasPrefix(filepath.Base(orphan), ".") {
				t.Fatalf("exposed staging link %s", orphan)
			}
			if got, err := os.Readlink(link); err != nil || got != "../old" {
				t.Fatalf("staging modified current link %q: %v", got, err)
			}
			if err := ReplaceSymlink("../new", link); err != nil {
				t.Fatal(err)
			}
			if got, err := os.Readlink(link); err != nil || got != "../new" {
				t.Fatalf("replacement %q: %v", got, err)
			}
			if raw, err := os.ReadFile(link + ".tmp"); err != nil || string(raw) != "# unrelated site" {
				t.Fatal("overwrote unrelated site")
			}
			if target, err := os.Readlink(orphan); err != nil || target != "../missing" {
				t.Fatal("removed another operation's staging link")
			}
			if err := ReplaceSymlink("bad", enabled); err == nil {
				t.Fatal("replaced a directory")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
				t.Fatal("failed rename leaked staging entry")
			}
		})
	}
}

func TestNginxIgnoresInterruptedLinks(t *testing.T) {
	binary, err := exec.LookPath("nginx")
	if err != nil {
		t.Skip("requires nginx")
	}
	dir := t.TempDir()
	enabled := filepath.Join(dir, "sites-enabled")
	if err := os.Mkdir(enabled, 0700); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "nginx.conf")
	raw := fmt.Sprintf("pid %s/nginx.pid; error_log stderr; events {} http { access_log off; include %s/*; }", dir, enabled)
	if err := os.WriteFile(conf, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"example.test", panelSiteName, "fluxo-phpmyadmin"} {
		link := filepath.Join(enabled, name)
		if _, err := stageSymlink("../missing", link); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# active "+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := ReplaceSymlink("../"+name, link); err != nil {
			t.Fatal(err)
		}
	}
	dump, err := exec.Command(binary, "-p", dir+"/", "-c", conf, "-T", "-e", "stderr").CombinedOutput()
	if err != nil {
		t.Fatalf("Nginx rejected interrupted staging: %v\n%s", err, dump)
	}
	if strings.Count(string(dump), "# active ") != 3 {
		t.Fatalf("missing active configurations: %s", dump)
	}
}

func TestNginxWritePreservesNeighbouringSite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.test")
	if err := os.WriteFile(path+".tmp", []byte("other site"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeNginxFile(path, []byte("updated"), 0644); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ".tmp"); err != nil || string(b) != "other site" {
		t.Fatal("changed neighbouring configuration")
	}
}
