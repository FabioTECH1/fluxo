package rustupdate

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/syscmd"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const packageWorkerBinary = "/usr/local/bin/fluxo"
const packageWorkerCommand = "rust-package-worker"

type packageReview struct {
	Linker  linkerPlan `json:"linker"`
	Expires time.Time  `json:"expires"`
}

type packageCustody struct {
	Operation  string `json:"operation"`
	Boot       string `json:"boot"`
	Invocation string `json:"invocation"`
}

var inspectPackageUnit = func(ctx context.Context) (string, error) {
	return packageObservation(ctx, "/usr/bin/systemctl", "show", "--all", packages.RustPackageUnit,
		"--property=Id,LoadState,ActiveState,SubState,MainPID,ControlPID,ControlGroup,InvocationID,Transient,FragmentPath,DropInPaths,ExecStart,Type,Restart,KillMode,KillSignal,SendSIGHUP,SendSIGKILL,TimeoutStopUSec,TimeoutStopFailureMode,FinalKillSignal,WatchdogUSec,RuntimeMaxUSec,CollectMode,Environment,User,Group,Delegate,RootDirectory,RootImage,PrivateMounts")
}

// systemctl show omits empty structured properties even with --all. Read
// their typed counts directly, so unsupported properties and empty replies
// cannot stand in for an authenticated empty list.
var inspectPackageUnitArrays = func(ctx context.Context) (string, error) {
	return packageObservation(ctx, "/usr/bin/busctl", "--system", "--no-pager", "get-property", "org.freedesktop.systemd1",
		"/org/freedesktop/systemd1/unit/fluxo_2drust_2dpackages_2eservice", "org.freedesktop.systemd1.Service",
		"EnvironmentFiles", "PassEnvironment", "UnsetEnvironment", "ExecStartPre", "ExecStartPost", "ExecStop", "ExecStopPost", "BindPaths", "BindReadOnlyPaths")
}

const emptyPackageUnitArrays = "a(sb) 0\nas 0\nas 0\na(sasbttttuii) 0\na(sasbttttuii) 0\na(sasbttttuii) 0\na(sasbttttuii) 0\na(ssbt) 0\na(ssbt) 0"

func packageObservation(ctx context.Context, command string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.WaitDelay = time.Second
	var out cappedAPTOutput
	cmd.Stdout = &out
	err := cmd.Run()
	if out.exceeded {
		err = errors.Join(err, errors.New("Rust package supervisor output exceeded its observation limit"))
	}
	return out.content.String(), err
}

var packageDomainPresent = packages.RustPackageDomainPresent

func packageUnitProperties(out string) (map[string]string, error) {
	p := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, errors.New("invalid Rust package supervisor status")
		}
		if _, known := p[key]; known {
			return nil, errors.New("duplicate Rust package supervisor property")
		}
		p[key] = value
	}
	if p["Id"] != packages.RustPackageUnit {
		return nil, errors.New("unexpected Rust package supervisor identity")
	}
	return p, nil
}

func requirePackageUnitIdle(ctx context.Context) error {
	out, err := inspectPackageUnit(ctx)
	if err != nil {
		return err
	}
	p, err := packageUnitProperties(out)
	if err != nil {
		return err
	}
	for _, key := range []string{"LoadState", "ActiveState", "SubState", "MainPID", "ControlPID", "ControlGroup", "FragmentPath"} {
		if _, present := p[key]; !present {
			return errors.New("incomplete Rust package supervisor idle status")
		}
	}
	if p["LoadState"] != "not-found" || p["ActiveState"] != "inactive" || p["SubState"] != "dead" ||
		p["MainPID"] != "0" || p["ControlPID"] != "0" || p["ControlGroup"] != "" || p["FragmentPath"] != "" {
		return errors.New("Rust package supervisor is still active, uncollected, or has an unknown unit at its reserved name")
	}
	present, err := packageDomainPresent()
	if err != nil || present {
		return errors.Join(errors.New("Rust package supervisor still has an execution domain"), err)
	}
	return nil
}

