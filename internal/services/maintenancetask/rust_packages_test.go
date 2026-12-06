package maintenancetask

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRustPackageCustodyRequiresCompatibleEnabledRetainedHelpers(t *testing.T) {
	pinned := filepath.Join(stateRoot, "helpers", strings.Repeat("a", 64))
	old := filepath.Join(stateRoot, "helpers", strings.Repeat("b", 64))
	j := journal{Entries: map[int]registration{
		1: {Contract: Contract{ID: 1, Kind: PackageCleanup}, Helper: old, Enabled: false},
		2: {Contract: Contract{ID: 2, Kind: CertificateRenewal}, Helper: old, Enabled: true},
		3: {Contract: Contract{ID: 3, Kind: PackageCleanup}, Helper: pinned, Enabled: true},
	}}
	current := func() (string, error) { return filepath.Base(pinned), nil }
	checks := 0
	verify := func(r registration) error {
		checks++
		if r.Helper != pinned {
			t.Fatal("unqualified predecessor reached helper verification")
		}
		return nil
	}
	if err := checkCleanupCustody(j, current, verify); err != nil || checks != 1 {
		t.Fatalf("known helper refused or unrelated helper inspected: %d %v", checks, err)
	}
	r := j.Entries[1]
	r.Enabled = true
	j.Entries[1] = r
	if err := checkCleanupCustody(j, current, verify); err == nil || !strings.Contains(err.Error(), "execution-compatibility") {
		t.Fatalf("older enabled helper did not block linker planning: %v", err)
	}
	delete(j.Entries, 1)
	r = j.Entries[3]
	r.RefreshFrom = &helperRefresh{Helper: old}
	j.Entries[3] = r
	if err := checkCleanupCustody(j, current, verify); err == nil {
		t.Fatal("an interrupted retained helper refresh passed custody")
	}
}
