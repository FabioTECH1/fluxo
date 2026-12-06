package rustupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/packages"
	"github.com/google/uuid"
)

func TestRustPackageSupervisorUsesExactObservedUnit(t *testing.T) {
	observe, domain, arrays := inspectPackageUnit, packageDomainPresent, inspectPackageUnitArrays
	t.Cleanup(func() { inspectPackageUnit, packageDomainPresent, inspectPackageUnitArrays = observe, domain, arrays })
	id := uuid.NewString()
	invocation := strings.ReplaceAll(uuid.NewString(), "-", "")
	t.Setenv("INVOCATION_ID", invocation)
	running := fmt.Sprintf("Id=%s\nLoadState=loaded\nActiveState=active\nSubState=running\n"+
		"MainPID=%d\nControlPID=0\nControlGroup=%s\nInvocationID=%s\nTransient=yes\n"+
		"FragmentPath=/run/systemd/transient/%s\nType=exec\nRestart=no\nKillMode=mixed\nSendSIGKILL=no\n"+
		"TimeoutStopUSec=infinity\nUser=root\nGroup=\nDelegate=no\nDropInPaths=\nExecStartPre=\nExecStartPost=\n"+
		"KillSignal=15\nSendSIGHUP=no\nFinalKillSignal=9\nTimeoutStopFailureMode=terminate\nWatchdogUSec=0\nRuntimeMaxUSec=infinity\n"+
		"CollectMode=inactive-or-failed\nEnvironment=FLUXO_ENV=prod FLUXO_DATA_DIR=/var/lib/fluxo\nEnvironmentFiles=\nPassEnvironment=\nUnsetEnvironment=\n"+
		"ExecStop=\nExecStopPost=\nRootDirectory=\nRootImage=\nBindPaths=\nBindReadOnlyPaths=\nPrivateMounts=no\n"+
		"ExecStart={ path=/usr/local/bin/fluxo ; argv[]=/usr/local/bin/fluxo rust-package-worker %s ; ignore_errors=no ; pid=%d }\n",
		packages.RustPackageUnit, os.Getpid(), packages.RustPackageGroup, invocation, packages.RustPackageUnit, id, os.Getpid())
	output := running
	inspectPackageUnit = func(context.Context) (string, error) { return output, nil }
	structured := emptyPackageUnitArrays
	inspectPackageUnitArrays = func(context.Context) (string, error) { return structured, nil }
	present := true
	packageDomainPresent = func() (bool, error) { return present, nil }
	if c, err := currentPackageCustody(t.Context(), id); err != nil || c.Invocation != invocation || c.Operation != id {
		t.Fatalf("valid supervisor identity was refused: %+v %v", c, err)
	}
	if _, err := currentPackageCustody(t.Context(), uuid.NewString()); err == nil {
		t.Fatal("same unit name gave a different queued generation worker authority")
	}
	for _, change := range [][2]string{
		{"KillMode=mixed", "KillMode=control-group"},
		{"SendSIGKILL=no", "SendSIGKILL=yes"},
		{"ActiveState=active", "ActiveState=deactivating"},
		{"DropInPaths=", "DropInPaths=/other.conf"},
		{"PrivateMounts=no", "PrivateMounts=yes"},
		{"KillSignal=15", "KillSignal=9"},
		{"RuntimeMaxUSec=infinity", "RuntimeMaxUSec=1s"},
		{"WatchdogUSec=0", "WatchdogUSec=1s"},
		{"CollectMode=inactive-or-failed", "CollectMode=inactive"},
		{"FLUXO_ENV=prod", "FLUXO_ENV=dev"},
	} {
		output = strings.Replace(running, change[0], change[1], 1)
		if _, err := currentPackageCustody(t.Context(), id); err == nil {
			t.Fatalf("unsafe unit accepted after changing %s", change[0])
		}
	}
	output = running
	for _, bad := range []string{"", strings.Replace(emptyPackageUnitArrays, "a(sb) 0", "a(sb) 1 /bad false", 1),
		strings.Replace(emptyPackageUnitArrays, "as 0", "as 1 PYTHONPATH", 1)} {
		structured = bad
		if _, err := currentPackageCustody(t.Context(), id); err == nil {
			t.Fatalf("unqualified typed supervisor settings accepted: %q", bad)
		}
	}
	output = "Id=" + packages.RustPackageUnit + "\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nMainPID=0\nControlPID=0\nControlGroup=\nFragmentPath=\n"
	if err := requirePackageUnitIdle(t.Context()); err == nil {
		t.Fatal("unit lookup overrode residual cgroup evidence")
	}
	present = false
	if err := requirePackageUnitIdle(t.Context()); err != nil {
		t.Fatalf("collected unit could not be reused: %v", err)
	}
	complete := output
	for _, key := range []string{"ControlGroup", "FragmentPath"} {
		output = strings.Replace(complete, key+"=\n", "", 1)
		if err := requirePackageUnitIdle(t.Context()); err == nil {
			t.Fatalf("missing %s proved idle", key)
		}
	}
	output = complete
	inspectPackageUnit = func(context.Context) (string, error) { return output, errors.New("systemctl exit status 1") }
	if err := requirePackageUnitIdle(t.Context()); err == nil {
		t.Fatal("a nonzero command exit proved the unit was idle")
	}
	inspectPackageUnit = func(context.Context) (string, error) { return output, nil }
	output = strings.Replace(output, "LoadState=not-found", "LoadState=loaded", 1)
	if err := requirePackageUnitIdle(t.Context()); err == nil {
		t.Fatal("pre-existing inactive unit reserved name was reused")
	}
	inspectPackageUnit = func(context.Context) (string, error) { return "", errors.New("observer unavailable") }
	if err := requirePackageUnitIdle(t.Context()); err == nil {
		t.Fatal("unavailable observer proved the unit was idle")
	}
}