func currentPackageCustody(ctx context.Context, id string) (packageCustody, error) {
	var custody packageCustody
	out, err := inspectPackageUnit(ctx)
	if err != nil {
		return custody, err
	}
	p, err := packageUnitProperties(out)
	if err != nil {
		return custody, err
	}
	for key, expected := range map[string]string{
		"LoadState": "loaded", "ActiveState": "active", "SubState": "running",
		"MainPID": strconv.Itoa(os.Getpid()), "ControlPID": "0", "ControlGroup": packages.RustPackageGroup,
		"Transient": "yes", "FragmentPath": "/run/systemd/transient/" + packages.RustPackageUnit,
		"Type": "exec", "Restart": "no", "KillMode": "mixed", "SendSIGKILL": "no", "TimeoutStopUSec": "infinity",
		"KillSignal": "15", "SendSIGHUP": "no", "FinalKillSignal": "9", "TimeoutStopFailureMode": "terminate",
		"WatchdogUSec": "0", "RuntimeMaxUSec": "infinity", "CollectMode": "inactive-or-failed",
		"User": "root", "Group": "", "Delegate": "no", "DropInPaths": "",
		"RootDirectory": "", "RootImage": "", "PrivateMounts": "no",
	} {
		if actual, present := p[key]; !present || actual != expected {
			return custody, fmt.Errorf("unexpected Rust package supervisor %s", key)
		}
	}
	env := strings.Fields(p["Environment"])
	if len(env) != 2 || !(env[0] == "FLUXO_ENV=prod" && env[1] == "FLUXO_DATA_DIR=/var/lib/fluxo" ||
		env[1] == "FLUXO_ENV=prod" && env[0] == "FLUXO_DATA_DIR=/var/lib/fluxo") {
		return custody, errors.New("unexpected Rust package supervisor environment")
	}
	command := "{ path=" + packageWorkerBinary + " ; argv[]=" + packageWorkerBinary + " " + packageWorkerCommand + " " + id + " ; ignore_errors=no ;"
	decoded, invocationErr := hex.DecodeString(p["InvocationID"])
	if !strings.HasPrefix(p["ExecStart"], command) || strings.Count(p["ExecStart"], "{ path=") != 1 ||
		invocationErr != nil || len(decoded) != 16 || os.Getenv("INVOCATION_ID") != p["InvocationID"] {
		return custody, errors.New("invalid Rust package supervisor command or invocation")
	}
	arrays, err := inspectPackageUnitArrays(ctx)
	if err != nil || strings.TrimSpace(arrays) != emptyPackageUnitArrays {
		return custody, errors.Join(errors.New("Rust package supervisor has unqualified environment, commands or mounts"), err)
	}
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return custody, err
	}
	boot := strings.TrimSpace(string(raw))
	if err := validateWorkerID(boot); err != nil {
		return custody, err
	}
	return packageCustody{id, boot, p["InvocationID"]}, nil
}

func launchPackageUnit(ctx context.Context, id string) error {
	if err := requirePackageUnitIdle(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out cappedAPTOutput
	err := syscmd.RunMaintenance(ctx, "", &out, nil, "/usr/bin/systemd-run", "--quiet", "--collect",
		"--unit="+packages.RustPackageUnit, "--slice=system.slice",
		"--property=User=root", "--property=Type=exec", "--property=Restart=no", "--property=KillMode=mixed",
		"--property=KillSignal=SIGTERM", "--property=SendSIGKILL=no", "--property=TimeoutStopSec=infinity",
		"--property=WatchdogSec=0", "--property=RuntimeMaxSec=infinity",
		"--setenv=FLUXO_ENV=prod", "--setenv=FLUXO_DATA_DIR=/var/lib/fluxo",
		"--", packageWorkerBinary, packageWorkerCommand, id)
	if out.exceeded {
		return errors.Join(err, errors.New("Rust package supervisor launch reply exceeded its limit"))
	}
	return err
}

func validateWorkerID(id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return errors.New("invalid Rust package worker UUID")
	}
	return nil
}

