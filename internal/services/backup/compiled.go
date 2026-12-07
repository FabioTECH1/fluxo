package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A compiled site's backup keeps its source, persistent files and releases
// selected by current/Scheduler pointers. Rebuildable caches and unselected
// historical or unfinished releases are excluded without changing the source.
type compiledBackupPlan struct {
	directory string
	runtime   *os.File
	pointers  map[string]string
	releases  map[string]os.FileInfo
}

func planCompiledBackup(root *os.File, appType string) (*compiledBackupPlan, error) {
	var directory string
	switch appType {
	case "laravel-go":
		directory = ".fluxo-go"
	case "laravel-rust":
		directory = ".fluxo-rust"
	default:
		return nil, nil
	}
	plan := &compiledBackupPlan{directory: directory, pointers: make(map[string]string), releases: make(map[string]os.FileInfo)}
	runtime, err := openDirectoryBeneath(int(root.Fd()), directory)
	if errors.Is(err, os.ErrNotExist) {
		return plan, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect compiled app files for backup: %w", err)
	}
	plan.runtime = runtime
	for _, name := range []string{"current", "scheduler-current"} {
		target, err := readCompiledBackupPointer(runtime, name)
		if err != nil {
			plan.Close()
			return nil, err
		}
		plan.pointers[name] = target
		if target == "" {
			continue
		}
		release, err := openDirectoryBeneath(int(runtime.Fd()), target)
		if err != nil {
			plan.Close()
			return nil, fmt.Errorf("open selected compiled release for backup: %w", err)
		}
		info, inspectErr := release.Stat()
		closeErr := release.Close()
		if err := errors.Join(inspectErr, closeErr); err != nil {
			plan.Close()
			return nil, err
		}
		plan.releases[target] = info
	}
	return plan, nil
}

func readCompiledBackupPointer(runtime *os.File, name string) (string, error) {
	target, err := readlinkAt(int(runtime.Fd()), name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read compiled app %s for backup: %w", name, err)
	}
	parts := strings.Split(filepath.ToSlash(target), "/")
	if len(parts) != 2 || parts[0] != "releases" || parts[1] == "" || parts[1] == "." || parts[1] == ".." || filepath.Clean(target) != target {
		return "", errors.New("compiled app backup requires a selected release inside its managed directory")
	}
	return target, nil
}

func (p *compiledBackupPlan) Close() error {
	if p.runtime == nil {
		return nil
	}
	return p.runtime.Close()
}

func (p *compiledBackupPlan) Skip(relative string) bool {
	relative = filepath.ToSlash(relative)
	path, within := strings.CutPrefix(relative, p.directory+"/")
	if !within {
		return false
	}
	first, _, _ := strings.Cut(path, "/")
	if p.directory == ".fluxo-go" && first == "cache" || p.directory == ".fluxo-rust" && (first == "cargo" || first == "target") {
		return true
	}
	if strings.HasPrefix(path, "releases/") {
		release, _, _ := strings.Cut(strings.TrimPrefix(path, "releases/"), "/")
		_, keep := p.releases["releases/"+release]
		return !keep
	}
	return false
}

// Local SSR releases contain their own production Node dependencies. Those
// are runtime files, unlike the checkout's rebuildable node_modules directory.
func (p *compiledBackupPlan) KeepRuntimeDependency(relative string) bool {
	parts := strings.Split(filepath.ToSlash(relative), "/")
	if len(parts) < 4 || parts[0] != p.directory || parts[1] != "releases" || parts[3] != "node_modules" {
		return false
	}
	_, selected := p.releases["releases/"+parts[2]]
	return selected
}

func (p *compiledBackupPlan) Verify(root *os.File) error {
	current, err := openDirectoryBeneath(int(root.Fd()), p.directory)
	if p.runtime == nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil {
			current.Close()
		}
		return errors.New("compiled app files changed during backup; retry after deployment finishes")
	}
	if err != nil {
		return err
	}
	defer current.Close()
	before, err := p.runtime.Stat()
	if err != nil {
		return err
	}
	after, err := current.Stat()
	if err != nil || !os.SameFile(before, after) {
		return errors.New("compiled app directory changed during backup")
	}
	for name, expected := range p.pointers {
		target, err := readCompiledBackupPointer(current, name)
		if err != nil || target != expected {
			return errors.New("compiled app release changed during backup; retry after deployment finishes")
		}
	}
	for name, expected := range p.releases {
		release, err := openDirectoryBeneath(int(current.Fd()), name)
		if err != nil {
			return err
		}
		actual, err := release.Stat()
		closeErr := release.Close()
		if err != nil || closeErr != nil || !os.SameFile(expected, actual) {
			return errors.New("selected compiled release changed during backup")
		}
	}
	return nil
}
