package laravelrust

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// Retirement is stored in the operation journal, outside the tree being
// removed. The receipt itself is an approved child and can disappear on retry.
type Retirement struct {
	Identity
	Children []RetiredEntry
}

type RetiredEntry struct {
	Path          string
	Device, Inode uint64
	Mode          os.FileMode
	Size          int64
	Digest        [32]byte
}

func ReviewRetirement(ctx context.Context, version string) (Retirement, error) {
	identity, err := InstallationIdentity(ctx, version)
	if err != nil {
		return Retirement{}, err
	}
	dir, parent, err := openReviewedTree(CompilerRoot, version, identity)
	if err != nil {
		return Retirement{}, err
	}
	defer dir.Close()
	defer parent.Close()
	children, err := retirementEntries(ctx, dir, 0)
	return Retirement{Identity: identity, Children: children}, err
}

func CheckRetiredPayload(ctx context.Context, operation string, expected Retirement) error {
	if uuid.Validate(operation) != nil {
		return errors.New("invalid Rust retirement operation")
	}
	name := ".removed-" + operation
	dir, parent, err := openReviewedTree(CompilerRoot, name, expected.Identity)
	if err != nil {
		return err
	}
	defer dir.Close()
	defer parent.Close()
	children, err := retirementEntries(ctx, dir, 0)
	if err != nil {
		return err
	}
	if !slices.Equal(children, expected.Children) {
		return errors.New("moved Rust compiler does not match the reviewed payload")
	}
	return nil
}

func RemoveRetiredPayload(ctx context.Context, operation string, expected Retirement, admit func() error) error {
	if uuid.Validate(operation) != nil {
		return errors.New("invalid Rust retirement operation")
	}
	return removeReviewedTree(ctx, CompilerRoot, ".removed-"+operation, expected, 0, (*os.File).Sync, admit)
}

func openReviewedTree(root, name string, expected Identity) (*os.File, *os.File, error) {
	if filepath.Base(name) != name || name == "." {
		return nil, nil, errors.New("invalid Rust retirement directory")
	}
	if root == CompilerRoot {
		if err := safeCompilerTree(filepath.Join(root, name)); err != nil {
			return nil, nil, err
		}
	}
	parent, err := openDirectory(root)
	if err != nil {
		return nil, nil, err
	}
	dir, err := confinedOpen(parent, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		parent.Close()
		return nil, nil, err
	}
	info, err := dir.Stat()
	if err == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || uint64(st.Dev) != expected.Device || st.Ino != expected.Inode || UnsafeManagedMode(info.Mode()) {
			err = errors.New("reviewed Rust directory was replaced")
		}
	}
	if err != nil {
		parent.Close()
		dir.Close()
		return nil, nil, err
	}
	return dir, parent, nil
}

func retirementEntries(ctx context.Context, root *os.File, uid uint32) ([]RetiredEntry, error) {
	var all []RetiredEntry
	var sizes int64
	var collect func(*os.File, string, int) error
	collect = func(dir *os.File, prefix string, depth int) error {
		if depth > 32 {
			return errors.New("Rust retirement inventory nesting exceeds its limit")
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			children, err := dir.ReadDir(64)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			for _, child := range children {
				path := filepath.Join(prefix, child.Name())
				if len(all) >= 40000 || len(path) > 1024 {
					return errors.New("Rust retirement inventory exceeds its limit")
				}
				err := func() error {
					f, err := confinedOpen(dir, child.Name(), unix.O_RDONLY|unix.O_NONBLOCK, 0)
					if err != nil {
						return err
					}
					defer f.Close()
					entry, err := retirementEntry(ctx, f, path, uid)
					if err != nil {
						return err
					}
					all = append(all, entry)
					sizes += entry.Size
					if sizes > 2<<30 {
						return errors.New("Rust retirement inventory exceeds its total size limit")
					}
					if entry.Mode.IsDir() {
						return collect(f, path, depth+1)
					}
					return nil
				}()
				if err != nil {
					return err
				}
			}
		}
	}
	if err := collect(root, ".", 0); err != nil {
		return nil, err
	}
	slices.SortFunc(all, func(a, b RetiredEntry) int { return strings.Compare(a.Path, b.Path) })
	return all, nil
}