func workerReview(ctx context.Context, id string) (version, manifest, phase string, review packageReview, err error) {
	var raw string
	err = database.DB.QueryRowContext(ctx, `SELECT version,manifest_sha256,phase,reviewed_identity
		FROM rust_toolchain_operations WHERE id=? AND status='running' AND action='install' AND site_id=0`, id).
		Scan(&version, &manifest, &phase, &raw)
	if err != nil {
		return
	}
	var envelope struct {
		Worker *packageReview `json:"package_worker"`
	}
	if err = json.Unmarshal([]byte(raw), &envelope); err == nil {
		if envelope.Worker == nil || len(envelope.Worker.Linker.Packages) == 0 || !laravelrust.ValidVersion(version) {
			err = errors.New("Rust package generation lacks its exact review")
		} else {
			review = *envelope.Worker
		}
	}
	return
}

func advancePackagePhase(ctx context.Context, id, from, to string, expires time.Time) error {
	return withWriter(ctx, database.DB, func(conn *sql.Conn) error {
		if !expires.IsZero() && !time.Now().Before(expires) {
			return errors.New("Rust package review expired at worker admission")
		}
		res, err := conn.ExecContext(ctx, "UPDATE rust_toolchain_operations SET phase=? WHERE id=? AND status='running' AND phase=?", to, id, from)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil || count != 1 {
			return errors.New("Rust package generation has already been claimed or fenced")
		}
		return nil
	})
}