func TestRustPackageWriterFencesDelayedAndExpiredClaims(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	id := uuid.NewString()
	op := Operation{ID: id, Request: Request{Action: "install", Version: "1.100.1"}, Status: "running"}
	plan := Plan{ID: uuid.NewString(), Expires: time.Now().Add(time.Minute)}
	if err := claimOperationPhase(t.Context(), database.DB, plan, op, []byte("{}"), "package_queued"); err != nil {
		t.Fatal(err)
	}
	if err := advancePackagePhase(t.Context(), id, "package_queued", "package_preparing", time.Now().Add(-time.Second)); err == nil {
		t.Fatal("expired package generation was admitted")
	}
	if err := finish(id, errors.New("supervisor launch reply lost")); err != nil {
		t.Fatal(err)
	}
	if err := advancePackagePhase(t.Context(), id, "package_queued", "package_preparing", plan.Expires); err == nil {
		t.Fatal("delayed worker acquired package authority after generation was fenced")
	}
}

func TestRustPackageRecoveryKeepsAmbiguousHookOutcomeHeld(t *testing.T) {
	oldUnit, oldDomain, oldHold := inspectPackageUnit, packageDomainPresent, observePackageCustody
	t.Cleanup(func() {
		inspectPackageUnit, packageDomainPresent, observePackageCustody = oldUnit, oldDomain, oldHold
	})
	inspectPackageUnit = func(context.Context) (string, error) {
		return "Id=" + packages.RustPackageUnit + "\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nMainPID=0\nControlPID=0\nControlGroup=\nFragmentPath=\n", nil
	}
	packageDomainPresent = func() (bool, error) { return false, nil }
	id := uuid.NewString()
	observed := 0
	observePackageCustody = func() (packageCustody, error) {
		observed++
		return packageCustody{Operation: id}, nil
	}
	if err := recoverPackageUnit(t.Context(), id, "package_setup"); err == nil || !strings.Contains(err.Error(), "post-install hooks") || observed != 1 {
		t.Fatalf("clean supervisor absence settled an ambiguous hook outcome: observed=%d err=%v", observed, err)
	}
}

func TestInstallerAPTCustodyWrapsRealPackageAdapterBoundaries(t *testing.T) {
	raw, err := os.ReadFile("../../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(raw), "<<'PY_INSTALLER_APT_CUSTODY'\n")
	if !ok {
		t.Fatal("the installer has no embedded package adapter")
	}
	source, _, ok := strings.Cut(body, "\nPY_INSTALLER_APT_CUSTODY\n")
	if !ok {
		t.Fatal("the installer embedded adapter is incomplete")
	}
	fixture, err := os.ReadFile("installer_apt_custody_test.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/usr/bin/python3", "-I", "-c", string(fixture), source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("installer custody fixture: %v\n%s", err, out)
	}
}
