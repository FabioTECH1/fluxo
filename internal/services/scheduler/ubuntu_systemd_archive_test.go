package scheduler

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The scheduled CI job supplies signed Ubuntu packages. Never install them
// or treat a passing inventory check as authorization for a new profile.
func TestUbuntuSystemdArchive(t *testing.T) {
	dir := os.Getenv("FLUXO_SYSTEMD_CHECK_DIR")
	if dir == "" {
		t.Skip("run scripts/ci/check_ubuntu_systemd.sh with a release and architecture")
	}
	series, arch := os.Getenv("FLUXO_SYSTEMD_SERIES"), os.Getenv("FLUXO_SYSTEMD_ARCH")
	id := map[string]string{"jammy": jammyCronCandidateID, "noble": nobleLoaderPAMProfileID, "resolute": resoluteCronCandidateID}[series]
	c, err := distributionCandidateForArchitecture(id, arch)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "versions"))
	if err != nil {
		t.Fatal(err)
	}
	installed := map[string]string{}
	var status strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || installed[fields[0]] != "" {
			t.Fatalf("invalid package candidate %q", line)
		}
		installed[fields[0]] = fields[1]
		fmt.Fprintf(&status, "Package: %s\nStatus: install ok installed\nArchitecture: %s\nVersion: %s\n\n", fields[0], arch, fields[1])
	}
	for _, pkg := range pamVersionTestSystemdFamily {
		if series == "jammy" && pkg == "libsystemd-shared" {
			continue
		}
		if installed[pkg] == "" || installed[pkg] != installed["systemd"] {
			t.Fatalf("missing or inconsistent %s candidate", pkg)
		}
	}
	c, err = resoluteUpdateProfile(c, arch, []byte(status.String()), false)
	if err != nil {
		t.Fatal(err)
	}
	if installed["cron"] != c.packageVersion {
		t.Fatalf("review new %s %s cron package %q", series, arch, installed["cron"])
	}
	updates, err := validatePAMCandidateVendorVersions(id, c.systemdVersion, installed)
	if err != nil {
		t.Fatal(err)
	}
	checkUbuntuMaintenanceArchiveRecords(t, series, arch, updates)
	if series == "noble" {
		if _, err = validatePAMCandidateVendorVersions(cronieLoaderPAMProfileID, "", installed); err != nil {
			t.Fatal(err)
		}
	}

	got := systemdLimitsFromArchive(t, filepath.Join(dir, "payload.tar"))
	checkSystemdLimits(t, c, got)
	if series == "resolute" {
		version, err := os.ReadFile(filepath.Join(dir, "coredump.version"))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&status, "Package: systemd-coredump\nStatus: install ok installed\nArchitecture: %s\nVersion: %s\n\n", arch, strings.TrimSpace(string(version)))
		withDump, err := resoluteUpdateProfile(c, arch, []byte(status.String()), true)
		if err != nil {
			t.Fatal(err)
		}
		for name, hash := range systemdLimitsFromArchive(t, filepath.Join(dir, "coredump.tar")) {
			if got[name] != "" {
				t.Fatalf("conflicting limits file %s", name)
			}
			got[name] = hash
		}
		checkSystemdLimits(t, withDump, got)
	}
}

// apt-get authenticated these indexes in the isolated CI cache. Exercise the
// same package record checks used when the running panel prepares proof.
func checkUbuntuMaintenanceArchiveRecords(t *testing.T, series, arch string, updates map[string]ubuntuPackageUpdate) {
	t.Helper()
	if len(updates) == 0 {
		return
	}
	data, err := json.Marshal(updates)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const check = `
import apt
import json
import runpy
import sys
series, arch = sys.argv[1:]
check_record = runpy.run_path('ubuntu_packages_archive.py')['maintenance_archive_record']
cache = apt.Cache(memonly=True)
for name, expected in json.load(sys.stdin).items():
    candidate = cache[name + ':' + arch].candidate
    record = check_record(candidate, series, arch, name, expected['source'], expected['version'])
    if int(record['Size']) > 32 << 20:
        raise RuntimeError('archive exceeds the runtime size limit: ' + name)
`
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-IB", "-c", check, series, arch)
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("validate signed maintenance package records: %v\n%s", err, out)
	}
}

func checkSystemdLimits(t *testing.T, c distributionCronCandidate, got map[string]string) {
	t.Helper()
	const limits = "/etc/security/limits.d/"
	want := map[string]string{}
	for _, name := range c.directories[strings.TrimSuffix(limits, "/")] {
		want[limits+name] = c.files[limits+name]
	}
	if !maps.Equal(got, want) {
		t.Fatalf("review %s %s limits files: got %v, want %v", c.id, c.loaderProfile, got, want)
	}
}

func systemdLimitsFromArchive(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := tar.NewReader(f)
	const limits = "/etc/security/limits.d/"
	got := map[string]string{}
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		name := "/" + strings.TrimPrefix(h.Name, "./")
		if !strings.HasPrefix(name, limits) || name == limits && h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size > 1<<20 || got[name] != "" {
			t.Fatalf("unexpected systemd limits entry %q", name)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		got[name] = hashBytes(data)
	}
	return got
}
