package scheduler

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"testing"
	"time"
)

// This test only observes the actual source candidate installed by the guarded
// disposable hosted controller. It never substitutes a selector or writes an
// authority journal, loader epoch, receipt, ACK or package payload manifest.
func TestHostedNobleSystemd19ClosureAndFirstEpoch(t *testing.T) {
	if os.Geteuid() != 0 || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" ||
		os.Getenv("FLUXO_NOBLE_SYSTEMD_CANDIDATE") != "1" || os.Getenv("GITHUB_ACTIONS") != "true" ||
		os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Getenv("RUNNER_ARCH") != "X64" ||
		os.Getenv("GITHUB_REF") != "refs/heads/test/noble-systemd-compatibility" {
		t.Skip("explicit disposable Ubuntu24 AMD64 hosted branch fixture only")
	}
	if stateDir != "/var/lib/fluxo-scheduler" || databasePath != "/var/lib/fluxo/fluxo.db" || cronDir != "/etc/cron.d" {
		t.Fatal("native observation cannot use substituted Scheduler paths")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	before, err := QualifyCronBackend(ctx)
	// Noble retains its historical empty backend/group labels. The real
	// qualifier validates its pinned cron service and complete live closure.
	if err != nil || before.Backend != "" {
		t.Fatal("actual production Noble provider", err)
	}
	closure, err := inspectPAMCandidate(nobleLoaderPAMProfileID, before.PID)
	if err != nil || !closure.Qualified {
		t.Fatal("actual installed/running vendor PAM/NSS/ELF closure", err)
	}
	const version = "255.4-1ubuntu8.19"
	for _, name := range []string{"systemd", "libsystemd-shared", "libsystemd0", "libudev1", "libnss-systemd", "libpam-systemd"} {
		if closure.Packages[name] != version {
			t.Fatalf("actual %s is not reviewed .19", name)
		}
	}
	after, err := QualifyCronBackend(ctx)
	if err != nil || before != after {
		t.Fatal("provider changed around actual closure inspection", err)
	}
	if err = WaitInstallerLoaderAcknowledgements(ctx); err != nil {
		t.Fatal("actual installer loading-readiness check", err)
	}
	provider, err := QualifyCronBackend(ctx)
	if err != nil {
		t.Fatal("actual complete vendor provider identity", err)
	}
	unlock, err := lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	j, err := read()
	if err != nil || j.Schema != loaderEpochSchema || !j.LoaderEpochEstablished || len(j.Entries) != 0 ||
		len(j.Invocations) != 0 || len(j.Holds) != 0 || j.Upgrade != nil {
		t.Fatal("actual initialized empty Scheduler core is not ready", err)
	}
	s, err := readLoaderStore()
	if err != nil || s.Current == "" || s.Pending != "" {
		t.Fatal("real loader publication did not finish", err)
	}
	epoch, found := s.Epochs[s.Current]
	if !found || epoch.Phase != "published" || epoch.Predecessor != "" || len(epoch.Targets) != 0 ||
		epoch.Provider.Identity != provider || !loaderDigestValid(epoch.Provider.PolicyHash) || !loaderDigestValid(epoch.Provider.RuntimeHash) {
		t.Fatal("first genuine empty-target loader epoch is missing or differs from the actual provider")
	}
	if err = RequireLoaderEpochReadyLocked(ctx, j); err != nil {
		t.Fatal("real recorded epoch fails ordinary readiness", err)
	}
	report := struct {
		Qualified                 bool               `json:"qualified"`
		LoaderReady               bool               `json:"loader_ready"`
		EmptyTargetEpochPublished bool               `json:"empty_target_epoch_published"`
		SystemdVersion            string             `json:"systemd_version"`
		LoaderEpoch               string             `json:"loader_epoch"`
		Closure                   pamCandidateReport `json:"closure"`
	}{true, true, true, version, epoch.ID, closure}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile("/var/lib/fluxo-noble-hosted-report.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.Write(append(raw, '\n'))
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		t.Fatal("native evidence publication", writeErr, syncErr, closeErr)
	}
}
