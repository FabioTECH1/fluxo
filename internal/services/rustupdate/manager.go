package rustupdate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/services/siteexecution"
	"github.com/google/uuid"
	"golang.org/x/mod/semver"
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
	Previous     string    `json:"previous_version,omitempty"`
	Expires      time.Time `json:"expires_at"`
	distribution laravelrust.Distribution
	identity     laravelrust.Identity
}

type Operation struct {
	ID string `json:"id"`
	Request
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type Manager struct {
	mu        sync.Mutex
	plans     map[string]Plan
	latest    string
	catalog   []string
	checkedAt time.Time
}

func NewManager() *Manager { return &Manager{plans: make(map[string]Plan)} }

func (m *Manager) Status(ctx context.Context) (Status, error) {
	status := Status{CPUs: laravelrust.EffectiveCPUs(), Installed: []Compiler{}, Catalog: []string{}}
	m.mu.Lock()
	if !m.checkedAt.IsZero() {
		checked := m.checkedAt
		status.Latest, status.CheckedAt, status.Catalog = m.latest, &checked, slices.Clone(m.catalog)
	}
	m.mu.Unlock()
	var id string
	err := database.DB.QueryRow("SELECT id FROM rust_toolchain_operations ORDER BY rowid DESC LIMIT 1").Scan(&id)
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
	entries, err := os.ReadDir(laravelrust.CompilerRoot)
	if err != nil {
		return status, err
	}
	for _, entry := range entries {
		version := entry.Name()
		if !laravelrust.ValidVersion(version) {
			continue
		}
		inUse, err := laravelrust.Referenced(database.DB, version)
		if err != nil {
			return status, err
		}
		ready := laravelrust.Ready(ctx, version) == nil
		compiler := Compiler{Version: version, Default: version == status.Default, Ready: ready, InUse: inUse}
		if receipt, err := laravelrust.Installation(version); err == nil {
			compiler.CargoVersion, compiler.Target = receipt.CargoVersion, receipt.Target
		}
		status.Ready = status.Ready || (ready && status.BuildToolsError == "")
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
	for range channels {
		candidate := <-results
		if candidate.err == nil && !slices.Contains(catalog, candidate.version) {
			catalog = append(catalog, candidate.version)
		}
	}
	slices.SortFunc(catalog, func(a, b string) int { return semver.Compare("v"+b, "v"+a) })
	m.mu.Lock()
	if m.latest != "" && semver.Compare("v"+distribution.Version, "v"+m.latest) < 0 {
		m.mu.Unlock()
		return Status{}, errors.New("Rust server returned an older stable release")
	}
	m.latest, m.checkedAt, m.catalog = distribution.Version, time.Now().UTC(), catalog
	// Release the lock before reading the shared status.
	m.mu.Unlock()
	return m.Status(ctx)
}

func prepare(ctx context.Context, req Request) (string, error) {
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
		var appType, deletion string
		if err := db.QueryRow("SELECT app_type, COALESCE(deletion_status,'') FROM sites WHERE id=?", req.SiteID).Scan(&appType, &deletion); err != nil || appType != laravelrust.AppType || deletion != "" {
			return "", errors.New("site is unavailable for Rust compiler selection")
		}
		if err := laravelrust.Ready(ctx, req.Version); err != nil {
			return "", errors.New("select a ready managed Rust compiler")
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
	previous, err := prepare(ctx, req)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{ID: uuid.NewString(), Request: req, Previous: previous, Expires: time.Now().UTC().Add(5 * time.Minute)}
	if req.Action == "install" {
		plan.distribution, err = laravelrust.SignedManifest(ctx, req.Version)
	} else {
		plan.identity, err = laravelrust.InstallationIdentity(req.Version)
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

func GetOperation(id string) (Operation, error) {
	op := Operation{ID: id}
	err := database.DB.QueryRow("SELECT action,version,site_id,status,message FROM rust_toolchain_operations WHERE id=?", id).
		Scan(&op.Action, &op.Version, &op.SiteID, &op.Status, &op.Message)
	return op, err
}

func (m *Manager) Apply(ctx context.Context, planID, requestID string) (Operation, error) {
	if uuid.Validate(planID) != nil || uuid.Validate(requestID) != nil {
		return Operation{}, errors.New("invalid Rust compiler review or request ID")
	}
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
	var running bool
	err = database.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM rust_toolchain_operations WHERE status='running')").Scan(&running)
	if err != nil || running {
		if err == nil {
			err = errors.New("a Rust compiler change is still running or awaiting recovery")
		}
		return fail(err)
	}
	if previous, err := prepare(ctx, plan.Request); err != nil {
		return fail(err)
	} else if previous != plan.Previous {
		return fail(errors.New("Rust compiler state changed after review; review the operation again"))
	}
	if plan.Action != "install" {
		identity, err := laravelrust.InstallationIdentity(plan.Version)
		if err != nil || identity != plan.identity {
			return fail(errors.New("managed Rust compiler identity changed after review"))
		}
	}
	op := Operation{ID: requestID, Request: plan.Request, Status: "running"}
	identity, err := json.Marshal(plan.identity)
	if err != nil {
		return fail(err)
	}
	if _, err := database.DB.Exec(`INSERT INTO rust_toolchain_operations(id,plan_id,action,version,site_id,status,reviewed_identity,manifest_sha256)
		VALUES(?,?,?,?,?,?,?,?)`, op.ID, plan.ID, op.Action, op.Version, op.SiteID, op.Status, string(identity), plan.distribution.ManifestSHA256); err != nil {
		return fail(err)
	}
	delete(m.plans, plan.ID)
	go func() {
		defer releaseSite()
		defer releaseHost()
		defer unlock()
		runCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		finish(op.ID, applyPlan(runCtx, plan, op.ID))
	}()
	return op, nil
}

func applyPlan(ctx context.Context, plan Plan, operation string) error {
	db := database.DB
	switch plan.Action {
	case "set_default":
		_, err := db.Exec("INSERT INTO rust_toolchain_default(singleton,version) VALUES(1,?) ON CONFLICT(singleton) DO UPDATE SET version=excluded.version", plan.Version)
		return err
	case "select":
		_, err := db.Exec("INSERT INTO rust_site_compilers(site_id,version) VALUES(?,?) ON CONFLICT(site_id) DO UPDATE SET version=excluded.version", plan.SiteID, plan.Version)
		return err
	case "install":
		return laravelrust.InstallDistribution(ctx, plan.distribution)
	case "remove":
		from := filepath.Join(laravelrust.CompilerRoot, plan.Version)
		retired := filepath.Join(laravelrust.CompilerRoot, ".removed-"+operation)
		if err := os.Rename(from, retired); err != nil {
			return err
		}
		if err := laravelrust.SyncDirectory(laravelrust.CompilerRoot); err != nil {
			return err
		}
		return os.RemoveAll(retired)
	}
	return errors.New("unknown Rust compiler operation")
}

func finish(id string, err error) {
	status, message := "completed", ""
	if err != nil {
		status, message = "failed", err.Error()
	}
	if _, err := database.DB.Exec("UPDATE rust_toolchain_operations SET status=?,message=? WHERE id=?", status, message, id); err != nil {
		log.Printf("Could not record Rust compiler operation %s: %v", id, err)
	}
}

// Recover runs before serving requests. A publication is either visible under
// its final name or remains in privately staged storage. SQL updates are atomic.
func Recover(ctx context.Context) error {
	var pending bool
	if err := database.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rust_toolchain_operations WHERE status='running')").Scan(&pending); err != nil {
		return err
	}
	if !pending {
		if _, err := os.Lstat(laravelrust.CompilerRoot); os.IsNotExist(err) {
			return nil
		}
	}

	releaseHost, err := admitHost(ctx)
	if err != nil {
		return err
	}
	defer releaseHost()
	acquire, err := packages.GoBuild(ctx)
	if err != nil {
		return err
	}
	defer acquire()
	if err := packages.GoBuildIdle(); err != nil {
		return err
	}
	rows, err := database.DB.Query("SELECT id FROM rust_toolchain_operations WHERE status='running'")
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
		op, err := GetOperation(id)
		if err != nil {
			return err
		}
		var identityJSON, manifestSHA string
		var expected laravelrust.Identity
		if err := database.DB.QueryRowContext(ctx, "SELECT reviewed_identity,manifest_sha256 FROM rust_toolchain_operations WHERE id=?", id).Scan(&identityJSON, &manifestSHA); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(identityJSON), &expected); err != nil {
			return err
		}
		matches := func() bool {
			identity, err := laravelrust.InstallationIdentity(op.Version)
			return err == nil && identity == expected
		}
		recovery := errors.New("Rust compiler operation was interrupted; review and retry")
		switch op.Action {
		case "install":
			if receipt, err := laravelrust.Installation(op.Version); err == nil && receipt.ManifestSHA256 == manifestSHA && laravelrust.Ready(ctx, op.Version) == nil {
				recovery = nil
			}
		case "set_default":
			if version, err := laravelrust.DefaultVersion(database.DB); err == nil && version == op.Version && matches() {
				recovery = nil
			}
		case "select":
			if version, err := laravelrust.SiteVersion(database.DB, op.SiteID); err == nil && version == op.Version && matches() {
				recovery = nil
			}
		case "remove":
			if _, err := os.Lstat(filepath.Join(laravelrust.CompilerRoot, op.Version)); laravelrust.ValidVersion(op.Version) && uuid.Validate(id) == nil && os.IsNotExist(err) {
				retired := filepath.Join(laravelrust.CompilerRoot, ".removed-"+id)
				if laravelrust.SafeDirectory(laravelrust.CompilerRoot) == nil {
					if _, err := os.Lstat(retired); os.IsNotExist(err) {
						recovery = nil
					} else if identity, err := laravelrust.RetiredIdentity(id); err == nil && identity == expected {
						recovery = os.RemoveAll(retired)
					}
				}
			}
		}
		finish(id, recovery)
	}
	if err := laravelrust.SafeDirectory(laravelrust.CompilerRoot); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	list, err := os.ReadDir(laravelrust.CompilerRoot)
	if err != nil {
		return err
	}
	for _, entry := range list {
		if strings.HasPrefix(entry.Name(), ".install-") {
			if err := os.RemoveAll(filepath.Join(laravelrust.CompilerRoot, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func admitHost(ctx context.Context) (func(), error) {
	lifecycle, err := packages.Lifecycle(ctx, false)
	if err != nil {
		return nil, err
	}
	pkg, err := packages.Acquire(ctx)
	if err != nil {
		lifecycle()
		return nil, err
	}
	release := func() { pkg(); lifecycle() }
	busy, err := database.PHPMaintenancePending()
	if err == nil && !busy {
		busy, err = database.NodeMaintenancePending()
	}

	if err == nil && !busy {
		busy, err = scheduler.UpgradeBusy()
	}
	if err != nil || busy {
		release()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("installer or runtime maintenance is in progress")
	}
	return release, nil
}
