package laravelrust

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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
	if !info.Mode().IsRegular() {
		return errors.New("runtime assets must be regular files")
	}
	output, err := confinedOpen(destination, name, unix.O_WRONLY|unix.O_CREAT|unix.O_TRUNC|unix.O_NONBLOCK, 0644)
	if err != nil {
		return err
	}
	outInfo, err := output.Stat()
	if err != nil || !outInfo.Mode().IsRegular() {
		output.Close()
		return errors.New("runtime asset destination is unsafe")
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Close())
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
	dest, err := openDirectory(candidate)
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
	return nil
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
		bundle, err := confinedOpen(source, "app.js", unix.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return fmt.Errorf("SSR requires a freshly built bootstrap/ssr/app.js: %w", err)
		}
		info, err := bundle.Stat()
		bundle.Close()
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("SSR requires a nonempty bootstrap/ssr/app.js")
		}
	}
	target, err := assetDestination(dest, to)
	if err != nil {
		return err
	}
	defer target.Close()
	return copyAssetTree(source, target)
}

func SSREnabled(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on", "(true)":
		return true, nil
	case "", "false", "0", "no", "off", "(false)":
		return false, nil
	default:
		return false, errors.New("INERTIA_SSR must be a boolean")
	}
}