func retirementEntry(ctx context.Context, f *os.File, path string, uid uint32) (RetiredEntry, error) {
	var entry RetiredEntry
	info, err := f.Stat()
	if err != nil {
		return entry, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid || UnsafeManagedMode(info.Mode()) {
		return entry, fmt.Errorf("unsafe path in Rust retirement inventory: %s", path)
	}
	entry = RetiredEntry{Path: path, Device: uint64(st.Dev), Inode: st.Ino, Mode: info.Mode()}
	if info.IsDir() {
		return entry, nil
	}
	if !info.Mode().IsRegular() || st.Nlink != 1 || info.Size() > 512<<20 {
		return entry, fmt.Errorf("unsupported path in Rust retirement inventory: %s", path)
	}
	if err := rejectFileCapabilities(f, unix.Fgetxattr); err != nil {
		return entry, err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, cancelReader{ctx, io.LimitReader(f, info.Size()+1)})
	if err != nil {
		return entry, err
	}
	current, err := f.Stat()
	if err != nil || size != info.Size() || !sameFileState(info, current) {
		return entry, fmt.Errorf("Rust retirement path changed while read: %s", path)
	}
	entry.Size = size
	copy(entry.Digest[:], hash.Sum(nil))
	return entry, nil
}

func removeReviewedTree(ctx context.Context, root, name string, expected Retirement, uid uint32, syncParent func(*os.File) error, admit func() error) error {
	dir, parent, err := openReviewedTree(root, name, expected.Identity)
	if os.IsNotExist(err) {
		// An earlier unlink may have succeeded before parent fsync failed.
		parent, err := openDirectory(root)
		if err != nil {
			return err
		}
		defer parent.Close()
		if err := admit(); err != nil {
			return err
		}
		return syncParent(parent)
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	defer dir.Close()
	current, err := retirementEntries(ctx, dir, uid)
	if err != nil {
		return err
	}
	approved := make(map[string]RetiredEntry, len(expected.Children))
	for _, entry := range expected.Children {
		approved[entry.Path] = entry
	}
	for _, entry := range current {
		if entry != approved[entry.Path] {
			return fmt.Errorf("unreviewed entry in retired Rust compiler: %s", entry.Path)
		}
	}
	if err := admit(); err != nil {
		return err
	}
	// Reverse pathname order removes children before their directories.
	for i := len(current) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := unlinkReviewedEntry(ctx, dir, current[i], uid, approved); err != nil {
			return err
		}
	}
	if err := dir.Sync(); err != nil {
		return err
	}
	var named unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if uint64(named.Dev) != expected.Device || named.Ino != expected.Inode {
		return errors.New("retired Rust compiler directory changed before unlink")
	}
	if err := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	return syncParent(parent)
}

func unlinkReviewedEntry(ctx context.Context, root *os.File, expected RetiredEntry, uid uint32, approved map[string]RetiredEntry) error {
	parentPath := filepath.Dir(expected.Path)
	parent, err := confinedOpen(root, parentPath, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer parent.Close()
	if parentPath != "." {
		entry, err := retirementEntry(ctx, parent, parentPath, uid)
		if err != nil || entry != approved[parentPath] {
			return errors.New("retired Rust compiler parent changed")
		}
	}
	base := filepath.Base(expected.Path)
	f, err := confinedOpen(parent, base, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	entry, err := retirementEntry(ctx, f, expected.Path, uid)
	if err != nil {
		return err
	}
	if entry != expected {
		return fmt.Errorf("reviewed Rust retirement entry changed: %s", expected.Path)
	}
	var named unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), base, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if uint64(named.Dev) != entry.Device || named.Ino != entry.Inode ||
		!entry.Mode.IsDir() && (named.Size != entry.Size || named.Nlink != 1) {
		return fmt.Errorf("reviewed Rust retirement name changed: %s", expected.Path)
	}
	flags := 0
	if expected.Mode.IsDir() {
		flags = unix.AT_REMOVEDIR
	}
	if err := unix.Unlinkat(int(parent.Fd()), base, flags); err != nil {
		return err
	}
	return parent.Sync()
}
