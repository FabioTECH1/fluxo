package phpmyadmin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhpMyAdminLinkActivation(t *testing.T) {
	dir := t.TempDir()
	enabled := filepath.Join(dir, "sites-enabled", filepath.Base(nginxEnabled))
	available := filepath.Join(dir, filepath.Base(nginxAvailable))
	if err := os.WriteFile(available, []byte(renderNginxConfig("/run/php/php8.4-fpm.sock")), 0644); err != nil {
		t.Fatal(err)
	}
	if err := replaceSymlink(available, enabled); err != nil {
		t.Fatal(err)
	}
	// A neighbouring configuration with the former staging name is unrelated.
	if err := os.WriteFile(enabled+".tmp", []byte("# unrelated configuration\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := replaceSymlink(available, enabled); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(enabled); err != nil || target != available {
		t.Fatalf("wrong phpMyAdmin target %q: %v", target, err)
	}
	if _, err := os.Stat(enabled + ".tmp"); err != nil {
		t.Fatal(err)
	}
	t.Run("nginx", func(t *testing.T) {
		binary, err := exec.LookPath("nginx")
		if err != nil {
			t.Skip("requires nginx")
		}
		params, err := os.ReadFile("/etc/nginx/fastcgi_params")
		if os.IsNotExist(err) {
			t.Skip("requires Ubuntu Nginx fastcgi_params")
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fastcgi_params"), params, 0600); err != nil {
			t.Fatal(err)
		}
		config := fmt.Sprintf("pid %s/nginx.pid; error_log stderr; events {} http { access_log off; include %s/sites-enabled/*; }", dir, dir)
		if err := os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		dump, err := exec.Command(binary, "-p", dir+"/", "-c", "nginx.conf", "-T", "-e", "stderr").CombinedOutput()
		if err != nil || strings.Count(string(dump), "listen "+listenAddress+";") != 1 {
			t.Fatalf("invalid phpMyAdmin listener: %v\n%s", err, dump)
		}
	})
}
