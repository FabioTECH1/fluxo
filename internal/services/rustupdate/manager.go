package rustupdate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/safeinput"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/services/siteexecution"
	"fluxo/internal/syscmd"
	"github.com/google/uuid"
	"golang.org/x/mod/semver"
	"golang.org/x/sys/unix"
)

type Compiler struct {
	Version      string `json:"version"`
	Default      bool   `json:"default"`
	InUse        bool   `json:"in_use"`
	Ready        bool   `json:"ready"`
	CargoVersion string `json:"cargo_version,omitempty"`
	Target       string `json:"target,omitempty"`
}

type Status struct {
	Ready           bool       `json:"ready"`
	BuildToolsError string     `json:"build_tools_error,omitempty"`
	CPUs            int        `json:"cpus"`
	Default         string     `json:"default_version"`
	Latest          string     `json:"latest_version,omitempty"`
	CatalogWarning  string     `json:"catalog_warning,omitempty"`
	Catalog         []string   `json:"catalog"`
	Operation       *Operation `json:"operation,omitempty"`
	CheckedAt       *time.Time `json:"checked_at,omitempty"`
	Installed       []Compiler `json:"installed"`
}

type Request struct {
	Action  string `json:"action"`
	Version string `json:"version"`
	SiteID  int    `json:"site_id,omitempty"`
}

type Plan struct {
	ID string `json:"plan_id"`
	Request
	Previous       string    `json:"previous_version,omitempty"`
	LinkerPackages []string  `json:"linker_packages,omitempty"`
	Expires        time.Time `json:"expires_at"`
	distribution   laravelrust.Distribution
	identity       laravelrust.Identity
	project        string
	retirement     laravelrust.Retirement
	linker         linkerPlan
}

