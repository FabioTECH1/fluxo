package laravelrust

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// confinedOpen forbids symlinks in every component, not only the final name.
func confinedOpen(root *os.File, name string, flags, mode int) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return nil, errors.New("invalid Rust runtime asset path")
	}
	fd, err := unix.Openat2(int(root.Fd()), name, &unix.OpenHow{
		Flags: uint64(flags | unix.O_CLOEXEC | unix.O_NOFOLLOW), Mode: uint64(mode),
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func openDirectory(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func assetDestination(root *os.File, path string) (*os.File, error) {
	parent, err := confinedOpen(root, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	for _, element := range strings.Split(path, "/") {
		err = unix.Mkdirat(int(parent.Fd()), element, 0755)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			parent.Close()
			return nil, err
		}
		child, err := confinedOpen(parent, element, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = child
	}
	return parent, nil
}

func copyAssetTree(source, destination *os.File) error {
	for {
		entries, err := source.ReadDir(64)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyAsset(source, destination, entry); err != nil {
				return fmt.Errorf("copy asset %s: %w", entry.Name(), err)
			}
		}
	}
}

func copyAsset(source, destination *os.File, entry os.DirEntry) error {
	name := entry.Name()
	if entry.Type()&os.ModeSymlink != 0 {
		return errors.New("runtime assets may not contain symlinks")
	}
	if entry.IsDir() {
		child, err := confinedOpen(source, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		defer child.Close()
		target, err := assetDestination(destination, name)
		if err != nil {
			return err
		}
		defer target.Close()
		return copyAssetTree(child, target)
	}
	input, err := confinedOpen(source, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !singleRegular(info) {
		return errors.New("runtime assets must be regular files")
	}
	var existing unix.Stat_t
	err = unix.Fstatat(int(destination.Fd()), name, &existing, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil && (existing.Mode&unix.S_IFMT != unix.S_IFREG || existing.Nlink != 1) {
		return errors.New("runtime asset destination is unsafe")
	}
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	temp := ".fluxo-asset-" + uuid.NewString()
	output, err := confinedOpen(destination, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0644)
	if err != nil {
		return err
	}
	fd := int(destination.Fd())
	defer unix.Unlinkat(fd, temp, 0)
	_, err = io.Copy(output, input)
	if err := errors.Join(err, output.Close()); err != nil {
		return err
	}
	return unix.Renameat(fd, temp, fd, name)
}

func singleRegular(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && st.Nlink == 1
}

// PrepareAssets removes the previous generated SSR bundle before frontend
// execution. It never follows a repository link into another directory.
func PrepareAssets(checkout, frontend string) error {
	root, err := openDirectory(checkout)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := confinedOpen(root, filepath.Join(frontend, "bootstrap/ssr"), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	err = unix.Unlinkat(int(dir.Fd()), "app.js", 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func CopyAssets(checkout, candidate, project, frontend string, ssr bool) error {
	root, err := openDirectory(checkout)
	if err != nil {
		return err
	}
	defer root.Close()
	dest, err := openAssetCandidate(root, checkout, candidate)
	if err != nil {
		return err
	}
	defer dest.Close()
	for _, pattern := range []struct {
		from, to string
		required bool
	}{
		{"public", "public", false}, {"resources/views", "resources/views", false},
		{filepath.Join(project, "public"), "public", false}, {filepath.Join(project, "resources/views"), "resources/views", false},
		{filepath.Join(frontend, "bootstrap/ssr"), "bootstrap/ssr", ssr},
	} {
		if pattern.to == "bootstrap/ssr" && !ssr {
			continue
		}
		if err := copyAssetDirectory(root, dest, pattern.from, pattern.to, pattern.required); err != nil {
			return err
		}
	}
	if ssr {
		return verifySSRBundle(dest, "bootstrap/ssr/app.js")
	}
	return nil
}

func openAssetCandidate(root *os.File, checkout, candidate string) (*os.File, error) {
	path, err := filepath.Rel(checkout, candidate)
	if err != nil || path != filepath.Join(ReleaseDirectory, "releases", filepath.Base(path)) || !releaseID.MatchString(filepath.Base(path)) {
		return nil, errors.New("invalid Rust runtime asset destination")
	}
	return confinedOpen(root, path, unix.O_RDONLY|unix.O_DIRECTORY, 0)
}

// VerifyCapturedAssets checks the release after editable commands have run.
// The persistent storage and environment links live outside these served trees.
func VerifyCapturedAssets(checkout, candidate, driver string, ssr bool) error {
	value, err := EnvValue(checkout, "DATABASE_URL")
	if err != nil {
		return err
	}
	current, err := DatabaseFeature(value)
	if err != nil {
		return err
	}
	if current != driver {
		return errors.New("DATABASE_URL changed database drivers during the Rust build")
	}
	value, err = EnvValue(checkout, "INERTIA_SSR")
	if err != nil {
		return err
	}
	currentSSR, err := SSREnabled(value)
	if err != nil {
		return err
	}
	if currentSSR != ssr {
		return errors.New("INERTIA_SSR changed during the Rust build")
	}
	root, err := openDirectory(checkout)
	if err != nil {
		return err
	}
	defer root.Close()
	dest, err := openAssetCandidate(root, checkout, candidate)
	if err != nil {
		return err
	}
	defer dest.Close()
	for _, name := range []string{".env", "storage"} {
		expected := filepath.Join(checkout, name)
		buf := make([]byte, len(expected)+1)
		n, err := unix.Readlinkat(int(dest.Fd()), name, buf)
		if err != nil || string(buf[:n]) != expected {
			return fmt.Errorf("Rust release %s does not match its persistent site path", name)
		}
	}
	if err := verifyCapturedAsset(dest, "app", false, 0); err != nil {
		return err
	}
	for _, tree := range []struct {
		parent *os.File
		name   string
	}{
		{dest, "public"}, {dest, "resources"}, {dest, "bootstrap"},
		{root, "storage/app/public"},
	} {
		dir, err := confinedOpen(tree.parent, tree.name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("open release %s: %w", tree.name, err)
		}
		err = verifyCapturedTree(dir, 0)
		dir.Close()
		if err != nil {
			return fmt.Errorf("validate release %s: %w", tree.name, err)
		}
	}
	if ssr {
		return verifySSRBundle(dest, "bootstrap/ssr/app.js")
	}
	return nil
}

func verifyCapturedAsset(parent *os.File, name string, allowDirectory bool, depth int) error {
	asset, err := confinedOpen(parent, name, unix.O_PATH, 0)
	if err != nil {
		return err
	}
	defer asset.Close()
	info, err := asset.Stat()
	if err != nil {
		return err
	}
	if singleRegular(info) {
		return nil
	}
	if !info.IsDir() || !allowDirectory {
		return fmt.Errorf("%s must be a regular file with one link or an allowed directory", name)
	}
	dir, err := confinedOpen(asset, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	return verifyCapturedTree(dir, depth+1)
}

func verifyCapturedTree(dir *os.File, depth int) error {
	if depth > 64 {
		return errors.New("Rust release asset tree exceeds its directory depth limit")
	}
	for {
		names, err := dir.Readdirnames(64)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, child := range names {
			if err := verifyCapturedAsset(dir, child, true, depth); err != nil {
				return err
			}
		}
	}
}

func copyAssetDirectory(root, dest *os.File, from, to string, required bool) error {
	source, err := confinedOpen(root, from, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open runtime source %s: %w", from, err)
	}
	defer source.Close()
	if required {
		if err := verifySSRBundle(source, "app.js"); err != nil {
			return err
		}
	}
	target, err := assetDestination(dest, to)
	if err != nil {
		return err
	}
	defer target.Close()
	return copyAssetTree(source, target)
}

func verifySSRBundle(root *os.File, path string) error {
	bundle, err := confinedOpen(root, path, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("SSR requires a freshly built bootstrap/ssr/app.js: %w", err)
	}
	defer bundle.Close()
	info, err := bundle.Stat()
	if err != nil || !singleRegular(info) || info.Size() == 0 {
		return errors.New("SSR requires a nonempty bootstrap/ssr/app.js")
	}
	return nil
}

func SSREnabled(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on", "(true)":
		return true, nil
	case "", "false", "0", "no", "off", "(false)", "null", "(null)", "empty", "(empty)":
		return false, nil
	default:
		return false, errors.New("INERTIA_SSR must be a boolean")
	}
}
