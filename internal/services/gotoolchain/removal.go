package gotoolchain

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// Removal binds the verified receipt and directory identity to one review. A
// committed cleanup can resume even if some of the quarantined files are gone.
type Removal struct {
	Installed Installed `json:"installed"`
	Device    uint64    `json:"device"`
	Inode     uint64    `json:"inode"`
}

const removalPrefix = ".remove-"

func InspectRemoval(version string) (Removal, error) {
	if !CompatibleVersion(version) {
		return Removal{}, errors.New("only verified Fluxo-managed Go versions can be removed")
	}
	dir := filepath.Join(Root, version)
	record, err := readInstalledAt(dir, version)
	if err != nil {
		return Removal{}, fmt.Errorf("cannot remove Go %s: %w", strings.TrimPrefix(version, "go"), err)
	}
	stat, err := removalDirectory(dir)
	if err != nil {
		return Removal{}, err
	}
	return Removal{Installed: record, Device: uint64(stat.Dev), Inode: stat.Ino}, nil
}

// Refuse mount points, including bind mounts nested in a toolchain tree.
// RemoveAll unlinks symlinks without traversing them.
func removalDirectory(dir string) (*syscall.Stat_t, error) {
	if !Protected(dir, true) {
		return nil, errors.New("managed Go compiler directory ownership needs attention")
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(mounts), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && (fields[4] == dir || strings.HasPrefix(fields[4], dir+"/")) {
			return nil, errors.New("cannot remove a Go compiler directory that contains a mount")
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	return info.Sys().(*syscall.Stat_t), nil
}

func removalPath(id string, r Removal) (string, error) {
	if !CompatibleVersion(r.Installed.Release.Version) || uuid.Validate(id) != nil || len(id) != 36 ||
		r.Inode == 0 {
		return "", errors.New("invalid managed Go removal identity")
	}
	return filepath.Join(Root, removalPrefix+r.Installed.Release.Version+"-"+id), nil
}

type PendingRemoval struct {
	Version string
	ID      string
}

func PendingRemovals() ([]PendingRemoval, error) {
	entries, err := os.ReadDir(Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !Protected(Root, true) {
		return nil, errors.New("managed Go directory requires review")
	}
	var pending []PendingRemoval
	for _, entry := range entries {
		remainder, ok := strings.CutPrefix(entry.Name(), removalPrefix)
		version, id, split := strings.Cut(remainder, "-")
		if ok && split && CompatibleVersion(version) && len(id) == 36 && uuid.Validate(id) == nil {
			pending = append(pending, PendingRemoval{Version: version, ID: id})
		}
	}
	return pending, nil
}

func MoveForRemoval(id string, expected Removal) error {
	hidden, err := removalPath(id, expected)
	if err != nil {
		return err
	}
	version := expected.Installed.Release.Version
	actual, err := InspectRemoval(version)
	if err != nil {
		return err
	}
	if actual != expected {
		return errors.New("managed Go compiler changed since review")
	}
	if err := renameRemoval(filepath.Join(Root, version), hidden); err != nil {
		return err
	}
	// Confirm the moved object is the reviewed directory before committing.
	return verifyRetainedRemoval(hidden, expected)
}

func FinishRemoval(id string, expected Removal, committed bool) error {
	hidden, err := removalPath(id, expected)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(hidden); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := verifyRetainedRemoval(hidden, expected); err != nil {
		return err
	}
	if committed {
		if err := os.RemoveAll(hidden); err != nil {
			return err
		}
		return syncToolchainRoot()
	}
	version := expected.Installed.Release.Version
	installed, err := readInstalledAt(hidden, version)
	if err != nil {
		return err
	}
	if installed != expected.Installed {
		return errors.New("retained Go compiler receipt changed")
	}
	return renameRemoval(hidden, filepath.Join(Root, version))
}

func verifyRetainedRemoval(dir string, expected Removal) error {
	stat, err := removalDirectory(dir)
	if err != nil {
		return err
	}
	if uint64(stat.Dev) != expected.Device || stat.Ino != expected.Inode {
		return errors.New("retained Go compiler directory identity changed")
	}
	return nil
}

func renameRemoval(from, to string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return syncToolchainRoot()
}

func syncToolchainRoot() error {
	dir, err := os.Open(Root)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
