package laravelrust

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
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

func TestRustTarGNUNameHasNoHiddenMetadata(t *testing.T) {
	name := strings.Repeat("d", 140)
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Format: tar.FormatGNU}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	valid := archive.Bytes()
	if valid[156] != tar.TypeGNULongName {
		t.Fatalf("expected a physical GNU long name, got type %d", valid[156])
	}
	check := func(raw []byte) error {
		_, err := io.Copy(io.Discard, &physicalTarStream{source: bytes.NewReader(raw)})
		return err
	}
	if err := check(valid); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{512 + 4, 512 + len(name)} {
		invalid := append([]byte(nil), valid...)
		invalid[offset] ^= 'd'
		if err := check(invalid); err == nil {
			t.Fatalf("ambiguous physical GNU path body accepted at data offset %d", offset-512)
		}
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

func TestRustTarRequiresTerminatorPaddingAndConcreteDirectories(t *testing.T) {
	const prefix = "cargo-release/cargo/"
	makeTar := func(directory bool) []byte {
		t.Helper()
		var out bytes.Buffer
		writer := tar.NewWriter(&out)
		if directory {
			if err := writer.WriteHeader(&tar.Header{Name: prefix + "bin/", Typeflag: tar.TypeDir, Mode: 0755}); err != nil {
				t.Fatal(err)
			}
		}
		for _, item := range []struct{ path, body string }{{"manifest.in", "dir:bin\n"}, {"bin/cargo", "inert"}} {
			if err := writer.WriteHeader(&tar.Header{Name: prefix + item.path, Size: int64(len(item.body)), Mode: 0644}); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.Write([]byte(item.body)); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	check := func(data []byte) error {
		t.Helper()
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		if _, err := writer.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return extractComponent(t.Context(), &compressed, t.TempDir(), prefix)
	}
	valid := makeTar(true)
	if err := check(append(append([]byte(nil), valid...), make([]byte, 512)...)); err != nil {
		t.Fatal(err)
	}
	for name, invalid := range map[string][]byte{
		"no-blocks":         valid[:len(valid)-1024],
		"one-block":         valid[:len(valid)-512],
		"extra-data":        append(append([]byte(nil), valid...), 'x'),
		"missing-directory": makeTar(false),
		"hidden-nonzero-member-padding": func() []byte {
			raw := append([]byte(nil), valid...)
			raw[1024+len("dir:bin\n")] = 'P'
			return raw
		}(),
		"nonzero-second-block": func() []byte {
			raw := append([]byte(nil), valid...)
			raw[len(raw)-512] = 'P'
			return raw
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			if err := check(invalid); err == nil {
				t.Fatal("accepted incomplete or trailing tar data")
			}
		})
	}
}

func TestRustStageRecoveryRefusesUnboundCollisionAndReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".install-existing")
	if err := unboundStageAbsent(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unboundStageAbsent(path); err == nil {
		t.Fatal("pre-existing empty stage was accepted as operation-owned")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("collision was modified")
	}
	current := Identity{Device: 10, Inode: 3}
	if !stageMatches(current, current) || stageMatches(current, Identity{Device: 10, Inode: 4}) || stageMatches(current, Identity{}) {
		t.Fatal("published Rust tree was not bound to its recorded staging inode")
	}
}
