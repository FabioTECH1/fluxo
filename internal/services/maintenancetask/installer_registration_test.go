package maintenancetask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"fluxo/internal/services/executiondomain"
	"fluxo/internal/services/scheduler"
	"github.com/google/uuid"
)

func TestInstallerTaskDrainRequiresKnownOutcomeAndEmptyDomain(t *testing.T) {
	running := map[string]string{"LoadState": "loaded", "ActiveState": "active", "MainPID": "123", "ControlPID": "0"}
	exited := map[string]string{"LoadState": "loaded", "ActiveState": "active", "SubState": "exited", "MainPID": "0", "ControlPID": "0"}
	absent := map[string]string{"LoadState": "not-found"}
	for _, tc := range []struct {
		name, status string
		properties   map[string]string
		count        int
		ready, retry bool
	}{
		{"terminal helper still exiting", "completed", running, 1, false, true},
		{"empty domain before systemd reports exit", "completed", running, 0, false, true},
		{"unit gone with surviving processes", "interrupted", absent, 1, false, true},
		{"terminal helper fully exited", "completed", exited, 0, true, false},
		{"blocked helper fully collected", "blocked", absent, 0, true, false},
		{"submitted helper waiting for lifecycle access", "submitted", running, 1, false, true},
		{"empty submission still has launch authority", "submitted", absent, 0, false, false},
		{"started job lost its guard", "started", running, 1, false, false},
		{"started job with no remaining processes", "started", absent, 0, false, false},
		{"failed job with unconfirmed effects", "failed", absent, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := journal{Invocations: map[string]invocation{"job": {Status: tc.status, Adapter: executiondomain.PersistentV1}}}
			err := installerTaskDomainsEmpty(t.Context(), j, func(context.Context, invocation) (map[string]string, int, error) {
				return tc.properties, tc.count, nil
			})
			if (err == nil) != tc.ready || InstallerTaskDrainPending(err) != tc.retry {
				t.Fatalf("unexpected installer admission result: %v", err)
			}
		})
	}
}

func TestInstallerTaskDrainDoesNotHideInvalidEvidence(t *testing.T) {
	inspectErr := errors.New("System-task invocation executable changed")
	j := journal{Invocations: map[string]invocation{
		"job1": {Status: "completed"},
		"job2": {Status: "completed"},
	}}
	observed := 0
	err := installerTaskDomainsEmpty(t.Context(), j, func(context.Context, invocation) (map[string]string, int, error) {
		observed++
		if observed == 2 {
			return nil, 0, inspectErr
		}
		return map[string]string{"LoadState": "loaded"}, 1, nil
	})
	if err != inspectErr || InstallerTaskDrainPending(err) {
		t.Fatalf("finishing helper hid changed evidence: %v", err)
	}
	if !InstallerTaskDrainPending(fmt.Errorf("recheck admission: %w", errInstallerTasksDraining)) ||
		InstallerTaskDrainPending(errors.Join(errInstallerTasksDraining, inspectErr)) {
		t.Fatal("installer task drain classification did not preserve hard refusals")
	}
}

func installerRenewalProjection(t *testing.T, original []byte, next journal) ([]byte, string, []executiondomain.ActivationFile) {
	t.Helper()
	var old journal
	if err := json.Unmarshal(original, &old); err != nil {
		t.Fatal(err)
	}
	intended, err := executiondomain.MergeActivationJSON(original, next)
	if err != nil {
		t.Fatal(err)
	}
	targets := map[int]scheduler.CronBackendIdentity{}
	files := []executiondomain.ActivationFile{{Path: filepath.Join(stateRoot, "state.json"), Before: digest(original), Data: intended, Mode: 0600}}
	for id, r := range old.Entries {
		if !r.Enabled {
			continue
		}
		target := next.Entries[id]
		targets[id] = target.Backend
		if r != target {
			files = append(files, executiondomain.ActivationFile{Path: cronPath(id), Before: digest([]byte(cronContent(r))), Data: []byte(cronContent(target)), Cron: true, Mode: 0644})
		}
	}
	raw, _ := json.Marshal(targets)
	return intended, digest(raw), files
}

func TestInstallerRegistrationRenewalArchivesGenerationWithoutChangingManualMeaning(t *testing.T) {
	for _, backend := range []string{"ubuntu-resolute-cron-v1", "ubuntu-jammy-cron-v1", "cronie-noble-1", ""} {
		for _, acrossBoot := range []bool{false, true} {
			for _, received := range []bool{false, true} {
				original, _, _, _ := registrationRequalificationFixture(t)
				var old journal
				_ = json.Unmarshal(original, &old)
				r := old.Entries[9]
				r.Backend.Backend, r.Received = backend, received
				if backend == "cronie-noble-1" {
					r.Backend.Group = "/system.slice/cronie.service"
				}
				if backend == "" {
					r.Backend.Group, r.Backend.Configuration = "", ""
				}
				old.Entries[9] = r
				original, _ = json.Marshal(old)
				r.Backend.PID++
				r.Backend.Start = "900"
				r.Backend.GroupInode++
				if acrossBoot {
					r.Backend.Boot = uuid.NewString()
					r.Boot = r.Backend.Boot
				}
				r.Nonce, r.Received = uuid.NewString(), false
				old.Entries[9] = r
				intended, sha, files := installerRenewalProjection(t, original, old)
				if err := ValidateInstallerRegistrationRenewalPlan(original, intended, sha, files); err != nil {
					t.Fatal(backend, acrossBoot, received, err)
				}
				if ValidateRegistrationRequalificationPlan(original, intended, sha, files) == nil {
					t.Fatal("frozen manual operation acquired generation renewal")
				}
			}
		}
	}
}

