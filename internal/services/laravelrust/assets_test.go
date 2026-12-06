package laravelrust

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustCaptureRejectsRuntimeInputDriftAndFinalAliases(t *testing.T) {
	root := t.TempDir()
	dest := assetCandidate(t, root, "20261206121212-1")
	assetFile(t, root, ".env", "DATABASE_URL=mysql://user@localhost/db\nINERTIA_SSR=true\n")
	assetFile(t, root, "storage/app/private/secret", "private data")
	for _, name := range []string{".env", "storage"} {
		if err := os.Symlink(filepath.Join(root, name), filepath.Join(dest, name)); err != nil {
			t.Fatal(err)
		}
	}
	assetFile(t, dest, "app", "binary fixture")
	assetFile(t, dest, "bootstrap/ssr/app.js", "fresh bundle")
	assetFile(t, dest, "public/nested/css", "public")
	verify := func() error { return VerifyCapturedAssets(root, dest, "mysql", true) }
	if err := verify(); err != nil {
		t.Fatal(err)
	}
	custom := exec.CommandContext(t.Context(), "/bin/bash", "-c",
		`printf 'DATABASE_URL=postgres://db/app\nINERTIA_SSR=true\n' > "$1/.env"`, "editable step", root)
	if err := custom.Run(); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil || !strings.Contains(err.Error(), "changed database drivers") {
		t.Fatalf("effective driver drift accepted: %v", err)
	}
	assetFile(t, root, ".env", "DATABASE_URL=mysql://another@localhost/db\nINERTIA_SSR=true\nOTHER=allowed\n")
	if err := verify(); err != nil {
		t.Fatal(err)
	}
	hardlink := filepath.Join(dest, "public/nested/post-copy-alias")
	if err := os.Link(filepath.Join(root, "storage/app/private/secret"), hardlink); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil {
		t.Fatal("post-copy hard link was accepted")
	}
	if err := os.Remove(hardlink); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(dest, "bootstrap/ssr/app.js")
	if err := os.Remove(bundle); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bundle, 0755); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil {
		t.Fatal("directory was accepted as the final SSR bundle")
	}
}

func assetFile(t *testing.T, root, name, data string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func assetCandidate(t *testing.T, root, id string) string {
	t.Helper()
	path := filepath.Join(root, ReleaseDirectory, "releases", id)
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRustAssetsRefusePrivateSourceLinks(t *testing.T) {
	for _, name := range []string{"public", "web/public", "resources", "web/resources/views", "public/nested", "web/bootstrap/ssr"} {
		t.Run(name, func(t *testing.T) {
			source := t.TempDir()
			dest := assetCandidate(t, source, "20261206121212-1")
			assetFile(t, source, "storage/app/private/marker", "only private storage")
			point := filepath.Join(source, name)
			if err := os.MkdirAll(filepath.Dir(point), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(source, "storage/app/private"), point); err != nil {
				t.Fatal(err)
			}
			if err := CopyAssets(source, dest, "web", "web", strings.Contains(name, "ssr")); err == nil {
				t.Fatal("source link accepted")
			}
			if _, err := os.Stat(filepath.Join(dest, "public/marker")); !os.IsNotExist(err) {
				t.Fatal("private marker was served")
			}
		})
	}
}

func TestRustSSRFreshBundleAndWorkspaceAssets(t *testing.T) {
	source := t.TempDir()
	dest := assetCandidate(t, source, "20261206121212-1")
	assetFile(t, source, "web/bootstrap/ssr/app.js", "stale")
	assetFile(t, source, "web/resources/views/index.html", "fresh view")
	assetFile(t, source, "web/public/app.css", "css")
	if err := PrepareAssets(source, "web"); err != nil {
		t.Fatal(err)
	}
	if err := CopyAssets(source, dest, "web", "web", true); err == nil {
		t.Fatal("stale SSR was accepted")
	}
	assetFile(t, source, "web/bootstrap/ssr/app.js", "fresh bundle")
	if err := CopyAssets(source, dest, "web", "web", true); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"public/app.css": "css", "resources/views/index.html": "fresh view", "bootstrap/ssr/app.js": "fresh bundle"} {
		got, err := os.ReadFile(filepath.Join(dest, path))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v", path, got, err)
		}
	}
	noSSR := assetCandidate(t, source, "20261206121212-2")
	if err := CopyAssets(source, noSSR, "web", "web", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(noSSR, "bootstrap")); !os.IsNotExist(err) {
		t.Fatal("SSR copied while off")
	}
	for _, v := range []string{"true", "YES", "1", "on", "(true)"} {
		if yes, err := SSREnabled(v); !yes || err != nil {
			t.Fatalf("invalid SSR true %s", v)
		}
	}
	for _, v := range []string{"false", "0", "no", "off", "(false)", "", "null", "(null)", "empty", "(empty)"} {
		if yes, err := SSREnabled(v); yes || err != nil {
			t.Fatalf("invalid SSR false %s", v)
		}
	}
}

func TestRustAssetsRejectReplacedDestinationAncestor(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	dest := assetCandidate(t, root, "20261206121212-1")
	external := assetCandidate(t, outside, "20261206121212-1")
	assetFile(t, root, "public/app.css", "css")
	releases := filepath.Dir(dest)
	if err := os.Rename(releases, releases+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(external), releases); err != nil {
		t.Fatal(err)
	}
	if err := CopyAssets(root, dest, ".", ".", false); err == nil {
		t.Fatal("changed destination ancestor was accepted")
	}
	if _, err := os.Stat(filepath.Join(external, "public")); !os.IsNotExist(err) {
		t.Fatal("capture wrote assets outside release tree")
	}
}

func TestRustAssetsRejectExistingFileAlias(t *testing.T) {
	root := t.TempDir()
	dest := assetCandidate(t, root, "20261206121212-1")
	assetFile(t, root, "public/app.css", "css")
	assetFile(t, root, "private", "private bytes")
	if err := os.Mkdir(filepath.Join(dest, "public"), 0755); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(root, "private")
	if err := os.Link(private, filepath.Join(dest, "public/app.css")); err != nil {
		t.Fatal(err)
	}
	if err := CopyAssets(root, dest, ".", ".", false); err == nil {
		t.Fatal("destination alias was accepted")
	}
	data, err := os.ReadFile(private)
	if err != nil || string(data) != "private bytes" {
		t.Fatalf("capture changed the aliased file: %q, %v", data, err)
	}
}
