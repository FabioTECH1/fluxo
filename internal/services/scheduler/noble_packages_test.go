package scheduler

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestNoblePackageUpdatesQualifyEachCoherentFamily(t *testing.T) {
	for _, tc := range []struct {
		source, version string
		packages        []string
	}{
		{"glibc", "2.39-0ubuntu8.14", []string{"libc6"}},
		{"pam", "1.5.3-5ubuntu5.8", []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
		{"libcap2", "1:2.66-5ubuntu2.5", []string{"libcap2", "libpam-cap"}},
		{"libselinux", "3.5-2ubuntu2.2", []string{"libselinux1"}},
		{"systemd", "255.4-1ubuntu8.20", pamVersionTestSystemdFamily},
	} {
		for _, profile := range []string{nobleLoaderPAMProfileID, cronieLoaderPAMProfileID} {
			t.Run(profile+"/"+tc.source, func(t *testing.T) {
				baseline := pamVersionTestInstalled(profile, "255.4-1ubuntu8.19")
				installed := maps.Clone(baseline)
				want := make(map[string]noblePackageUpdate, len(tc.packages))
				for _, name := range tc.packages {
					installed[name] = tc.version
					want[name] = noblePackageUpdate{Source: tc.source, Version: tc.version}
				}
				got, err := validatePAMCandidateVendorVersions(profile, "", installed)
				if err != nil || !maps.Equal(got, want) {
					t.Fatalf("expected signed evidence for %v, got %v: %v", want, got, err)
				}
				if len(tc.packages) == 1 {
					return
				}
				for _, name := range tc.packages {
					mixed := maps.Clone(installed)
					mixed[name] = baseline[name]
					if _, err := validatePAMCandidateVendorVersions(profile, "", mixed); err == nil {
						t.Fatalf("accepted a mixed package family with %s=%s", name, mixed[name])
					}
				}
			})
		}
	}
}

func TestNobleArchivePathUsesUbuntuPoolAndDropsEpoch(t *testing.T) {
	update := noblePackageUpdate{Source: "libcap2", Version: "1:2.66-5ubuntu2.5"}
	const want = "pool/main/libc/libcap2/libpam-cap_2.66-5ubuntu2.5_arm64.deb"
	if got := update.archivePath("libpam-cap", "arm64"); got != want {
		t.Fatalf("archive path = %s, want %s", got, want)
	}
}

func TestNoblePackageUpdateRequiresExactProtectedEvidence(t *testing.T) {
	const name, arch, version = "libc6", "amd64", "2.39-0ubuntu8.14"
	installed := pamVersionTestInstalled(nobleLoaderPAMProfileID, "255.4-1ubuntu8.18")
	installed["libc6"] = version
	if updates, err := validatePAMCandidateVendorVersions(nobleLoaderPAMProfileID, "", installed); err != nil || updates[name].Version != version {
		t.Fatalf("same-line update did not reach its evidence check: %v", err)
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	oldPolicy := loaderFiles
	loaderFiles = &loaderFixtureFiles{root: root}
	t.Cleanup(func() { loaderFiles = oldPolicy })
	path := filepath.Join(root, "evidence.json")
	manifest := []byte("authenticated installed payload manifest")
	if err := requireNoblePackageEvidence(path, name, arch, version, manifest); !errors.Is(err, ErrNoblePackageEvidenceNeeded) {
		t.Fatalf("missing evidence did not block qualification: %v", err)
	}
	proof, err := json.Marshal(noblePackageEvidence{Package: name, Architecture: arch, Version: version, Archive: hashBytes([]byte("official archive")), Manifest: hashBytes(manifest)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, proof, 0600); err != nil {
		t.Fatal(err)
	}
	if err := requireNoblePackageEvidence(path, name, arch, version, manifest); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, arch, version string
		manifest            []byte
	}{
		{"libpam0g", arch, version, manifest}, {name, "arm64", version, manifest},
		{name, arch, "2.39-0ubuntu8.15", manifest}, {name, arch, version, []byte("changed manifest")},
	} {
		if err := requireNoblePackageEvidence(path, tc.name, tc.arch, tc.version, tc.manifest); err == nil || errors.Is(err, ErrNoblePackageEvidenceNeeded) {
			t.Fatalf("conflicting evidence qualified or was treated as missing: %v", err)
		}
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if err := requireNoblePackageEvidence(path, name, arch, version, manifest); err == nil || errors.Is(err, ErrNoblePackageEvidenceNeeded) {
		t.Fatalf("unprotected evidence qualified or was treated as missing: %v", err)
	}
}

func TestNobleArchiveManifestRequiresOneRegularEntry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []tar.Header
		want    bool
	}{
		{"stock", []tar.Header{{Name: "./md5sums", Typeflag: tar.TypeReg, Size: 3}}, true},
		{"absent", []tar.Header{{Name: "./control", Typeflag: tar.TypeReg, Size: 3}}, false},
		{"duplicate", []tar.Header{{Name: "./md5sums", Typeflag: tar.TypeReg, Size: 3}, {Name: "md5sums", Typeflag: tar.TypeReg, Size: 3}}, false},
		{"symlink", []tar.Header{{Name: "./md5sums", Typeflag: tar.TypeSymlink, Linkname: "control"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var archive bytes.Buffer
			writer := tar.NewWriter(&archive)
			for _, entry := range tc.entries {
				if err := writer.WriteHeader(&entry); err != nil {
					t.Fatal(err)
				}
				if _, err := writer.Write([]byte("sum")[:entry.Size]); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := nobleArchiveManifest(archive.Bytes())
			if (err == nil) != tc.want || tc.want && string(got) != "sum" {
				t.Fatalf("manifest=%q error=%v", got, err)
			}
		})
	}
}