func TestInstallerRegistrationRenewalRefusesUnrelatedAuthorityChanges(t *testing.T) {
	original, _, _, _ := registrationRequalificationFixture(t)
	var old journal
	_ = json.Unmarshal(original, &old)
	r := old.Entries[9]
	r.Backend.PID++
	r.Backend.Start = "900"
	r.Backend.GroupInode++
	r.Backend.Boot = uuid.NewString()
	r.Boot = r.Backend.Boot
	r.Nonce, r.Received = uuid.NewString(), false
	old.Entries[9] = r
	valid, _, _ := installerRenewalProjection(t, original, old)
	for name, change := range map[string]func(*journal){
		"provider":   func(j *journal) { r := j.Entries[9]; r.Backend.Backend = "ubuntu-jammy-cron-v1"; j.Entries[9] = r },
		"group":      func(j *journal) { r := j.Entries[9]; r.Backend.Group = "/system.slice/other.service"; j.Entries[9] = r },
		"wrong-boot": func(j *journal) { r := j.Entries[9]; r.Boot = uuid.NewString(); j.Entries[9] = r },
		"fake-ack":   func(j *journal) { r := j.Entries[9]; r.Received = true; j.Entries[9] = r },
		"same-nonce": func(j *journal) {
			var o journal
			_ = json.Unmarshal(original, &o)
			r := j.Entries[9]
			r.Nonce = o.Entries[9].Nonce
			j.Entries[9] = r
		},
		"helper": func(j *journal) {
			r := j.Entries[9]
			r.Helper = filepath.Join(stateRoot, "helpers", strings.Repeat("d", 64))
			j.Entries[9] = r
		},
		"command":            func(j *journal) { r := j.Entries[9]; r.Contract.Command = "/bin/true"; j.Entries[9] = r },
		"database":           func(j *journal) { r := j.Entries[9]; r.Database = "/tmp/fluxo.db"; j.Entries[9] = r },
		"identity":           func(j *journal) { r := j.Entries[9]; r.Identity = uuid.NewString(); j.Entries[9] = r },
		"predecessor":        func(j *journal) { r := j.Entries[9]; r.Predecessor = "replacement"; j.Entries[9] = r },
		"history":            func(j *journal) { j.Invocations["invented"] = invocation{Status: "completed"} },
		"extra-registration": func(j *journal) { j.Entries[11] = j.Entries[9] },
	} {
		t.Run(name, func(t *testing.T) {
			var next journal
			_ = json.Unmarshal(valid, &next)
			change(&next)
			intended, sha, files := installerRenewalProjection(t, original, next)
			if ValidateInstallerRegistrationRenewalPlan(original, intended, sha, files) == nil {
				t.Fatal("unrelated authority change accepted")
			}
		})
	}
}

func TestInstallerRegistrationRenewalBindsAcknowledgementToNewImage(t *testing.T) {
	original, _, _, _ := registrationRequalificationFixture(t)
	var next journal
	if err := json.Unmarshal(original, &next); err != nil {
		t.Fatal(err)
	}
	imageSHA := strings.Repeat("c", 64)
	helperPath := filepath.Join(stateRoot, "helpers", imageSHA)
	r := next.Entries[9]
	r.RefreshFrom = &helperRefresh{Helper: r.Helper, Nonce: r.Nonce}
	r.Helper = helperPath
	r.Backend.PID++
	r.Backend.Start = "900"
	r.Backend.GroupInode++
	r.Nonce, r.Received = uuid.NewString(), false
	next.Entries[9] = r
	intended, sha, files := installerRenewalProjection(t, original, next)
	withImage := append(files, executiondomain.ActivationFile{Path: helperPath, Before: "absent", Image: true, Mode: 0700})
	if err := ValidateInstallerRefreshedRegistrationRenewalPlan(original, intended, sha, imageSHA, withImage); err != nil {
		t.Fatal(err)
	}
	if ValidateInstallerRegistrationRenewalPlan(original, intended, sha, withImage) == nil ||
		ValidateRegistrationRequalificationPlan(original, intended, sha, withImage) == nil {
		t.Fatal("older task transition accepted a helper replacement")
	}
	if ValidateInstallerRefreshedRegistrationRenewalPlan(original, intended, sha, imageSHA, files) == nil ||
		ValidateInstallerRefreshedRegistrationRenewalPlan(original, intended, sha, strings.Repeat("d", 64), withImage) == nil {
		t.Fatal("renewal accepted a missing or foreign image")
	}
	for _, mutate := range []func(*registration){
		func(r *registration) { r.RefreshFrom = nil },
		func(r *registration) { r.Received = true },
	} {
		changed := r
		mutate(&changed)
		next.Entries[9] = changed
		invalid, sha, files := installerRenewalProjection(t, original, next)
		files = append(files, withImage[len(withImage)-1])
		if ValidateInstallerRefreshedRegistrationRenewalPlan(original, invalid, sha, imageSHA, files) == nil {
			t.Fatal("renewal accepted missing lineage or an invented acknowledgement")
		}
	}
}
