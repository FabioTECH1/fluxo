package scheduler

import (
	"errors"
	"maps"
	"strings"
)

const resoluteSystemd2599Profile = "ubuntu-resolute-cron-v1/systemd2599-arm64-v1"
const resoluteSystemd2599AMD64Profile = "ubuntu-resolute-cron-v1/systemd2599-amd64-v1"
const resoluteSystemd2599Version = resoluteSystemd2599Line + "1"
const resoluteCore20 = "/etc/security/limits.d/20-coredump-debian.conf"

// This is a versioned input profile of the existing digest-bound backend, not
// a new reader contract. Old identities and configuration digests are never
// rewritten: a changed configuration still fails ordinary exact equality.
func resoluteUpdateProfile(c distributionCronCandidate, architecture string, status []byte, retainedCore10 bool) (distributionCronCandidate, error) {
	if c.id != resoluteCronCandidateID || (architecture != "arm64" && architecture != "amd64") {
		return c, nil
	}
	a, err := pamArchitectureFor(architecture)
	if err != nil {
		return c, err
	}
	installed, err := pamInstalledFor(a, status)
	if err != nil {
		return c, err
	}
	// Selection does not grant authority. vendorPayloads checks the same
	// version against a protected snapshot and enforces all archive proofs.
	family, err := systemdFamily("resolute", installed["libnss-systemd"])
	if err != nil {
		return c, err
	}
	if _, err = qualifyUbuntuPackageFamilies("resolute", installed, []ubuntuPackageFamily{family}); err != nil {
		return c, err
	}
	version := installed["libnss-systemd"]
	if !strings.HasPrefix(version, resoluteSystemd2599Line) {
		return c, nil
	}
	c.systemdVersion = version
	// systemd ships 10- on both architectures. The optional systemd-coredump
	// package ships 20-. Preserve both historical ARM64 inventories and the
	// AMD64 base profile, and give the other combinations distinct identities.
	dumpVersion, withDump := installed["systemd-coredump"]
	if !withDump {
		c.loaderProfile = resoluteSystemd2599AMD64Profile
		if architecture == "arm64" {
			c.loaderProfile = "ubuntu-resolute-cron-v1/systemd2599-arm64-base-v1"
		}
		return c, nil
	}
	if dumpVersion != version {
		return c, errors.New("Scheduler requires systemd-coredump to match the installed systemd version")
	}
	c.loaderProfile = resoluteSystemd2599Profile
	if architecture == "amd64" {
		c.loaderProfile = "ubuntu-resolute-cron-v1/systemd2599-amd64-coredump-v1"
	}
	c.files, c.directories = maps.Clone(c.files), maps.Clone(c.directories)
	c.files[resoluteCore20] = "264c87465f59c92067860c2f1dba07c05ebdc07477b39b7b1301316626044643"
	c.directories["/etc/security/limits.d"] = []string{"10-coredump-debian.conf", "20-coredump-debian.conf"}
	if architecture == "arm64" && !retainedCore10 {
		delete(c.files, "/etc/security/limits.d/10-coredump-debian.conf")
		c.directories["/etc/security/limits.d"] = []string{"20-coredump-debian.conf"}
	}
	return c, nil
}
