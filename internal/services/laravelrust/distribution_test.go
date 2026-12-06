package laravelrust

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustReleaseMetadataBindsHostVersionComponentsAndDigests(t *testing.T) {
	target, _, err := HostTarget()
	if err != nil {
		t.Skip(err)
	}
	digest := strings.Repeat("f", 64)
	content := "manifest-version='2'\ndate='2026-11-27'\n[pkg.rust]\nversion='1.100.1 (release)'\n"
	for _, name := range []string{"rustc", "cargo", "rust-std"} {
		content += fmt.Sprintf("[pkg.%s.target.%s]\navailable=true\nurl='%s2026-11-27/%s-1.100.1-%s.tar.gz'\nhash='%s'\n", name, target, distHost, name, target, digest)
	}
	release, err := parseManifest([]byte(content), "1.100")
	if err != nil || release.Version != "1.100.1" || release.Target != target || len(release.Components) != 3 {
		t.Fatalf("unexpected distribution: %+v, %v", release, err)
	}
	if _, err := parseManifest([]byte(content), "1.100.0"); err == nil {
		t.Fatal("mismatched exact release accepted")
	}
	otherHost := strings.Replace(content, distHost, "https://example.test/dist/", 1)
	if _, err := parseManifest([]byte(otherHost), "stable"); err == nil {
		t.Fatal("unapproved archive source accepted")
	}
}

func TestRustComponentExtractsOnlyToolPayload(t *testing.T) {
	const prefix = "cargo-release/cargo/"
	makeArchive := func(typeFlag byte) []byte {
		t.Helper()
		var archive bytes.Buffer
		gz := gzip.NewWriter(&archive)
		w := tar.NewWriter(gz)
		files := []tar.Header{{Name: "cargo-release/install.sh", Typeflag: tar.TypeReg, Mode: 0755, Size: 1}, {Name: prefix + "bin/cargo", Typeflag: typeFlag, Mode: 04755}}
		if typeFlag == tar.TypeReg {
			files[1].Size = 1
		} else {
			files[1].Linkname = "outside"
		}
		const inventory = "file:bin/cargo\n"
		files = append(files, tar.Header{Name: prefix + "manifest.in", Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(inventory))})
		for i := range files {
			if err := w.WriteHeader(&files[i]); err != nil {
				t.Fatal(err)
			}
			if files[i].Size > 0 {
				data := "x"
				if strings.HasSuffix(files[i].Name, "manifest.in") {
					data = inventory
				}
				if _, err := w.Write([]byte(data)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return archive.Bytes()
	}
	dir := t.TempDir()
	if err := extractComponent(t.Context(), bytes.NewReader(makeArchive(tar.TypeReg)), dir, prefix); err != nil {
		t.Fatal(err)
	}
	if err := extractComponentLimit(t.Context(), bytes.NewReader(makeArchive(tar.TypeReg)), t.TempDir(), prefix, 1024); err == nil {
		t.Fatal("decompression limit accepted a member boundary")
	}
	info, err := os.Stat(filepath.Join(dir, "bin", "cargo"))
	if err != nil || info.Mode()&os.ModeSetuid != 0 || info.Mode().Perm() != 0755 {
		t.Fatalf("unexpected Cargo payload %v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "install.sh")); !os.IsNotExist(err) {
		t.Fatal("installer script extracted")
	}
	if err := extractComponent(t.Context(), bytes.NewReader(makeArchive(tar.TypeSymlink)), t.TempDir(), prefix); err == nil {
		t.Fatal("unexpected archive link accepted")
	}
}

// The normal unit suite is offline. This optional check reads upstream signed
// metadata only and never creates a toolchain or mutates the host.
func TestOfficialRustDistributionSignature(t *testing.T) {
	if os.Getenv("FLUXO_VERIFY_RUST_DISTRIBUTION") != "1" {
		t.Skip("explicit upstream verification required")
	}
	release, err := SignedManifest(t.Context(), "1.100.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("verified Rust %s for %s, manifest SHA256 %s", release.Version, release.Target, release.ManifestSHA256)
}