func writePackageCustody(c packageCustody) error {
	file, err := os.OpenFile(packages.RustPackageHold, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := errors.Join(json.NewEncoder(file).Encode(c), file.Sync(), file.Close()); err != nil {
		return err
	}
	return laravelrust.SyncDirectory(filepath.Dir(packages.RustPackageHold))
}

func readPackageCustody() (packageCustody, error) {
	var c packageCustody
	file, err := os.OpenFile(packages.RustPackageHold, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return c, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || validateRootFile(info) != nil || info.Mode().Perm() != 0600 || info.Size() > 4096 {
		return c, errors.New("invalid Rust package custody record")
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &c) != nil {
		return c, errors.New("unreadable Rust package custody record")
	}
	decoded, err := hex.DecodeString(c.Invocation)
	if err != nil || len(decoded) != 16 || validateWorkerID(c.Operation) != nil || validateWorkerID(c.Boot) != nil {
		return c, errors.New("invalid Rust package custody identity")
	}
	return c, nil
}

func clearPackageCustody(want packageCustody) error {
	current, err := readPackageCustody()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if current != want {
			return errors.New("Rust package custody belongs to another worker")
		}
		if err := os.Remove(packages.RustPackageHold); err != nil {
			return err
		}
	}
	return laravelrust.SyncDirectory(filepath.Dir(packages.RustPackageHold))
}

// RunPackageWorker uses the service's signal context for preparation. The
// admitted native child drains synchronously before any of these leases exit.
func RunPackageWorker(ctx context.Context, id string) error {
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" || os.Getenv("FLUXO_DATA_DIR") != "/var/lib/fluxo" || validateWorkerID(id) != nil {
		return errors.New("Rust package worker requires the fixed installed production scope")
	}
	dbPath := "/var/lib/fluxo/fluxo.db"
	info, err := os.Lstat(dbPath)
	if err != nil || validateRootFile(info) != nil {
		return errors.New("Rust package worker requires the existing canonical panel database")
	}
	active, err := os.Stat("/proc/self/exe")
	installed, statErr := os.Lstat(packageWorkerBinary)
	if err != nil || statErr != nil || validateRootFile(installed) != nil || !os.SameFile(active, installed) {
		return errors.New("Rust package worker requires the exact installed executable")
	}
	lockCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	initialCustody, err := currentPackageCustody(lockCtx, id)
	if err != nil {
		return err
	}
	scheduler.SetDatabasePath(dbPath)
	if err := database.OpenExistingBaseWorker(lockCtx, dbPath); err != nil {
		return err
	}
	if err := requireInstalledPanel(lockCtx); err != nil {
		return err
	}
	_, _, phase, _, err := workerReview(lockCtx, id)
	if err != nil || phase != "package_queued" {
		return errors.Join(errors.New("Rust package generation is no longer queued"), err)
	}
	lockCtx, err = packages.RustPackageWorkerContext(lockCtx, id)
	if err != nil {
		return err
	}
	release, err := acquireHostLocks(lockCtx)
	if err != nil {
		return err
	}
	defer release()
	unlock, err := packages.GoBuild(lockCtx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := packages.GoBuildIdle(); err != nil {
		return err
	}
	if err := requireInstalledPanel(ctx); err != nil {
		return err
	}
	if err := checkHostMaintenance(); err != nil {
		return err
	}
	if err := maintenancetask.RequireRustPackageCustody(ctx); err != nil {
		return err
	}
	version, manifest, phase, review, err := workerReview(ctx, id)
	if err != nil || phase != "package_queued" {
		return errors.Join(errors.New("Rust package generation is no longer queued"), err)
	}
	stageCtx, cancelStage := context.WithTimeout(ctx, 20*time.Minute)
	defer cancelStage()
	dist, err := laravelrust.SignedManifest(stageCtx, version)
	if err != nil || dist.ManifestSHA256 != manifest {
		return errors.Join(errors.New("reviewed Rust compiler manifest changed"), err)
	}
	current, err := plannedLinker(stageCtx)
	if err != nil || !sameLinkerPlan(current, review.Linker) {
		return errors.Join(errors.New("reviewed Ubuntu linker prerequisites changed"), err)
	}
	custody, err := currentPackageCustody(stageCtx, id)
	if err != nil || custody != initialCustody {
		return errors.Join(errors.New("Rust package supervisor identity changed before claim"), err)
	}
	if err := requireInstalledPanel(stageCtx); err != nil {
		return err
	}
	if err := advancePackagePhase(stageCtx, id, "package_queued", "package_preparing", review.Expires); err != nil {
		return err
	}
	if err := writePackageCustody(custody); err != nil {
		return err
	}
	if err := advancePackagePhase(stageCtx, id, "package_preparing", "package_setup", time.Time{}); err != nil {
		return err
	}
	err = setupLinker(stageCtx, review.Linker)
	// From here, package result custody must settle independently of stop.
	outcome, stopOutcome := context.WithTimeout(context.Background(), 30*time.Second)
	defer stopOutcome()
	if authorityErr := requireInstalledPanel(outcome); authorityErr != nil {
		return errors.Join(err, authorityErr)
	}
	if err != nil {
		if errors.Is(err, errPackagePreparation) {
			if e := advancePackagePhase(outcome, id, "package_setup", "package_refused", time.Time{}); e != nil {
				return errors.Join(err, e)
			}
			if e := clearPackageCustody(custody); e != nil {
				return errors.Join(err, e)
			}
			return finish(id, err)
		}
		return err
	}
	if err := advancePackagePhase(outcome, id, "package_setup", "packages_ready", time.Time{}); err != nil {
		return err
	}
	if err := clearPackageCustody(custody); err != nil {
		return err
	}
	plan := Plan{Request: Request{Action: "install", Version: version}, distribution: dist}
	if err := applyPlan(stageCtx, plan, id); err != nil {
		return err
	}
	if err := requireInstalledPanel(stageCtx); err != nil {
		return err
	}
	return finish(id, nil)
}

var observePackageCustody = readPackageCustody
var errPackageOutcomeUncertain = errors.New("Rust package handoff outcome is uncertain. Retain custody and review native actions and post-install hooks.")

func recoverPackageUnit(ctx context.Context, id, phase string) error {
	if err := requirePackageUnitIdle(ctx); err != nil {
		return err
	}
	custody, err := observePackageCustody()
	if errors.Is(err, os.ErrNotExist) && phase != "package_setup" {
		return nil
	}
	if err != nil || custody.Operation != id {
		return errors.Join(errors.New("Rust package custody requires operator review"), err)
	}
	switch phase {
	case "package_setup":
		// Installed packages cannot prove the reviewed post hooks finished.
		// Preserve the hold for manual reconciliation after ambiguous death.
		return errPackageOutcomeUncertain
	case "package_preparing", "packages_ready", "package_refused":
		// Preparation has not handed work to APT. The latter phases already
		// recorded the positive native outcome before removing the hold.
	default:
		return errors.New("unexpected Rust package custody phase")
	}
	if err := requireInstalledPanel(ctx); err != nil {
		return err
	}
	return clearPackageCustody(custody)
}
