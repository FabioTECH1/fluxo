package gotoolchain

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fluxo/internal/installdiag"
	"fmt"
	"go/version"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"fluxo/internal/syscmd"
	"golang.org/x/sys/unix"
)

const Root = "/opt/fluxo/go-toolchain"
const receiptFile = ".fluxo-go-release.json"
const bootstrapMarker = Root + "/.fluxo-bootstrap"

type Installed struct {
	Release        Release `json:"release"`
	CompilerSHA256 string  `json:"compiler_sha256"`
	NeedsAttention bool    `json:"needs_attention,omitempty"`
}

func Compiler(version string) string { return filepath.Join(Root, version, "bin", "go") }

func BootstrapSelected() bool {
	if !Protected(bootstrapMarker, false) {
		return false
	}
	f, err := os.Open(bootstrapMarker)
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 80))
	return err == nil && string(b) == BootstrapVersion
}

// SelectBootstrap is reserved for the explicit fresh installer. Runtime
// publication must commit its new-site default in the panel database instead.
func SelectBootstrap() error {
	if BootstrapSelected() {
		return nil
	}
	f, err := os.CreateTemp(Root, ".bootstrap-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := io.WriteString(f, BootstrapVersion); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, bootstrapMarker, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	root, err := os.Open(Root)
	if err != nil {
		return err
	}
	return errors.Join(root.Sync(), root.Close())
}

func Protected(name string, directory bool) bool {
	if !filepath.IsAbs(name) || name == "/" || filepath.Clean(name) != name || strings.Contains(name, ":") {
		return false
	}
	for first := true; name != "/"; name, first = filepath.Dir(name), false {
		st, err := os.Lstat(name)
		if err != nil || st.Mode().Perm()&0022 != 0 {
			return false
		}
		owner, ok := st.Sys().(*syscall.Stat_t)
		if !ok || owner.Uid != 0 {
			return false
		}
		if first && !directory {
			if !st.Mode().IsRegular() {
				return false
			}
		} else if !st.IsDir() {
			return false
		}
	}
	return true
}

func ReadInstalled(version string) (Installed, error) {
	return readInstalledAt(filepath.Join(Root, version), version)
}

func readInstalledAt(dir, version string) (Installed, error) {
	installed, err := readReceiptAt(dir, version)
	if err != nil {
		return Installed{}, err
	}
	hash, err := CompilerHash(filepath.Join(dir, "bin", "go"))
	if err != nil || hash != installed.CompilerSHA256 {
		return Installed{}, errors.New("managed Go compiler does not match its receipt")
	}
	return installed, nil
}

func readReceipt(version string) (Installed, error) {
	return readReceiptAt(filepath.Join(Root, version), version)
}

func readReceiptAt(dir, version string) (Installed, error) {
	if !CompatibleVersion(version) {
		return Installed{}, errors.New("unsupported Go patch version")
	}
	record := filepath.Join(dir, receiptFile)
	if !Protected(record, false) || !Protected(filepath.Join(dir, "bin", "go"), false) {
		return Installed{}, errors.New("verified managed compiler is not installed")
	}
	f, err := os.Open(record)
	if err != nil {
		return Installed{}, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 4097))
	var installed Installed
	if err != nil || len(body) > 4096 || json.Unmarshal(body, &installed) != nil ||
		installed.Release.Version != version || installed.Release.validate(runtime.GOARCH) != nil {
		return Installed{}, errors.New("invalid managed Go compiler receipt")
	}
	return installed, nil
}

func InstalledVersions() ([]Installed, error) {
	entries, err := os.ReadDir(Root)
	if os.IsNotExist(err) {
		return []Installed{}, nil
	}
	if err != nil || !Protected(Root, true) {
		return nil, errors.New("managed Go directory requires review")
	}
	out := make([]Installed, 0)
	for _, entry := range entries {
		if !CompatibleVersion(entry.Name()) {
			continue
		}
		if installed, err := readReceipt(entry.Name()); err == nil {
			out = append(out, installed)
		} else {
			out = append(out, Installed{Release: Release{Version: entry.Name()}, NeedsAttention: true})
		}
	}
	slices.SortFunc(out, func(a, b Installed) int { return version.Compare(b.Release.Version, a.Release.Version) })
	return out, nil
}

func CompilerHash(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, io.LimitReader(f, (128<<20)+1))
	if err != nil {
		return "", err
	}
	if size == 0 || size > 128<<20 {
		return "", errors.New("invalid Go compiler file size")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ensureRoot() error {
	for _, dir := range []string{"/opt", "/opt/fluxo", Root} {
		if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
			return err
		}
		if !Protected(dir, true) {
			return fmt.Errorf("untrusted Go toolchain directory %s", dir)
		}
	}
	return nil
}

// Prepared represents verified files that are not visible to any selector yet.
type Prepared struct {
	dir       string
	installed Installed
}

func (p *Prepared) Close() {
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
	}
}

// CleanExpiredStages is called while the lifecycle lease excludes publication
// and only after the owning operation's stop deadline has elapsed.
func CleanExpiredStages(before time.Time) {
	entries, err := os.ReadDir(Root)
	if err != nil || !Protected(Root, true) {
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".stage-") {
			continue
		}
		info, err := entry.Info()
		name := filepath.Join(Root, entry.Name())
		if err == nil && info.ModTime().Before(before) && Protected(name, true) {
			_ = os.RemoveAll(name)
		}
	}
}

