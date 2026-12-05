package nginx

import (
	"strings"
	"testing"
)

func TestLaravelGoRendersOnlyLoopbackProxy(t *testing.T) {
	output := renderSiteTemplate("go.example.test", "/home/fluxo/go.example.test/public", "", "laravel-go", 18746, "", "", "", "", nil)
	if !strings.Contains(output, "proxy_pass http://127.0.0.1:18746;") || strings.Contains(output, "fastcgi_pass") || strings.Contains(output, "php-fpm") {
		t.Fatal("Go must render reverse proxy without PHP FPM")
	}
}
