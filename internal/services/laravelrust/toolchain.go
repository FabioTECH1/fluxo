package laravelrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fluxo/internal/safeinput"
	"fluxo/internal/services/packages"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

func DefaultVersion(db *sql.DB) (string, error) {
	return defaultVersion(db, bootstrapVersion, soleReadyVersion)
}

func defaultVersion(db *sql.DB, bootstrap, soleReady func() (string, error)) (string, error) {
	var version string
	err := db.QueryRow("SELECT version FROM rust_toolchain_default WHERE singleton=1").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		version, err = bootstrap()
		if err != nil || version != "" {
			return version, err
		}
		// Older Runtime installs did not record a default. Resolve the sole
		// ready installation without guessing between multiple versions.
		return soleReady()
	}
	return version, err
}

func soleReadyVersion() (string, error) {
	if err := SafeDirectory(CompilerRoot); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return soleReadyVersionAt(CompilerRoot, func(version string) bool {
		receipt, err := Installation(version)
		return err == nil && QuickReady(version, receipt)
	})
}

func soleReadyVersionAt(directory string, ready func(string) bool) (string, error) {
	root, err := os.Open(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	entries, err := root.ReadDir(513)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if len(entries) > 512 {
		return "", errors.New("managed Rust directory contains too many entries")
	}
	var version string
	for _, entry := range entries {
		if !ValidVersion(entry.Name()) {
			continue
		}
		if version != "" {
			return "", nil
		}
		version = entry.Name()
	}
	if version != "" && ready(version) {
		return version, nil
	}
	return "", nil
}

// PreserveDefault records an implicit first-install default without replacing
// an explicit choice. Call under the shared compiler mutation lock before
// adding another version, after publication, and when recovering publication.
func PreserveDefault(db *sql.DB) error {
	version, err := DefaultVersion(db)
	if err != nil || version == "" {
		return err
	}
	return preserveDefault(db, version)
}

func preserveDefault(db *sql.DB, version string) error {
	_, err := db.Exec("INSERT INTO rust_toolchain_default(singleton,version) VALUES(1,?) ON CONFLICT(singleton) DO NOTHING", version)
	return err
}

func VerifyBootstrap(ctx context.Context, version string) error {
	selected, err := bootstrapVersion()
	if err != nil || selected != version {
		return errors.Join(errors.New("fresh activation recovery requires its previously verified Rust compiler"), err)
	}
	return Ready(ctx, version)
}

func Referenced(db *sql.DB, version string) (bool, error) {
	bootstrap, err := bootstrapVersion()
	if err != nil {
		return false, err
	}
	if bootstrap == version {
		return true, nil
	}
	selected, err := DefaultVersion(db)
	if err != nil || selected == version {
		return selected == version, err
	}
	var used bool
	err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM rust_toolchain_default WHERE singleton=1 AND version=?)
		OR EXISTS(SELECT 1 FROM rust_site_compilers p JOIN sites s ON s.id=p.site_id
		WHERE p.version=? OR p.previous_version=?)
		OR EXISTS(SELECT 1 FROM rust_deployment_compilers p JOIN deployments d ON d.id=p.deployment_id
		WHERE p.version=? AND d.status IN ('running','success'))`, version, version, version, version).Scan(&used)
	if err != nil || used {
		return used, err
	}
	return releaseReferences(db, version)
}

// StatusReferences collects the live references once per poll. Only the
// currently selected pointers can keep a failed deployment's compiler in use.
func StatusReferences(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	bootstrap, err := bootstrapVersion()
	if err != nil {
		return nil, err
	}
	refs, err := statusReferences(ctx, db, bootstrap)
	if err != nil {
		return nil, err
	}
	selected, err := DefaultVersion(db)
	if selected != "" {
		refs[selected] = true
	}
	return refs, err
}

func statusReferences(ctx context.Context, db *sql.DB, bootstrap string) (map[string]bool, error) {
	refs := make(map[string]bool)
	if bootstrap != "" {
		refs[bootstrap] = true
	}
	rows, err := db.QueryContext(ctx, statusReferenceSQL)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			rows.Close()
			return nil, err
		}
		refs[version] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(refs) > 4096 {
		return nil, errors.New("Rust compiler reference inventory exceeds its status limit")
	}
	return activeFailedReferences(ctx, db, refs)
}

const statusReferenceSQL = `SELECT version FROM rust_site_compilers
	UNION SELECT previous_version FROM rust_site_compilers WHERE previous_version!=''
	UNION SELECT p.version FROM deployments AS d INDEXED BY idx_rust_retained_deployments
	CROSS JOIN rust_deployment_compilers p ON p.deployment_id=d.id
	WHERE d.status IN ('success','running')
	LIMIT 4097`

func activeFailedReferences(ctx context.Context, db *sql.DB, refs map[string]bool) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,path FROM sites WHERE app_type=? LIMIT 4097", AppType)
	if err != nil {
		return nil, err
	}
	type sitePath struct {
		id   int
		path string
	}
	var sites []sitePath
	for rows.Next() {
		var item sitePath
		if err := rows.Scan(&item.id, &item.path); err != nil {
			rows.Close()
			return nil, err
		}
		sites = append(sites, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(sites) > 4096 {
		return nil, errors.New("Rust site inventory exceeds its status limit")
	}
	for _, item := range sites {
		path, err := safeinput.NormalizeManagedSitePath(item.path)
		if err != nil {
			return nil, err
		}
		for _, pointer := range []string{"current", "scheduler-current"} {
			target, err := os.Readlink(filepath.Join(path, ReleaseDirectory, pointer))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			release, ok := strings.CutPrefix(target, "releases/")
			if !ok || !releaseID.MatchString(release) {
				return nil, errors.New("cannot verify retained Rust release reference")
			}
			_, id, _ := strings.Cut(release, "-")
			var version string
			err = db.QueryRowContext(ctx, `SELECT p.version FROM rust_deployment_compilers p JOIN deployments d ON d.id=p.deployment_id
				WHERE d.site_id=? AND d.status='failed' AND d.id=?`, item.id, id).Scan(&version)
			if err == nil {
				refs[version] = true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}
	return refs, nil
}

func RollbackVersion(db *sql.DB, siteID int, deployID int64, commit string) (string, error) {
	var version string
	err := db.QueryRow(`SELECT r.version FROM rust_rollback_targets t
		JOIN deployments d ON d.id=t.target_id JOIN rust_deployment_compilers r ON r.deployment_id=d.id
		WHERE t.deployment_id=? AND d.site_id=? AND d.commit_hash=? AND d.status='success'`, deployID, siteID, commit).Scan(&version)
	return version, err
}

func Installation(version string) (Distribution, error) {
	if !ValidVersion(version) {
		return Distribution{}, errors.New("invalid Rust compiler version")
	}
	directory := filepath.Join(CompilerRoot, version)
	if err := safeCompilerTree(directory); err != nil {
		return Distribution{}, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Distribution{}, err
	}
	defer root.Close()
	info, err := root.Lstat("fluxo-release.json")
	if err != nil {
		return Distribution{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || UnsafeManagedMode(info.Mode()) || info.Mode().Perm() != 0644 || stat.Nlink != 1 {
		return Distribution{}, errors.New("unsafe Rust release receipt")
	}
	data, err := readCompilerReceipt(root, info)
	if err != nil {
		return Distribution{}, err
	}
	var receipt Distribution
	if json.Unmarshal(data, &receipt) != nil || receipt.Version != version {
		return Distribution{}, errors.New("invalid Rust release receipt")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(append(canonical, '\n'), data) {
		return Distribution{}, errors.New("Rust release receipt is not canonical")
	}
	if err := checkReceipt(receipt); err != nil {
		return Distribution{}, err
	}
	return receipt, nil
}

func readCompilerReceipt(root *os.Root, expected os.FileInfo) ([]byte, error) {
	file, err := root.OpenFile("fluxo-release.json", os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || !singleRegular(info) || UnsafeManagedMode(info.Mode()) ||
		info.Mode().Perm() != 0644 || !os.SameFile(info, expected) {
		return nil, errors.New("unsafe or replaced Rust release receipt")
	}
	if err := rejectFileCapabilities(file, unix.Fgetxattr); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxReceipt+1))
	if err != nil || len(data) > maxReceipt {
		return nil, errors.Join(errors.New("could not read bounded Rust receipt"), err)
	}
	check, err := file.Stat()
	if err != nil || !sameFileState(info, check) || int64(len(data)) != info.Size() {
		return nil, errors.New("Rust release receipt changed while inspected")
	}
	return data, nil
}

func Ready(ctx context.Context, version string) error {
	receipt, err := Installation(version)
	if err != nil {
		return err
	}
	if err := verifiedPayload(ctx, filepath.Join(CompilerRoot, version), receipt); err != nil {
		return err
	}
	return inspectCompiler(ctx, filepath.Join(CompilerRoot, version), version, receipt.Target)
}

func CompilerBin(version string) string { return filepath.Join(CompilerRoot, version, "bin") }

func SiteVersion(db *sql.DB, siteID int) (string, error) {
	var version string
	err := db.QueryRow("SELECT version FROM rust_site_compilers WHERE site_id=?", siteID).Scan(&version)
	return version, err
}

// PinNewSite occurs before provisioning. It shares the build and compiler
// mutation lock so a concurrent default change cannot leave this site unpinned.
func PinNewSite(ctx context.Context, db *sql.DB, siteID int, selected string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	unlock, err := packages.GoBuild(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if selected == "" {
		selected, err = DefaultVersion(db)
		if err != nil {
			return err
		}
	}
	if err := NativeLinkerReady(ctx); err != nil {
		return err
	}
	if err := Ready(ctx, selected); err != nil {
		return errors.New("Install and select a ready compiler in Runtime > Rust")
	}
	_, err = db.Exec("INSERT INTO rust_site_compilers(site_id,version) VALUES(?,?)", siteID, selected)
	return err
}

func RecordDeployment(db *sql.DB, deploymentID int64, version, sha256, framework string) error {
	_, err := db.Exec("INSERT INTO rust_deployment_compilers(deployment_id,version,artifact_sha256,framework_version) VALUES(?,?,?,?)", deploymentID, version, sha256, framework)
	return err
}

func logicalCPUs() int {
	var cpus unix.CPUSet
	if err := unix.SchedGetaffinity(0, &cpus); err == nil && cpus.Count() > 0 {
		return cpus.Count()
	}
	return runtime.NumCPU()
}

func cpuQuota() int {
	data, err := os.ReadFile("/sys/fs/cgroup/cpu.max")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 {
		return 0
	}
	quota, qerr := strconv.Atoi(fields[0])
	period, perr := strconv.Atoi(fields[1])
	if qerr != nil || perr != nil || quota <= 0 || period <= 0 {
		return 0
	}
	return (quota + period - 1) / period
}

func EffectiveCPUs() int {
	count := logicalCPUs()
	if quota := cpuQuota(); quota > 0 {
		count = min(quota, count)
	}
	return count
}

func ToolchainConflict(version string) error {
	return fmt.Errorf("Rust %s is unavailable; choose a ready compiler in site settings", version)
}

func bootstrapVersion() (string, error) {
	for _, directory := range []string{"/opt", "/opt/fluxo", CompilerRoot} {
		if err := SafeDirectory(directory); err != nil {
			if os.IsNotExist(err) {
				return "", nil
			}
			return "", err
		}
	}
	root, err := os.OpenRoot(CompilerRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(".bootstrap-version")
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || UnsafeManagedMode(info.Mode()) || stat.Uid != 0 {
		return "", errors.New("unsafe Rust bootstrap selection")
	}
	data, err := readRegular(root, ".bootstrap-version", 32)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(data))
	if !ValidVersion(v) {
		return "", errors.New("invalid Rust bootstrap selection")
	}
	return v, nil
}

func SelectBootstrap(version string, verify func() error) error {
	if _, err := Installation(version); err != nil {
		return err
	}
	if defaultVersion, err := bootstrapVersion(); err != nil {
		return err
	} else if defaultVersion == version {
		if err := verify(); err != nil {
			return err
		}
		return SyncDirectory(CompilerRoot)
	} else if defaultVersion != "" {
		return errors.New("an existing Rust bootstrap selection must be kept")
	}
	file, err := os.CreateTemp(CompilerRoot, ".install-bootstrap-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = fmt.Fprintln(file, version)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := verify(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(CompilerRoot, ".bootstrap-version")); err != nil {
		return err
	}
	return SyncDirectory(CompilerRoot)
}

type Identity struct {
	Device, Inode, ReceiptInode uint64
	ReceiptSHA256               [32]byte
}

func verifiedPayload(ctx context.Context, directory string, receipt Distribution) error {
	if err := safeCompilerTree(directory); err != nil {
		return err
	}
	files, err := managedPayload(ctx, directory, 0, false)
	if err != nil {
		return err
	}
	if !slices.Equal(files, receipt.Payload) {
		return errors.New("managed Rust payload differs from its verified receipt")
	}
	return nil
}

func InstallationIdentity(ctx context.Context, version string) (Identity, error) {
	receipt, err := Installation(version)
	if err != nil {
		return Identity{}, err
	}
	dir := filepath.Join(CompilerRoot, version)
	if err := verifiedPayload(ctx, dir, receipt); err != nil {
		return Identity{}, err
	}
	return managedReceiptIdentity(dir)
}

func QuickReady(version string, receipt Distribution) bool {
	root, err := openDirectory(filepath.Join(CompilerRoot, version))
	if err != nil {
		return false
	}
	defer root.Close()
	for _, file := range receipt.Payload {
		if !strings.HasPrefix(file.Path, "bin/") && !strings.HasPrefix(file.Path, "libexec/") &&
			!strings.HasPrefix(file.Path, "lib/librustc_driver-") && !strings.HasPrefix(file.Path, "lib/libLLVM") &&
			!strings.Contains(file.Path, "/libcore-") && !strings.Contains(file.Path, "/libstd-") &&
			!strings.Contains(file.Path, "/liballoc-") && !strings.Contains(file.Path, "/libcompiler_builtins-") && !strings.Contains(file.Path, "/libpanic_unwind-") {
			continue
		}
		handle, err := confinedOpen(root, file.Path, unix.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return false
		}
		info, err := handle.Stat()
		capErr := rejectFileCapabilities(handle, unix.Fgetxattr)
		handle.Close()
		if err != nil || capErr != nil || !info.Mode().IsRegular() || info.Size() != file.Size || UnsafeManagedMode(info.Mode()) || uint32(info.Mode().Perm()) != file.Mode {
			return false
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || st.Nlink != 1 {
			return false
		}
	}
	return true
}

func RetiredIdentity(operation string) (Identity, error) {
	if uuid.Validate(operation) != nil {
		return Identity{}, errors.New("invalid Rust retirement identity")
	}
	return managedReceiptIdentity(filepath.Join(CompilerRoot, ".removed-"+operation))
}

func managedReceiptIdentity(directory string) (Identity, error) {
	identity, err := directoryIdentity(directory)
	if err != nil {
		return Identity{}, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Identity{}, err
	}
	defer root.Close()
	info, err := root.Lstat("fluxo-release.json")
	if err != nil {
		return Identity{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || st.Nlink != 1 || UnsafeManagedMode(info.Mode()) || info.Mode().Perm() != 0644 {
		return Identity{}, errors.New("unsafe Rust receipt identity")
	}
	receipt, err := readCompilerReceipt(root, info)
	if err != nil {
		return Identity{}, err
	}
	identity.ReceiptInode = st.Ino
	identity.ReceiptSHA256 = sha256.Sum256(receipt)
	return identity, nil
}

// releaseReferences keeps failed history from pinning a version unless an
// activation/recovery interruption actually left that artifact selected.
func releaseReferences(db *sql.DB, version string) (bool, error) {
	rows, err := db.Query(`SELECT d.id,s.path FROM rust_deployment_compilers p JOIN deployments d ON d.id=p.deployment_id
		JOIN sites s ON s.id=d.site_id WHERE p.version=? AND d.status='failed'`, version)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return false, err
		}
		path, err = safeinput.NormalizeManagedSitePath(path)
		if err != nil {
			return false, err
		}
		for _, pointer := range []string{"current", "scheduler-current"} {
			target, err := os.Readlink(filepath.Join(path, ReleaseDirectory, pointer))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return false, err
			}
			release, ok := strings.CutPrefix(target, "releases/")
			if !ok || !releaseID.MatchString(release) {
				return false, errors.New("cannot verify retained Rust release reference")
			}
			if strings.HasSuffix(release, "-"+strconv.FormatInt(id, 10)) {
				return true, nil
			}
		}
	}
	return false, rows.Err()
}
