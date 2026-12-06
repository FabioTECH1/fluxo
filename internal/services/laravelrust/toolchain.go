package laravelrust

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fluxo/internal/services/packages"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

func DefaultVersion(db *sql.DB) (string, error) {
	var version string
	err := db.QueryRow("SELECT version FROM rust_toolchain_default WHERE singleton=1").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return bootstrapVersion()
	}
	return version, err
}

func Referenced(db *sql.DB, version string) (bool, error) {
	var used bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM rust_site_compilers p JOIN sites s ON s.id=p.site_id WHERE p.version=?)
		OR EXISTS(SELECT 1 FROM rust_deployment_compilers p JOIN deployments d ON d.id=p.deployment_id WHERE p.version=?)`, version, version).Scan(&used)
	return used, err
}

func Installation(version string) (Distribution, error) {
	if !ValidVersion(version) {
		return Distribution{}, errors.New("invalid Rust compiler version")
	}
	directory := filepath.Join(CompilerRoot, version)
	for _, p := range []string{"/opt", "/opt/fluxo", CompilerRoot, directory, filepath.Join(directory, "bin"), filepath.Join(directory, "lib")} {
		if err := SafeDirectory(p); err != nil {
			return Distribution{}, err
		}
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
	if !ok || stat.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return Distribution{}, errors.New("unsafe Rust release receipt")
	}
	data, err := readRegular(root, "fluxo-release.json", 16<<10)
	if err != nil {
		return Distribution{}, err
	}
	target, _, err := HostTarget()
	var receipt Distribution
	if err != nil || json.Unmarshal(data, &receipt) != nil || receipt.Version != version || receipt.Target != target ||
		len(receipt.ManifestSHA256) != 64 || len(receipt.Components) != 3 {
		return Distribution{}, errors.New("invalid Rust release receipt")
	}
	return receipt, nil
}

func Ready(ctx context.Context, version string) error {
	receipt, err := Installation(version)
	if err != nil {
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
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || stat.Uid != 0 {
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

func SelectBootstrap(version string) error {
	if _, err := Installation(version); err != nil {
		return err
	}
	if defaultVersion, err := bootstrapVersion(); err != nil {
		return err
	} else if defaultVersion == version {
		return nil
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
	if err := os.Rename(file.Name(), filepath.Join(CompilerRoot, ".bootstrap-version")); err != nil {
		return err
	}
	return SyncDirectory(CompilerRoot)
}

type Identity struct {
	Device, Inode uint64
	ReceiptSHA256 [32]byte
}

func InstallationIdentity(version string) (Identity, error) {
	if _, err := Installation(version); err != nil {
		return Identity{}, err
	}
	return managedReceiptIdentity(filepath.Join(CompilerRoot, version))
}

// RetiredIdentity checks the inode and receipt behind a known operation's
// private retirement path without executing a compiler from it.
func RetiredIdentity(operation string) (Identity, error) {
	if uuid.Validate(operation) != nil {
		return Identity{}, errors.New("invalid Rust retirement identity")
	}
	return managedReceiptIdentity(filepath.Join(CompilerRoot, ".removed-"+operation))
}

func managedReceiptIdentity(directory string) (Identity, error) {
	if err := SafeDirectory(directory); err != nil {
		return Identity{}, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Identity{}, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return Identity{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Identity{}, errors.New("could not read managed compiler identity")
	}
	receipt, err := readRegular(root, "fluxo-release.json", 16<<10)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Device: uint64(stat.Dev), Inode: stat.Ino, ReceiptSHA256: sha256.Sum256(receipt)}, nil
}
