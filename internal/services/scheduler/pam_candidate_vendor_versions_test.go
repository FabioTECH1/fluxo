package scheduler

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

var pamVersionTestSystemdFamily = []string{"libnss-systemd", "libpam-systemd", "systemd", "libsystemd-shared", "libsystemd0", "libudev1"}

func pamVersionTestInstalled(profile, systemdVersion string) map[string]string {
	installed := map[string]string{}
	switch profile {
	case nobleLoaderPAMProfileID, cronieLoaderPAMProfileID:
		installed = map[string]string{"libpam0g": "1.5.3-5ubuntu5.7", "libpam-modules": "1.5.3-5ubuntu5.7", "libpam-modules-bin": "1.5.3-5ubuntu5.7", "libpam-cap": "1:2.66-5ubuntu2.4", "libcap2": "1:2.66-5ubuntu2.4", "libselinux1": "3.5-2ubuntu2.1", "libc6": "2.39-0ubuntu8.12"}
		if profile == cronieLoaderPAMProfileID {
			installed["cronie"] = "1.7.1-1"
		}
	case jammyCronCandidateID:
		installed = map[string]string{"libpam0g": "1.4.0-11ubuntu2.8", "libpam-modules": "1.4.0-11ubuntu2.8", "libpam-modules-bin": "1.4.0-11ubuntu2.8", "libpam-cap": "1:2.44-1ubuntu0.22.04.3", "libcap2": "1:2.44-1ubuntu0.22.04.3"}
	case resoluteCronCandidateID:
		installed = map[string]string{"libpam0g": "1.7.0-5ubuntu3.2", "libpam-modules": "1.7.0-5ubuntu3.2", "libpam-modules-bin": "1.7.0-5ubuntu3.2", "libpam-cap": "1:2.75-10ubuntu2", "libcap2": "1:2.75-10ubuntu2"}
	}
	for _, name := range pamVersionTestSystemdFamily {
		installed[name] = systemdVersion
	}
	return installed
}

func TestPAMVendorVersionsNobleExactCohortsPreserveObservedInput(t *testing.T) {
	for _, profile := range []string{nobleLoaderPAMProfileID, cronieLoaderPAMProfileID} {
		for _, revision := range []string{"255.4-1ubuntu8.18", "255.4-1ubuntu8.19"} {
			for _, libcVersion := range []string{"2.39-0ubuntu8.12", "2.39-0ubuntu8.13"} {
				t.Run(profile+"/"+revision+"/"+libcVersion, func(t *testing.T) {
					installed := pamVersionTestInstalled(profile, revision)
					installed["libc6"] = libcVersion
					installed["libaudit1"] = "1:3.1.2-2.1build1.1"
					before := maps.Clone(installed)
					if updates, err := validatePAMCandidateVendorVersions(profile, "", installed); err != nil || len(updates) != 0 {
						t.Fatalf("reviewed Noble package cohort did not keep its built-in admission: %v %v", updates, err)
					}
					if !maps.Equal(before, installed) {
						t.Fatal("qualification normalized actual installed versions")
					}
				})
			}
		}
	}
}

func TestPAMVendorVersionsNobleRejectsOutsideLibCMaintenanceLine(t *testing.T) {
	for _, revision := range []string{"2.40-0ubuntu8.14", "2.39-0ubuntu9.14", "2.39-0ubuntu8.013", "2.39-0ubuntu8.14+local", "2.39-0ubuntu8.10000"} {
		t.Run(revision, func(t *testing.T) {
			installed := pamVersionTestInstalled(nobleLoaderPAMProfileID, "255.4-1ubuntu8.18")
			installed["libc6"] = revision
			_, err := validatePAMCandidateVendorVersions(nobleLoaderPAMProfileID, "", installed)
			if err == nil || !strings.Contains(err.Error(), revision) {
				t.Fatalf("unreviewed libc6 revision accepted or missing from diagnostic: %v", err)
			}
		})
	}
}

func TestPAMVendorVersionsNobleRejectsEveryMixedFamilyMember(t *testing.T) {
	for _, profile := range []string{nobleLoaderPAMProfileID, cronieLoaderPAMProfileID} {
		for _, base := range []string{"255.4-1ubuntu8.18", "255.4-1ubuntu8.19"} {
			other := "255.4-1ubuntu8.19"
			if base == other {
				other = "255.4-1ubuntu8.18"
			}
			for _, name := range pamVersionTestSystemdFamily {
				t.Run(profile+"/"+base+"/"+name, func(t *testing.T) {
					installed := pamVersionTestInstalled(profile, base)
					installed[name] = other
					if _, err := validatePAMCandidateVendorVersions(profile, "", installed); err == nil {
						t.Fatalf("mixed cohort accepted: %s=%s, other members=%s", name, other, base)
					}
				})
			}
		}
	}
}