type Operation struct {
	ID string `json:"id"`
	Request
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type Manager struct {
	mu    sync.Mutex
	plans map[string]Plan
}

func NewManager() *Manager { return &Manager{plans: make(map[string]Plan)} }

// Run the callback after SQLite has admitted this connection as the writer.
func withWriter(ctx context.Context, db *sql.DB, run func(*sql.Conn) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		recovery, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(recovery, "ROLLBACK"); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	if err := run(conn); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	committed = err == nil
	return err
}

func (m *Manager) Status(ctx context.Context) (Status, error) {
	status := Status{CPUs: laravelrust.EffectiveCPUs(), Installed: []Compiler{}, Catalog: []string{}}
	var catalog []byte
	var checkedAt int64
	err := database.DB.QueryRowContext(ctx, "SELECT latest,versions,checked_at,warning FROM rust_catalog WHERE singleton=1").
		Scan(&status.Latest, &catalog, &checkedAt, &status.CatalogWarning)
	if err == nil {
		if err := json.Unmarshal(catalog, &status.Catalog); err != nil {
			return status, err
		}
		checked := time.Unix(checkedAt, 0).UTC()
		status.CheckedAt = &checked
	} else if !errors.Is(err, sql.ErrNoRows) {
		return status, err
	}
	var id string
	err = database.DB.QueryRow("SELECT id FROM rust_toolchain_operations ORDER BY rowid DESC LIMIT 1").Scan(&id)
	if err == nil {
		op, operationErr := GetOperation(id)
		if operationErr != nil {
			return status, operationErr
		}
		status.Operation = &op
	} else if !errors.Is(err, sql.ErrNoRows) {
		return status, err
	}
	status.Default, err = laravelrust.DefaultVersion(database.DB)
	if err != nil {
		return status, err
	}
	if err := laravelrust.SafeDirectory(laravelrust.CompilerRoot); err != nil {
		if os.IsNotExist(err) {
			return status, nil
		}
		return status, err
	}
	if err := laravelrust.NativeLinkerReady(ctx); err != nil {
		status.BuildToolsError = err.Error()
	}
	root, err := os.Open(laravelrust.CompilerRoot)
	if err != nil {
		return status, err
	}
	defer root.Close()
	entries, err := root.ReadDir(513)
	if err != nil && !errors.Is(err, io.EOF) {
		return status, err
	}
	if len(entries) > 512 {
		return status, errors.New("managed Rust directory contains too many entries")
	}
	refs, err := laravelrust.StatusReferences(ctx, database.DB)
	if err != nil {
		return status, err
	}
	for _, entry := range entries {
		version := entry.Name()
		if !laravelrust.ValidVersion(version) {
			continue
		}
		compiler := Compiler{Version: version, Default: version == status.Default, InUse: refs[version]}
		if receipt, err := laravelrust.Installation(version); err == nil {
			compiler.CargoVersion, compiler.Target = receipt.CargoVersion, receipt.Target
			compiler.Ready = laravelrust.QuickReady(version, receipt)
		}
		status.Ready = status.Ready || (compiler.Ready && status.BuildToolsError == "")
		status.Installed = append(status.Installed, compiler)
	}
	slices.SortFunc(status.Installed, func(a, b Compiler) int { return semver.Compare("v"+b.Version, "v"+a.Version) })
	return status, nil
}

func (m *Manager) Check(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	distribution, err := laravelrust.SignedManifest(ctx, "stable")
	if err != nil {
		return Status{}, err
	}
	catalog := []string{distribution.Version}
	minor, _ := strconv.Atoi(strings.Split(distribution.Version, ".")[1])
	var channels []string
	for offset := 0; offset <= 3 && minor >= offset; offset++ {
		current := minor - offset
		channels = append(channels, fmt.Sprintf("1.%d.0", current))
		if offset > 0 {
			channels = append(channels, fmt.Sprintf("1.%d", current))
		}
	}
	type result struct {
		version string
		err     error
	}
	results := make(chan result, len(channels))
	for _, channel := range channels {
		go func() {
			release, err := laravelrust.SignedManifest(ctx, channel)
			results <- result{release.Version, err}
		}()
	}
	var failedChecks int
	for range channels {
		candidate := <-results
		if candidate.err != nil {
			failedChecks++
		}
		if candidate.err == nil && !slices.Contains(catalog, candidate.version) {
			catalog = append(catalog, candidate.version)
		}
	}
	slices.SortFunc(catalog, func(a, b string) int { return semver.Compare("v"+b, "v"+a) })
	raw, err := json.Marshal(catalog)
	if err != nil {
		return Status{}, err
	}
	warning := ""
	if failedChecks > 0 {
		warning = "Some historical Rust versions could not be verified. Check for updates to try again."
	}
	if err := persistCatalog(ctx, database.DB, distribution.Version, raw, warning); err != nil {
		return Status{}, err
	}
	return m.Status(ctx)

}

func persistCatalog(ctx context.Context, db *sql.DB, version string, catalog []byte, warning string) error {
	return withWriter(ctx, db, func(conn *sql.Conn) error {
		var old string
		err := conn.QueryRowContext(ctx, "SELECT latest FROM rust_catalog WHERE singleton=1").Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if old != "" && semver.Compare("v"+version, "v"+old) < 0 {
			return errors.New("Rust server returned an older stable release")
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO rust_catalog(singleton,latest,versions,checked_at,warning) VALUES(1,?,?,?,?)
			ON CONFLICT(singleton) DO UPDATE SET latest=excluded.latest,versions=excluded.versions,checked_at=excluded.checked_at,warning=excluded.warning`,
			version, string(catalog), time.Now().UTC().Unix(), warning)
		return err
	})
}

func prepare(ctx context.Context, req Request, project *string) (string, error) {
	if !laravelrust.ValidVersion(req.Version) || req.SiteID < 0 || (req.Action == "select") != (req.SiteID > 0) {
		return "", errors.New("invalid Rust compiler request")
	}
	db := database.DB
	previous, err := laravelrust.DefaultVersion(db)
	if err != nil {
		return "", err
	}
	switch req.Action {
	case "install":
		if _, err := os.Lstat(filepath.Join(laravelrust.CompilerRoot, req.Version)); !os.IsNotExist(err) {
			return "", errors.New("Rust compiler destination already exists")
		}
	case "set_default":
		if err := laravelrust.Ready(ctx, req.Version); err != nil {
			return "", errors.New("select a ready managed Rust compiler")
		}
		var unpinned bool
		err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sites s WHERE s.app_type='laravel-rust'
			AND NOT EXISTS(SELECT 1 FROM rust_site_compilers p WHERE p.site_id=s.id))`).Scan(&unpinned)
		if err != nil {
			return "", err
		}
		if unpinned {
			return "", errors.New("Rust default cannot change while any Rust site lacks a compiler pin")
		}
	case "select":
		var appType, deletion, path string
		if err := db.QueryRow("SELECT app_type, COALESCE(deletion_status,''),path FROM sites WHERE id=?", req.SiteID).Scan(&appType, &deletion, &path); err != nil || appType != laravelrust.AppType || deletion != "" {
			return "", errors.New("site is unavailable for Rust compiler selection")
		}
		if err := laravelrust.Ready(ctx, req.Version); err != nil {
			return "", errors.New("select a ready managed Rust compiler")
		}
		path, err = safeinput.NormalizeManagedSitePath(path)
		if err != nil {
			return "", err
		}
		helper, err := os.Executable()
		if err != nil {
			return "", err
		}
		digest, err := syscmd.RunApplicationProbe(ctx, 15*time.Second, "fluxo", path, helper, "laravel-rust-selection", path, req.Version)
		if err != nil {
			return "", fmt.Errorf("could not verify the selected Cargo application for Rust %s: %w", req.Version, err)
		}
		*project = strings.TrimSpace(digest)
		if message, found := strings.CutPrefix(*project, "workspace: "); found {
			return "", errors.New(message)
		}
		if len(*project) != 64 {
			return "", errors.New("Rust workspace inspection did not return a project digest")
		}
		previous, err = laravelrust.SiteVersion(db, req.SiteID)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err != nil {
			return "", err
		}
	case "remove":
		if previous == req.Version {
			return "", errors.New("the default Rust compiler cannot be removed")
		}
		if _, err := laravelrust.Installation(req.Version); err != nil {
			return "", errors.New("managed Rust compiler is missing or has an invalid receipt")
		}
		used, err := laravelrust.Referenced(db, req.Version)
		if err != nil {
			return "", err
		}
		if used {
			return "", errors.New("this Rust compiler is pinned to a site or retained for deployment recovery")
		}
	default:
		return "", errors.New("invalid Rust compiler action")
	}
	return previous, nil
}

func (m *Manager) Review(ctx context.Context, req Request) (Plan, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var project string
	previous, err := prepare(ctx, req, &project)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{ID: uuid.NewString(), Request: req, Previous: previous, Expires: time.Now().UTC().Add(5 * time.Minute), project: project}
	if req.Action == "install" {
		plan.distribution, err = laravelrust.SignedManifest(ctx, req.Version)
		if err == nil {
			plan.linker, err = plannedLinker(ctx)
			plan.LinkerPackages = plan.linker.display()
		}
	} else if req.Action == "remove" {
		plan.retirement, err = laravelrust.ReviewRetirement(ctx, req.Version)
		plan.identity = plan.retirement.Identity
	} else {
		plan.identity, err = laravelrust.InstallationIdentity(ctx, req.Version)
	}
	if err != nil {
		return Plan{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, old := range m.plans {
		if time.Now().After(old.Expires) {
			delete(m.plans, id)
		}
	}
	if len(m.plans) >= 128 {
		return Plan{}, errors.New("too many outstanding Rust compiler reviews")
	}
	m.plans[plan.ID] = plan
	return plan, nil
}

func (m *Manager) Apply(ctx context.Context, planID, requestID string) (Operation, error) {
	if err := requireInstalledPanel(ctx); err != nil {
		return Operation{}, err
	}

	planUUID, planErr := uuid.Parse(planID)
	requestUUID, requestErr := uuid.Parse(requestID)
	if planErr != nil || requestErr != nil || planUUID == requestUUID {
		return Operation{}, errors.New("invalid Rust compiler review or request ID")
	}
	planID, requestID = planUUID.String(), requestUUID.String()
	m.mu.Lock()
	defer m.mu.Unlock()
	if op, err := GetOperation(requestID); err == nil {
		var existing string
		if err := database.DB.QueryRow("SELECT plan_id FROM rust_toolchain_operations WHERE id=?", requestID).Scan(&existing); err != nil || existing != planID {
			return Operation{}, errors.New("request ID belongs to a different Rust review")
		}
		return op, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Operation{}, err
	}
	plan, ok := m.plans[planID]
	if !ok || time.Now().After(plan.Expires) {
		return Operation{}, errors.New("review expired or already used; review the Rust operation again")
	}
	lockCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Acquire per-site execution before the shared build lock, as deployment does.
	releaseSite := func() {}
	if plan.SiteID > 0 {
		var admitted bool
		releaseSite, admitted = siteexecution.Write(plan.SiteID)
		if !admitted {
			return Operation{}, errors.New("the site is busy; try again after its operation finishes")
		}
	}
	releaseHost, err := admitHost(lockCtx)
	if err != nil {
		releaseSite()
		return Operation{}, err
	}
	unlock, err := packages.GoBuild(lockCtx)
	if err != nil {
		releaseHost()
		releaseSite()
		return Operation{}, err
	}
	fail := func(err error) (Operation, error) { unlock(); releaseHost(); releaseSite(); return Operation{}, err }
	if err := packages.GoBuildIdle(); err != nil {
		return fail(err)
	}
	if plan.Action == "remove" {
		for id, other := range m.plans {
			if id != plan.ID && other.Action != "remove" && other.Version == plan.Version && time.Now().Before(other.Expires) {
				return fail(errors.New("a competing Rust review still references this compiler"))
			}
		}
	}
	var running bool
	err = database.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM rust_toolchain_operations WHERE status='running')").Scan(&running)
	if err != nil || running {
		if err == nil {
			err = errors.New("a Rust compiler change is still running or awaiting recovery")
		}
		return fail(err)
	}
	var project string
	if previous, err := prepare(ctx, plan.Request, &project); err != nil {
		return fail(err)
	} else if previous != plan.Previous || project != plan.project {
		return fail(errors.New("Rust compiler state changed after review; review the operation again"))
	}
	if plan.Action != "install" {
		identity, err := laravelrust.InstallationIdentity(ctx, plan.Version)
		if err != nil || identity != plan.identity {
			return fail(errors.New("managed Rust compiler identity changed after review"))
		}
	}
	if plan.Action == "install" {
		current, err := plannedLinker(ctx)
		if err != nil {
			return fail(err)
		}
		if !sameLinkerPlan(current, plan.linker) {
			return fail(errors.New("Rust linker setup changed after review"))
		}
	}
	if time.Now().After(plan.Expires) {
		return fail(errors.New("Rust review expired during admission; review the operation again"))
	}
	op := Operation{ID: requestID, Request: plan.Request, Status: "running"}
	if plan.Action != "remove" {
		plan.retirement.Identity = plan.identity
	}
	phase := "claimed"
	var worker *packageReview
	if len(plan.linker.Packages) != 0 {
		if err := maintenancetask.RequireRustPackageCustody(ctx); err != nil {
			return fail(err)
		}
		if err := requirePackageUnitIdle(ctx); err != nil {
			return fail(err)
		}
		phase = "package_queued"
		worker = &packageReview{Linker: plan.linker, Expires: plan.Expires}
	}
	identity, err := json.Marshal(struct {
		laravelrust.Retirement
		Worker *packageReview `json:"package_worker,omitempty"`
	}{plan.retirement, worker})
	if err != nil {
		return fail(err)
	}
	if err := requireInstalledPanel(ctx); err != nil {
		return fail(err)
	}
	if err := claimOperationPhase(ctx, database.DB, plan, op, identity, phase); err != nil {
		return fail(err)
	}
	delete(m.plans, plan.ID)
	if worker != nil {
		unlock()
		releaseHost()
		releaseSite()
		// A missing launch reply is ambiguous. Only the fixed unit may
		// claim this generation and recovery will fence any delayed start.
		if err := launchPackageUnit(ctx, op.ID); err != nil {
			log.Printf("Rust package worker %s launch needs reconciliation: %v", op.ID, err)
		}
		go retryRecovery()
		return op, nil
	}
	go func() {
		defer releaseSite()
		defer releaseHost()
		defer unlock()
		runCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		if err := requireInstalledPanel(runCtx); err != nil {
			log.Printf("Rust operation %s paused for installed database authority: %v", op.ID, err)
			go retryRecovery()
			return
		}
		if err := applyPlan(runCtx, plan, op.ID); err != nil {
			log.Printf("Rust operation %s: %v", op.ID, err)
			recovery, stopRecovery := context.WithTimeout(context.Background(), 2*time.Minute)
			recoverErr := requireInstalledPanel(recovery)
			if recoverErr == nil {
				recoverErr = recoverOperation(recovery, op.ID, err)
			}
			stopRecovery()
			if recoverErr != nil {
				log.Printf("Rust operation %s still needs recovery: %v", op.ID, recoverErr)
				go retryRecovery()
			}
			return
		}
		err := requireInstalledPanel(runCtx)
		if err == nil {
			err = finish(op.ID, nil)
		}
		if err != nil {
			log.Printf("Rust operation %s completion needs recovery: %v", op.ID, err)
			go retryRecovery()
		}
	}()
	return op, nil
}

func claimOperation(ctx context.Context, db *sql.DB, plan Plan, op Operation, identity []byte) error {
	return claimOperationPhase(ctx, db, plan, op, identity, "claimed")
}

func claimOperationPhase(ctx context.Context, db *sql.DB, plan Plan, op Operation, identity []byte, phase string) error {
	return withWriter(ctx, db, func(conn *sql.Conn) error {
		if !time.Now().Before(plan.Expires) {
			return errors.New("Rust review expired before it could be recorded")
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO rust_toolchain_operations(id,plan_id,action,version,site_id,status,reviewed_identity,manifest_sha256,phase)
			VALUES(?,?,?,?,?,?,?,?,?)`, op.ID, plan.ID, op.Action, op.Version, op.SiteID, op.Status, string(identity), plan.distribution.ManifestSHA256, phase)
		return err
	})
}

func applyPlan(ctx context.Context, plan Plan, operation string) error {
	db := database.DB
	switch plan.Action {
	case "set_default":
		_, err := db.Exec("INSERT INTO rust_toolchain_default(singleton,version) VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET version=excluded.version", plan.Version)
		return err
	case "select":
		_, err := db.Exec(`INSERT INTO rust_site_compilers(site_id,version) VALUES(?,?) ON CONFLICT(site_id)
			DO UPDATE SET previous_version=CASE WHEN version!=excluded.version THEN version ELSE previous_version END,version=excluded.version`, plan.SiteID, plan.Version)
		return err
	case "install":
		if len(plan.linker.Packages) > 0 {
			return errors.New("Rust linker packages require their supervised worker")
		}
		if err := laravelrust.NativeLinkerReady(ctx); err != nil {
			return err
		}
		// Retain a sole compiler installed by an older panel before a second
		// version makes implicit selection ambiguous.
		if err := requireInstalledPanel(ctx); err != nil {
			return err
		}
		if err := laravelrust.PreserveDefault(db); err != nil {
			return err
		}
		_, err := laravelrust.StageDistribution(ctx, plan.distribution, operation, func(stage laravelrust.Identity) error {
			raw, err := json.Marshal(stage)
			if err != nil {
				return err
			}
			_, err = db.Exec("UPDATE rust_toolchain_operations SET phase='staged',stage_identity=? WHERE id=?", string(raw), operation)
			return err
		}, func() error { return requireInstalledPanel(ctx) })
		if err != nil {
			return err
		}
		if err := requireInstalledPanel(ctx); err != nil {
			return err
		}
		return laravelrust.PreserveDefault(db)
	case "remove":
		from := filepath.Join(laravelrust.CompilerRoot, plan.Version)
		retired := filepath.Join(laravelrust.CompilerRoot, ".removed-"+operation)
		retirement, err := laravelrust.ReviewRetirement(ctx, plan.Version)
		if err != nil || retirement.Identity != plan.retirement.Identity || !slices.Equal(retirement.Children, plan.retirement.Children) {
			return errors.New("reviewed Rust tree changed before retirement")
		}
		if err := requireInstalledPanel(ctx); err != nil {
			return err
		}
		used, err := laravelrust.Referenced(db, plan.Version)
		if err != nil || used {
			return errors.Join(errors.New("Rust compiler retirement references changed"), err)
		}
		if err := requireInstalledPanel(ctx); err != nil {
			return err
		}
		if err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, retired, unix.RENAME_NOREPLACE); err != nil {
			return err
		}
		return finishRetirement(ctx, operation, plan.Version, plan.retirement, "claimed")
	}
	return errors.New("unknown Rust compiler operation")
}

func finishRetirement(ctx context.Context, id, version string, expected laravelrust.Retirement, phase string) error {
	if len(expected.Children) == 0 {
		return errors.New("retired Rust tree has no durable reviewed inventory")
	}
	return retireReviewedTree(phase,
		func() error { return laravelrust.CheckRetiredPayload(ctx, id, expected) },
		func() error {
			if err := laravelrust.SyncDirectory(laravelrust.CompilerRoot); err != nil {
				return err
			}
			if err := requireInstalledPanel(ctx); err != nil {
				return err
			}
			if used, err := laravelrust.Referenced(database.DB, version); err != nil || used {
				return errors.Join(errors.New("Rust compiler retirement references changed"), err)
			}
			_, err := database.DB.Exec("UPDATE rust_toolchain_operations SET phase='retired' WHERE id=?", id)
			return err
		},
		func() error {
			return laravelrust.RemoveRetiredPayload(ctx, id, expected, func() error {
				if err := requireInstalledPanel(ctx); err != nil {
					return err
				}
				if used, err := laravelrust.Referenced(database.DB, version); err != nil || used {
					return errors.Join(errors.New("Rust compiler retirement references changed"), err)
				}
				return nil
			})
		})
}

func retireReviewedTree(phase string, inspect, commit, remove func() error) error {
	if phase != "retired" {
		if err := inspect(); err != nil {
			return err
		}
		if err := commit(); err != nil {
			return err
		}
	}
	return remove()
}

func finish(id string, err error) error {
	status, message := "completed", ""
	if err != nil {
		status, message = "failed", err.Error()
	}
	_, err = database.DB.Exec("UPDATE rust_toolchain_operations SET status=?,message=? WHERE id=?", status, message, id)
	return err
}

func GetOperation(id string) (Operation, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return Operation{}, err
	}
	op := Operation{ID: parsed.String()}
	err = database.DB.QueryRow("SELECT action,version,site_id,status,message FROM rust_toolchain_operations WHERE id=?", op.ID).
		Scan(&op.Action, &op.Version, &op.SiteID, &op.Status, &op.Message)
	return op, err
}

func requireInstalledPanel(ctx context.Context) error {
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" {
		return errors.New("Rust changes require the installed root panel")
	}
	for _, dir := range []string{"/", "/usr", "/usr/local", "/usr/local/bin", "/var", "/var/lib", "/var/lib/fluxo"} {
		if err := laravelrust.SafeDirectory(dir); err != nil {
			return errors.New("installed Rust panel has unsafe host paths")
		}
	}
	active, err := os.Stat("/proc/self/exe")
	installed, installErr := os.Lstat("/usr/local/bin/fluxo")
	if err != nil || installErr != nil || validateRootFile(installed) != nil || !os.SameFile(active, installed) {
		return errors.New("Rust changes require the running installed Fluxo executable")
	}
	const dbPath = "/var/lib/fluxo/fluxo.db"
	var seq int
	var schema, path string
	if err := database.DB.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &schema, &path); err != nil {
		return err
	}
	info, err := os.Lstat(dbPath)
	if err != nil || schema != "main" || path != dbPath || validateRootFile(info) != nil {
		return errors.New("Rust changes require the authoritative installed Fluxo database")
	}
	return database.VerifyOpenBaseFile(database.DB, dbPath)
}

func validateRootFile(info os.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || st.Nlink != 1 || !info.Mode().IsRegular() || laravelrust.UnsafeManagedMode(info.Mode()) {
		return errors.New("unsafe installed panel file")
	}
	return nil
}

func retryRecovery() {
	for delay := time.Second; delay <= 16*time.Second; delay *= 2 {
		time.Sleep(delay)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		err := Recover(ctx)
		cancel()
		if err == nil {
			return
		}
	}
}

func Recover(ctx context.Context) error {
	var pending bool
	if err := database.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rust_toolchain_operations WHERE status='running')").Scan(&pending); err != nil {
		return err
	}
	if !pending {
		return nil
	}
	if err := requireInstalledPanel(ctx); err != nil {
		return err
	}
	ctx = packages.RustPackageRecoveryContext(ctx)
	release, err := admitHost(ctx)
	if err != nil {
		return err
	}
	defer release()
	unlock, err := packages.GoBuild(ctx)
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
	rows, err := database.DB.QueryContext(ctx, "SELECT id FROM rust_toolchain_operations WHERE status='running'")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range ids {
		if err := recoverOperation(ctx, id, errors.New("Rust compiler operation was interrupted. Review and retry.")); err != nil {
			return err
		}
	}
	return nil
}

func recoverOperation(ctx context.Context, id string, failure error) error {
	op, err := GetOperation(id)
	if err != nil {
		return err
	}
	operationID, operationErr := uuid.Parse(id)
	if operationErr != nil || operationID.String() != id || !laravelrust.ValidVersion(op.Version) {
		return errors.New("invalid Rust recovery identity")
	}
	var identityJSON, manifest, phase, stageJSON string
	var expected laravelrust.Retirement
	var reviewed struct {
		Worker *packageReview `json:"package_worker"`
	}
	var stage laravelrust.Identity
	if err := database.DB.QueryRowContext(ctx, "SELECT reviewed_identity,manifest_sha256,phase,stage_identity FROM rust_toolchain_operations WHERE id=?", id).
		Scan(&identityJSON, &manifest, &phase, &stageJSON); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(identityJSON), &expected); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(identityJSON), &reviewed); err != nil {
		return err
	}
	matches := func() (bool, error) {
		identity, err := laravelrust.InstallationIdentity(ctx, op.Version)
		return identity == expected.Identity, err
	}
	switch op.Action {
	case "install":
		if reviewed.Worker != nil {
			if err := recoverPackageUnit(ctx, id, phase); err != nil {
				if errors.Is(err, errPackageOutcomeUncertain) {
					if authorityErr := requireInstalledPanel(ctx); authorityErr != nil {
						return errors.Join(err, authorityErr)
					}
					_, persistErr := database.DB.ExecContext(ctx, `UPDATE rust_toolchain_operations SET message=?
						WHERE id=? AND status='running' AND phase='package_setup' AND message!=?`, err.Error(), id, err.Error())
					return errors.Join(err, persistErr)
				}
				return err
			}
		} else if phase == "package_setup" {
			return errors.New("an older Rust package operation requires manual outcome review")
		}
		if stageJSON != "" {
			if err := json.Unmarshal([]byte(stageJSON), &stage); err != nil {
				return err
			}
		}
		if err := requireInstalledPanel(ctx); err != nil {
			return err
		}
		if err := laravelrust.CleanupStage(id, stage); err != nil {
			return err
		}
		published, err := laravelrust.PublishedStage(ctx, op.Version, manifest, stage)
		if err != nil {
			return err
		}
		if published {
			if err := requireInstalledPanel(ctx); err != nil {
				return err
			}
			if err := laravelrust.PreserveDefault(database.DB); err != nil {
				return err
			}
			failure = nil
		}
	case "set_default":
		version, err := laravelrust.DefaultVersion(database.DB)
		if err != nil {
			return err
		}
		match, err := matches()
		if err != nil {
			return err
		}
		if version == op.Version && match {
			failure = nil
		}
	case "select":
		version, err := laravelrust.SiteVersion(database.DB, op.SiteID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		match, err := matches()
		if err != nil {
			return err
		}
		if version == op.Version && match {
			failure = nil
		}
	case "remove":
		_, err := os.Lstat(filepath.Join(laravelrust.CompilerRoot, op.Version))
		if os.IsNotExist(err) {
			if err := finishRetirement(ctx, id, op.Version, expected, phase); err != nil {
				return err
			}
			failure = nil
		} else if err != nil {
			return err
		} else {
			_, retiredErr := os.Lstat(filepath.Join(laravelrust.CompilerRoot, ".removed-"+id))
			if phase == "retired" || !os.IsNotExist(retiredErr) {
				return errors.New("Rust retirement has conflicting live and retired paths")
			}
			if match, err := matches(); err != nil || !match {
				return errors.Join(errors.New("could not verify the live Rust tree before settling retirement"), err)
			}
		}
	}
	if err := requireInstalledPanel(ctx); err != nil {
		return err
	}
	return finish(id, failure)
}

func admitHost(ctx context.Context) (func(), error) {
	release, err := acquireHostLocks(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkHostMaintenance(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func acquireHostLocks(ctx context.Context) (func(), error) {
	lifecycle, err := packages.Lifecycle(ctx, false)
	if err != nil {
		return nil, err
	}
	pkg, err := packages.Acquire(ctx)
	if err != nil {
		lifecycle()
		return nil, err
	}
	return func() { pkg(); lifecycle() }, nil
}

func checkHostMaintenance() error {
	busy, err := database.PHPMaintenancePending()
	if err == nil && !busy {
		busy, err = database.NodeMaintenancePending()
	}

	if err == nil && !busy {
		busy, err = scheduler.UpgradeBusy()
	}
	if err != nil || busy {
		if err != nil {
			return err
		}
		return errors.New("installer or runtime maintenance is in progress")
	}
	return nil
}
