package scheduler

import (
	"reflect"
	"strings"
	"testing"
)

func TestResoluteUpdateIsSeparateAndKeepsHistoricalIdentity(t *testing.T) {
	status := func(arch, version, omit string) []byte {
		var raw string
		for _, name := range []string{"libnss-systemd", "libpam-systemd", "systemd", "libsystemd-shared", "libsystemd0", "libudev1"} {
			if name != omit {
				raw += "Package: " + name + "\nStatus: install ok installed\nArchitecture: " + arch + "\nVersion: " + version + "\n\n"
			}
		}
		if arch == "arm64" {
			raw += "Package: systemd-coredump\nStatus: install ok installed\nArchitecture: " + arch + "\nVersion: " + version + "\n\n"
		}
		return []byte(raw)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		base, _ := distributionCandidateForArchitecture(resoluteCronCandidateID, arch)
		old, err := resoluteUpdateProfile(base, arch, status(arch, "259.5-0ubuntu3.4", ""), true)
		if err != nil || !reflect.DeepEqual(old, base) {
			t.Fatal("old profile changed", err)
		}
		base, _ = distributionCandidateForArchitecture(resoluteCronCandidateID, arch)
		before, _ := distributionCandidateForArchitecture(resoluteCronCandidateID, arch)
		current, err := resoluteUpdateProfile(base, arch, status(arch, resoluteSystemd2599Version, ""), true)
		if err != nil {
			t.Fatal(err)
		}
		profile := resoluteSystemd2599Profile
		if arch == "amd64" {
			profile = resoluteSystemd2599AMD64Profile
		}
		if current.id != before.id || current.binary != before.binary || current.loaderProfile != profile || current.systemdVersion != resoluteSystemd2599Version {
			t.Fatal("backend meaning or profile selection changed")
		}
		if arch == "arm64" && (len(current.directories["/etc/security/limits.d"]) != 2 || current.files["/etc/security/limits.d/20-coredump-debian.conf"] == "") {
			t.Fatal("new vendor fragment not pinned")
		}
		if !reflect.DeepEqual(base, before) {
			t.Fatal("source profile mutated")
		}
		clean, err := resoluteUpdateProfile(base, arch, status(arch, resoluteSystemd2599Version, ""), false)
		if arch == "amd64" {
			for _, c := range []distributionCronCandidate{current, clean} {
				if !reflect.DeepEqual(c.files, before.files) || !reflect.DeepEqual(c.directories, before.directories) {
					t.Fatal("AMD64 must keep the original 10- fragment and exact directory inventory")
				}
			}
		}
		if err != nil || len(clean.directories["/etc/security/limits.d"]) != 1 || arch == "arm64" && clean.files["/etc/security/limits.d/10-coredump-debian.conf"] != "" {
			t.Fatal("clean updated vendor inventory refused", err)
		}
		for _, omit := range []string{"libpam-systemd", "systemd", "libsystemd-shared", "libsystemd0", "libudev1"} {
			fresh, _ := distributionCandidateForArchitecture(resoluteCronCandidateID, arch)
			if _, err := resoluteUpdateProfile(fresh, arch, status(arch, resoluteSystemd2599Version, omit), true); err == nil {
				t.Fatal("mixed/incomplete update admitted", omit)
			}
		}
	}
	for _, role := range BackendReaderContracts() {
		if strings.Contains(role, "2599") {
			t.Fatal("loader profile became a reader contract")
		}
	}
}

func TestResoluteMaintenanceSelectsExactInstalledLimitsFiles(t *testing.T) {
	const version = "259.9-0ubuntu0.2"
	for _, arch := range []string{"amd64", "arm64"} {
		base, err := distributionCandidateForArchitecture(resoluteCronCandidateID, arch)
		if err != nil {
			t.Fatal(err)
		}
		status := ""
		record := func(name, v string) string {
			return "Package: " + name + "\nStatus: install ok installed\nArchitecture: " + arch + "\nVersion: " + v + "\n\n"
		}
		for _, name := range pamVersionTestSystemdFamily {
			status += record(name, version)
		}
		normal, err := resoluteUpdateProfile(base, arch, []byte(status), true)
		if err != nil || normal.systemdVersion != version || !reflect.DeepEqual(normal.files, base.files) || !reflect.DeepEqual(normal.directories, base.directories) {
			t.Fatalf("%s base: %v", arch, err)
		}
		dump, err := resoluteUpdateProfile(base, arch, []byte(status+record("systemd-coredump", version)), true)
		if err != nil || dump.files[resoluteCore20] == "" || len(dump.directories["/etc/security/limits.d"]) != 2 || dump.loaderProfile == normal.loaderProfile {
			t.Fatalf("%s coredump: %v", arch, err)
		}
		if _, err = resoluteUpdateProfile(base, arch, []byte(status+record("systemd-coredump", resoluteSystemd2599Version)), true); err == nil {
			t.Fatal("mixed coredump passed")
		}
		for _, name := range pamVersionTestSystemdFamily {
			if _, err = resoluteUpdateProfile(base, arch, []byte(strings.Replace(status, record(name, version), "", 1)), true); err == nil {
				t.Fatalf("missing %s passed", name)
			}
		}
	}
}