func TestPAMVendorVersionsNobleRefusesOutsideSystemdMaintenanceLine(t *testing.T) {
	for _, revision := range []string{
		"255.4-1ubuntu8.17", "255.4-1ubuntu9.20",
		"255.4-1ubuntu8.19.1", "255.4-1ubuntu8.19+local", "255.4-1ubuntu8.19~local",
		"255.4-1ubuntu8.19 ", " 255.4-1ubuntu8.19", "255.4-1ubuntu8.019", "1:255.4-1ubuntu8.19",
		"255.5-1ubuntu8.19", "256.4-1ubuntu8.19", "", "255.4-1ubuntu8.19\n",
	} {
		t.Run(fmt.Sprintf("%q", revision), func(t *testing.T) {
			for _, profile := range []string{nobleLoaderPAMProfileID, cronieLoaderPAMProfileID} {
				installed := pamVersionTestInstalled(profile, revision)
				if _, err := validatePAMCandidateVendorVersions(profile, "", installed); err == nil {
					t.Fatalf("unreviewed systemd revision accepted for %s: %q", profile, revision)
				}
			}
		})
	}
	if _, err := validatePAMCandidateVendorVersions(nobleLoaderPAMProfileID, "255.4-1ubuntu8.20", pamVersionTestInstalled(nobleLoaderPAMProfileID, "255.4-1ubuntu8.20")); err == nil {
		t.Fatal("profile override widened the exact Noble cohort selection")
	}
}

func TestPAMVendorVersionsRequiredPinsRemainRequiredAndExact(t *testing.T) {
	for _, profile := range []string{nobleLoaderPAMProfileID, cronieLoaderPAMProfileID} {
		for _, revision := range []string{"255.4-1ubuntu8.18", "255.4-1ubuntu8.19"} {
			baseline := pamVersionTestInstalled(profile, revision)
			for name, version := range baseline {
				if name == "systemd" || name == "libsystemd-shared" || name == "libsystemd0" || name == "libudev1" {
					continue
				}
				for _, remove := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/%s/missing=%v", profile, revision, name, remove), func(t *testing.T) {
						installed := maps.Clone(baseline)
						if remove {
							delete(installed, name)
						} else {
							installed[name] = version + "+unreviewed"
						}
						if _, err := validatePAMCandidateVendorVersions(profile, "", installed); err == nil {
							t.Fatalf("missing or changed pinned dependency accepted: %s", name)
						}
					})
				}
			}
		}
	}
}

func TestPAMVendorVersionsOptionalFamilyPresenceContractPreserved(t *testing.T) {
	optional := []string{"systemd", "libsystemd-shared", "libsystemd0", "libudev1"}
	for _, revision := range []string{"255.4-1ubuntu8.18", "255.4-1ubuntu8.19"} {
		for mask := 0; mask < 1<<len(optional); mask++ {
			t.Run(fmt.Sprintf("%s/%04b", revision, mask), func(t *testing.T) {
				installed := pamVersionTestInstalled(nobleLoaderPAMProfileID, revision)
				for i, name := range optional {
					if mask&(1<<i) == 0 {
						delete(installed, name)
					}
				}
				if _, err := validatePAMCandidateVendorVersions(nobleLoaderPAMProfileID, "", installed); err != nil {
					t.Fatal("existing optional-package contract changed", err)
				}
			})
		}
	}
}

func TestPAMVendorVersionsOtherDistributionProfilesRemainExact(t *testing.T) {
	for _, tc := range []struct{ profile, systemdVersion, override string }{
		{jammyCronCandidateID, "249.11-0ubuntu3.23", ""},
		{resoluteCronCandidateID, "259.5-0ubuntu3.4", ""},
		{resoluteCronCandidateID, resoluteSystemd2599Version, resoluteSystemd2599Version},
	} {
		t.Run(tc.profile+"/"+tc.systemdVersion, func(t *testing.T) {
			baseline := pamVersionTestInstalled(tc.profile, tc.systemdVersion)
			if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, baseline); err != nil {
				t.Fatal("existing reviewed profile refused", err)
			}
			for name, version := range baseline {
				installed := maps.Clone(baseline)
				installed[name] = version + "+unreviewed"
				if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, installed); err == nil {
					t.Fatalf("other distribution's pin widened for %s", name)
				}
			}
			installed := maps.Clone(baseline)
			for _, name := range pamVersionTestSystemdFamily {
				installed[name] = "255.4-1ubuntu8.19"
			}
			if _, err := validatePAMCandidateVendorVersions(tc.profile, tc.override, installed); err == nil {
				t.Fatal("Noble cohort leaked into another distribution profile")
			}
		})
	}
	if _, err := validatePAMCandidateVendorVersions("unknown", "", pamVersionTestInstalled(nobleLoaderPAMProfileID, "255.4-1ubuntu8.19")); err == nil || !strings.Contains(err.Error(), "unknown cron profile") {
		t.Fatal("unknown profile accepted or misclassified", err)
	}
}

func TestPAMVendorVersionsUnsupportedRevisionReportsUsefulNextStep(t *testing.T) {
	installed := pamVersionTestInstalled(nobleLoaderPAMProfileID, "255.4-1ubuntu9.20")
	_, err := validatePAMCandidateVendorVersions(nobleLoaderPAMProfileID, "", installed)
	if err == nil {
		t.Fatal("unpublished revision was accepted")
	}
	for _, want := range []string{"255.4-1ubuntu9.20", "255.4-1ubuntu8.18", "systemd maintenance line"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing useful diagnostic %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "rerun") {
		t.Fatal("unsupported profile suggests a futile installer retry")
	}
}