func Stage(ctx context.Context, release Release) (_ *Prepared, resultErr error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("Go compiler installation requires root")
	}
	if err := release.validate(runtime.GOARCH); err != nil {
		return nil, err
	}
	if err := ensureRoot(); err != nil {
		return nil, err
	}
	dest := filepath.Join(Root, release.Version)
	if _, err := os.Lstat(dest); err == nil {
		installed, err := ReadInstalled(release.Version)
		if err != nil || installed.Release != release {
			return nil, errors.New("the existing compiler differs from the reviewed release; it was preserved")
		}
		return &Prepared{installed: installed}, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	staging, err := os.MkdirTemp(Root, ".stage-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			_ = os.RemoveAll(staging)
		}
	}()
	archive, err := os.OpenFile(filepath.Join(staging, "archive.tar.gz"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	res, err := get(ctx, assetBase+release.Filename, 4*time.Minute)
	if err != nil {
		return nil, err
	}
	err = func() error {
		defer res.Body.Close()
		if res.ContentLength != -1 && res.ContentLength != release.Size {
			return errors.New("official Go archive response did not match the reviewed size")
		}
		return verifyDownload(archive, res.Body, release)
	}()
	if err != nil {
		return nil, err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := expandArchive(ctx, staging, archive); err != nil {
		return nil, err
	}
	if err := os.Chmod(staging, 0755); err != nil {
		return nil, err
	}
	dir := filepath.Join(staging, "go")
	binary := filepath.Join(dir, "bin", "go")
	out, err := syscmd.RunApplicationProbeEnv(ctx, 12*time.Second, "fluxo", "/",
		[]string{"GOTOOLCHAIN=local", "GOENV=off"}, binary, "version")
	if err != nil || strings.TrimSpace(out) != "go version "+release.Version+" linux/"+release.Arch {
		return nil, errors.New("staged Go compiler did not report the reviewed version and architecture")
	}
	hash, err := CompilerHash(binary)
	if err != nil {
		return nil, err
	}
	installed := Installed{Release: release, CompilerSHA256: hash}
	body, err := json.Marshal(installed)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, receiptFile), body, 0644); err != nil {
		return nil, err
	}
	fd, err := os.Open(staging)
	if err != nil {
		return nil, err
	}
	syncErr := unix.Syncfs(int(fd.Fd()))
	if err := errors.Join(syncErr, fd.Close()); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Prepared{dir: staging, installed: installed}, nil
}

// Publish adds the complete verified version in one no-replace rename. The
// caller holds Fluxo's exclusive lifecycle lease only for publication.
func (p *Prepared) Publish(ctx context.Context) (Installed, error) {
	if err := ctx.Err(); err != nil {
		return Installed{}, err
	}
	release := p.installed.Release
	if p.dir == "" {
		return ReadInstalled(release.Version)
	}
	dest := filepath.Join(Root, release.Version)
	if err := unix.Renameat2(unix.AT_FDCWD, filepath.Join(p.dir, "go"), unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE); err != nil {
		return Installed{}, fmt.Errorf("publish verified Go compiler: %w", err)
	}
	root, err := os.Open(Root)
	if err != nil {
		return Installed{}, err
	}
	if err := errors.Join(root.Sync(), root.Close()); err != nil {
		return Installed{}, err
	}
	return p.installed, nil
}

func verifyDownload(out io.Writer, stream io.Reader, release Release) error {
	sum := sha256.New()
	bytes, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(stream, release.Size+1))
	if err != nil {
		return err
	}
	if bytes != release.Size || hex.EncodeToString(sum.Sum(nil)) != release.SHA256 {
		return installdiag.At(errors.New("Go archive size or checksum did not match the reviewed release"), "", "integrity_failed")
	}
	return nil
}

func expandArchive(ctx context.Context, dir string, stream io.Reader) error {
	reader, err := gzip.NewReader(stream)
	if err != nil {
		return err
	}
	defer reader.Close()
	t := tar.NewReader(reader)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var total int64
	seen := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(header.Name, "/")
		if name != path.Clean(name) || (name != "go" && !strings.HasPrefix(name, "go/")) ||
			strings.Contains(name, "\\") || len(name) > 1024 || name == "go/"+receiptFile ||
			seen[name] || len(seen) >= 100_000 || header.Size < 0 || header.Size > (1<<30)-total {
			return errors.New("unexpected file or size in official Go archive")
		}
		total += header.Size
		seen[name] = true
		switch header.Typeflag {
		case tar.TypeDir:
			if header.Size != 0 {
				return errors.New("nonempty Go archive directory")
			}
			if err := root.MkdirAll(name, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if name == "go" {
				return errors.New("Go archive top-level entry must be a directory")
			}
			if err := root.MkdirAll(path.Dir(name), 0755); err != nil {
				return err
			}
			f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644|os.FileMode(header.Mode)&0111)
			if err != nil {
				return err
			}
			_, writeErr := io.Copy(f, t)
			if err := errors.Join(writeErr, f.Close()); err != nil {
				return err
			}
		default:
			return errors.New("Go archive contained a non-regular file")
		}
	}
	if !seen["go/bin/go"] || !seen["go/VERSION"] {
		return errors.New("Go archive omitted compiler or version")
	}
	// Standard tar writers may pad the last record with NUL bytes.
	padding, err := io.ReadAll(io.LimitReader(reader, 65537))
	if err != nil || len(padding) > 65536 || len(strings.Trim(string(padding), "\x00")) != 0 {
		return errors.New("Go archive contains trailing or corrupt data")
	}
	return nil
}
