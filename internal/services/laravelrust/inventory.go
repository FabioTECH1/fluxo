package laravelrust

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const maxReceipt = 4 << 20

func UnsafeManagedMode(mode os.FileMode) bool {
	return mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || mode.Perm()&0022 != 0
}

func rejectFileCapabilities(file *os.File, get func(int, string, []byte) (int, error)) error {
	_, err := get(int(file.Fd()), "security.capability", nil)
	if errors.Is(err, unix.ENODATA) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("could not verify Rust file capability absence: %w", err)
	}
	return errors.New("managed Rust payload has file capabilities")
}

func sameFileState(a, b os.FileInfo) bool {
	before, ok := a.Sys().(*syscall.Stat_t)
	after, valid := b.Sys().(*syscall.Stat_t)
	return ok && valid && os.SameFile(a, b) && before.Mode == after.Mode && before.Size == after.Size &&
		before.Uid == after.Uid && before.Nlink == after.Nlink && before.Mtim == after.Mtim && before.Ctim == after.Ctim
}

type PayloadFile struct {
	Path   string
	Mode   uint32
	Size   int64
	SHA256 string
}

func digestValid(digest string) bool {
	b, err := hex.DecodeString(digest)
	return err == nil && len(b) == sha256.Size && strings.ToLower(digest) == digest
}

func compilerAncestry() error {
	for _, p := range []string{"/", "/opt", "/opt/fluxo", CompilerRoot} {
		if err := SafeDirectory(p); err != nil {
			return err
		}
	}
	return nil
}

// mountinfo escapes path whitespace. Check all descendants, including bind
// mounts whose device IDs are indistinguishable from those of the parent.
func checkMounts(dir string, mountinfo []byte) error {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(strings.TrimSpace(string(mountinfo)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			return errors.New("could not verify Rust compiler mount boundaries")
		}
		mount := unescape.Replace(fields[4])
		if mount == dir || strings.HasPrefix(mount, dir+"/") {
			return errors.New("managed Rust directory contains a mount")
		}
	}
	return nil
}

