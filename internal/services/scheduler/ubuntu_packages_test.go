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
				want := make(map[string]ubuntuPackageUpdate, len(tc.packages))
				for _, name := range tc.packages {
					installed[name] = tc.version
					want[name] = ubuntuPackageUpdate{Source: tc.source, Version: tc.version}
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

func TestUbuntuPAMAndLibcapMaintenanceRevisionsRequireArchiveEvidence(t *testing.T) {
	for _, tc := range []struct {
		profile, systemd, source, version string
		names                             []string
	}{
		{jammyCronCandidateID, "249.11-0ubuntu3.23", "pam", "1.4.0-11ubuntu2.9", []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
		{jammyCronCandidateID, "249.11-0ubuntu3.23", "libcap2", "1:2.44-1ubuntu0.22.04.4", []string{"libcap2", "libpam-cap"}},
		{resoluteCronCandidateID, "259.5-0ubuntu3.4", "pam", "1.7.0-5ubuntu3.3", []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
		{resoluteCronCandidateID, "259.5-0ubuntu3.4", "libcap2", "1:2.75-10ubuntu3", []string{"libcap2", "libpam-cap"}},
	} {
		t.Run(tc.profile+"/"+tc.source, func(t *testing.T) {
			installed := pamVersionTestInstalled(tc.profile, tc.systemd)
			want := make(map[string]ubuntuPackageUpdate, len(tc.names))
			for _, name := range tc.names {
				installed[name] = tc.version
				want[name] = ubuntuPackageUpdate{Source: tc.source, Version: tc.version}
			}
			updates, err := validatePAMCandidateVendorVersions(tc.profile, "", installed)
			if err != nil || !maps.Equal(updates, want) {
				t.Fatalf("expected signed evidence for %v, got %v: %v", want, updates, err)
			}
			name := tc.names[0]
			installed[name] += "+local"
			if _, err = validatePAMCandidateVendorVersions(tc.profile, "", installed); err == nil {
				t.Fatalf("accepted local revision of %s", name)
			}
		})
	}
}

func TestUbuntuArchivePathUsesUbuntuPoolAndDropsEpoch(t *testing.T) {
	update := ubuntuPackageUpdate{Source: "libcap2", Version: "1:2.66-5ubuntu2.5"}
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
	if err := requireUbuntuPackageEvidence(path, "noble", name, arch, version, manifest); !errors.Is(err, ErrUbuntuPackageEvidenceNeeded) {
		t.Fatalf("missing evidence did not block qualification: %v", err)
	}
	proof, err := json.Marshal(ubuntuPackageEvidence{Package: name, Architecture: arch, Version: version, Archive: hashBytes([]byte("official archive")), Manifest: hashBytes(manifest)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, proof, 0600); err != nil {
		t.Fatal(err)
	}
	if err := requireUbuntuPackageEvidence(path, "noble", name, arch, version, manifest); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, arch, version string
		manifest            []byte
	}{
		{"libpam0g", arch, version, manifest}, {name, "arm64", version, manifest},
		{name, arch, "2.39-0ubuntu8.15", manifest}, {name, arch, version, []byte("changed manifest")},
	} {
		if err := requireUbuntuPackageEvidence(path, "noble", tc.name, tc.arch, tc.version, tc.manifest); err == nil || errors.Is(err, ErrUbuntuPackageEvidenceNeeded) {
			t.Fatalf("conflicting evidence qualified or was treated as missing: %v", err)
		}
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if err := requireUbuntuPackageEvidence(path, "noble", name, arch, version, manifest); err == nil || errors.Is(err, ErrUbuntuPackageEvidenceNeeded) {
		t.Fatalf("unprotected evidence qualified or was treated as missing: %v", err)
	}
}

func TestUbuntuArchiveManifestRequiresOneRegularEntry(t *testing.T) {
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
			got, err := ubuntuArchiveManifest(archive.Bytes())
			if (err == nil) != tc.want || tc.want && string(got) != "sum" {
				t.Fatalf("manifest=%q error=%v", got, err)
			}
		})
	}
}

func TestUbuntuSystemdMaintenanceRequiresEveryInstalledArchive(t *testing.T) {
	for _, tc := range []struct{ profile, old, revision, override string }{
		{jammyCronCandidateID, "249.11-0ubuntu3.23", "249.11-0ubuntu3.24", ""},
		{resoluteCronCandidateID, "259.5-0ubuntu3.4", "259.5-0ubuntu3.5", ""},
		{resoluteCronCandidateID, resoluteSystemd2599Version, "259.9-0ubuntu0.2", "259.9-0ubuntu0.2"},
	} {
		t.Run(tc.revision, func(t *testing.T) {
			installed := pamVersionTestInstalled(tc.profile, tc.revision)
			// Jammy has no separate libsystemd-shared package.
			if tc.profile == jammyCronCandidateID {
				delete(installed, "libsystemd-shared")
			}
			before := maps.Clone(installed)
			got, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, installed)
			if err != nil || !maps.Equal(before, installed) {
				t.Fatalf("maintenance observation changed or failed: %v", err)
			}
			for _, pkg := range pamVersionTestSystemdFamily {
				if _, ok := installed[pkg]; !ok {
					continue
				}
				if got[pkg] != (ubuntuPackageUpdate{Source: "systemd", Version: tc.revision}) {
					t.Fatalf("missing proof requirement for %s", pkg)
				}
				missing := maps.Clone(installed)
				delete(missing, pkg)
				if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, missing); err == nil {
					t.Fatalf("missing %s passed", pkg)
				}
				mixed := maps.Clone(installed)
				mixed[pkg] = tc.old
				if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, mixed); err == nil {
					t.Fatalf("mixed %s passed", pkg)
				}
			}
			for _, name := range []string{"libpam0g", "libpam-cap"} {
				changed := maps.Clone(installed)
				changed[name] += ".1"
				if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, changed); err == nil {
					t.Fatalf("changed %s passed", name)
				}
			}
			if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.old, installed); err == nil {
				t.Fatal("conflicting profile override passed")
			}
		})
	}
}