func safeCompilerTree(dir string) error {
	if err := compilerAncestry(); err != nil {
		return err
	}
	if filepath.Dir(dir) != CompilerRoot || filepath.Clean(dir) != dir {
		return errors.New("Rust compiler tree is outside the managed directory")
	}
	if err := SafeDirectory(dir); err != nil {
		return err
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	return checkMounts(dir, data)
}

func directoryIdentity(dir string) (Identity, error) {
	if err := safeCompilerTree(dir); err != nil {
		return Identity{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return Identity{}, err
	}
	attrs, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Identity{}, errors.New("cannot identify Rust compiler directory")
	}
	return Identity{Device: uint64(attrs.Dev), Inode: attrs.Ino}, nil
}

func TreeIdentity(name string) (Identity, error) {
	if filepath.Base(name) != name {
		return Identity{}, errors.New("invalid Rust tree name")
	}
	return directoryIdentity(filepath.Join(CompilerRoot, name))
}

func RemoveOwnedTree(name string, expected Identity) error {
	actual, err := TreeIdentity(name)
	if os.IsNotExist(err) {
		if err := compilerAncestry(); err != nil {
			return err
		}
		return SyncDirectory(CompilerRoot)
	}
	if err != nil {
		return err
	}
	if actual.Device != expected.Device || actual.Inode != expected.Inode {
		return errors.New("managed Rust directory identity changed")
	}
	parent, err := openDirectory(CompilerRoot)
	if err != nil {
		return err
	}
	defer parent.Close()
	dir, err := confinedOpen(parent, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	info, err := dir.Stat()
	if err != nil {
		dir.Close()
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != expected.Device || st.Ino != expected.Inode {
		dir.Close()
		return errors.New("retained Rust directory was replaced")
	}
	err = removeContents(dir)
	dir.Close()
	if err != nil {
		return err
	}
	if err := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	return parent.Sync()
}

func removeContents(dir *os.File) error {
	for {
		children, err := dir.ReadDir(64)
		if errors.Is(err, io.EOF) {
			return dir.Sync()
		}
		if err != nil {
			return err
		}
		for _, child := range children {
			var flags int
			if child.IsDir() {
				nested, err := confinedOpen(dir, child.Name(), unix.O_RDONLY|unix.O_DIRECTORY, 0)
				if err != nil {
					return err
				}
				err = removeContents(nested)
				nested.Close()
				if err != nil {
					return err
				}
				flags = unix.AT_REMOVEDIR
			}
			if err := unix.Unlinkat(int(dir.Fd()), child.Name(), flags); err != nil {
				return err
			}
		}
	}
}

type cancelReader struct {
	ctx context.Context
	io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func managedPayload(ctx context.Context, root string, uid uint32, syncDirs bool) ([]PayloadFile, error) {
	var files []PayloadFile
	var dirs []string
	var total int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != uid || UnsafeManagedMode(info.Mode()) {
			return fmt.Errorf("unsafe Rust payload entry %s", entry.Name())
		}
		if entry.IsDir() {
			dirs = append(dirs, path)
			if len(dirs) > 20000 {
				return errors.New("too many Rust payload directories")
			}
			return nil
		}
		if !info.Mode().IsRegular() || st.Nlink != 1 || info.Size() > 512<<20 {
			return fmt.Errorf("invalid Rust payload file %s", entry.Name())
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if name == "fluxo-release.json" {
			return nil
		}
		if !payloadPath(name) {
			return fmt.Errorf("unknown Rust payload path %s", name)
		}
		total += info.Size()
		if total > 2<<30 || len(files) >= 20000 {
			return errors.New("Rust payload exceeded size or count limit")
		}
		file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		found, statErr := file.Stat()
		if statErr != nil || !os.SameFile(info, found) || found.Mode() != info.Mode() {
			file.Close()
			return errors.New("Rust payload identity changed")
		}
		if err := rejectFileCapabilities(file, unix.Fgetxattr); err != nil {
			file.Close()
			return err
		}
		hash := sha256.New()
		n, readErr := io.Copy(hash, cancelReader{ctx, io.LimitReader(file, info.Size()+1)})
		after, checkErr := file.Stat()
		err = errors.Join(readErr, checkErr, file.Close())
		if err != nil || n != info.Size() || !sameFileState(found, after) {
			return fmt.Errorf("could not read Rust payload %s: %w", name, errors.Join(err, io.ErrUnexpectedEOF))
		}
		files = append(files, PayloadFile{name, uint32(info.Mode().Perm()), n, hex.EncodeToString(hash.Sum(nil))})
		return nil
	})
	if err != nil {
		return nil, err
	}
	needed := map[string]bool{root: true}
	for _, file := range files {
		parent := filepath.Dir(filepath.Join(root, file.Path))
		for parent != root {
			needed[parent] = true
			parent = filepath.Dir(parent)
		}
	}
	for _, dir := range dirs {
		if !needed[dir] {
			return nil, fmt.Errorf("unknown Rust payload directory %s", dir)
		}
	}
	if syncDirs {
		for i := len(dirs) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := SyncDirectory(dirs[i]); err != nil {
				return nil, err
			}
		}
	}
	slices.SortFunc(files, func(a, b PayloadFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

func payloadPath(name string) bool {
	return filepath.IsLocal(name) && filepath.Clean(name) == name &&
		(strings.HasPrefix(name, "bin/") || strings.HasPrefix(name, "lib/") || strings.HasPrefix(name, "libexec/"))
}

func checkReceipt(receipt Distribution) error {
	if err := checkDistribution(receipt); err != nil {
		return err
	}
	if len(receipt.Payload) == 0 || len(receipt.Payload) > 20000 {
		return errors.New("invalid Rust payload inventory")
	}
	commands := map[string]bool{"bin/rustc": false, "bin/rustdoc": false, "bin/cargo": false}
	libraries := map[string]bool{"libcore-": false, "libstd-": false, "liballoc-": false, "libcompiler_builtins-": false, "libpanic_unwind-": false}
	var driver bool
	previous := ""
	nativePrefix := "lib/rustlib/" + receipt.Target + "/lib/"
	var total int64
	for _, file := range receipt.Payload {
		total += file.Size
		if !payloadPath(file.Path) || (file.Mode != 0644 && file.Mode != 0755) || file.Size < 0 || file.Size > 512<<20 ||
			total > 2<<30 || !digestValid(file.SHA256) || file.Path <= previous {
			return errors.New("invalid Rust payload entry")
		}
		previous = file.Path
		if _, tracked := commands[file.Path]; tracked {
			commands[file.Path] = file.Mode == 0755 && file.Size > 0
		}
		driver = driver || strings.HasPrefix(file.Path, "lib/librustc_driver-") && strings.HasSuffix(file.Path, ".so") && file.Size > 0
		native, ok := strings.CutPrefix(file.Path, nativePrefix)
		if ok && strings.HasSuffix(native, ".rlib") && file.Size > 0 {
			for base := range libraries {
				if strings.HasPrefix(native, base) {
					libraries[base] = true
				}
			}
		}
	}
	for name, found := range commands {
		if !found {
			return fmt.Errorf("the Rust toolchain is missing %s", name)
		}
	}
	for name, found := range libraries {
		if !found {
			return fmt.Errorf("the Rust toolchain is missing native library %s", name)
		}
	}
	if !driver {
		return errors.New("the Rust toolchain is missing its compiler driver")
	}
	return nil
}