func TestUbuntuSystemdRevisionBoundaries(t *testing.T) {
	for series, versions := range map[string][]string{
		"jammy":    {"249.11-0ubuntu3.22", "249.11-0ubuntu3.024", "249.11-0ubuntu3.24+local", "249.11-0ubuntu4.24", "249.12-0ubuntu3.24", "259.9-0ubuntu0.2"},
		"resolute": {"259.9-0ubuntu0.0", "259.9-0ubuntu0.02", "259.9-0ubuntu0.2~ppa", "259.9-0ubuntu0.10000", "259.9-0ubuntu0.2.1", "259.10-0ubuntu0.1", "259.5-0ubuntu3.3", "259.5-0ubuntu4.4", "249.11-0ubuntu3.24"},
		"unknown":  {"249.11-0ubuntu3.24"},
	} {
		for _, v := range versions {
			if _, err := ubuntuPackageUpdates(series, pamVersionTestInstalled(jammyCronCandidateID, v)); err == nil {
				t.Fatalf("accepted %s %q", series, v)
			}
		}
	}
}

func TestUbuntuHostSeriesAndArchiveIsolation(t *testing.T) {
	for series, version := range map[string]string{"jammy": "22.04", "noble": "24.04", "resolute": "26.04"} {
		valid := "ID=ubuntu\nVERSION_ID=\"" + version + "\"\nVERSION_CODENAME=" + series + "\n"
		if got, err := ubuntuHostSeries([]byte(valid)); err != nil || got != series {
			t.Fatalf("%s, %v", got, err)
		}
		for _, bad := range []string{valid + "ID=ubuntu\n", valid + "VERSION_CODENAME=noble\n", "ID=debian\nVERSION_CODENAME=" + series + "\nVERSION_ID=" + version, "ID=ubuntu\nVERSION_ID=20.04\nVERSION_CODENAME=" + series} {
			if _, err := ubuntuHostSeries([]byte(bad)); err == nil {
				t.Fatalf("trusted ambiguous release %q", bad)
			}
		}
	}
	const name, arch, v = "systemd", "amd64", "255.4-1ubuntu8.20"
	if ubuntuEvidencePath("noble", name, arch, v) != "/var/lib/fluxo/scheduler-noble-systemd-amd64-255.4-1ubuntu8.20.json" {
		t.Fatal("changed historical Noble path")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := loaderFiles
	loaderFiles = &loaderFixtureFiles{root: dir}
	t.Cleanup(func() { loaderFiles = old })
	manifest := []byte("manifest")
	path := filepath.Join(dir, "evidence.json")
	for _, series := range []string{"", "jammy", "noble", "resolute"} {
		data, err := json.Marshal(ubuntuPackageEvidence{Series: series, Package: name, Architecture: arch, Version: v, Archive: hashBytes([]byte("archive")), Manifest: hashBytes(manifest)})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		for _, host := range []string{"jammy", "noble", "resolute"} {
			want := series == host || series == "" && host == "noble"
			if err = requireUbuntuPackageEvidence(path, host, name, arch, v, manifest); (err == nil) != want || errors.Is(err, ErrUbuntuPackageEvidenceNeeded) {
				t.Fatalf("receipt %q host %q: %v", series, host, err)
			}
		}
	}
}
