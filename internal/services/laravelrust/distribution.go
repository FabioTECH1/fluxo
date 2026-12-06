package laravelrust

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"fluxo/internal/syscmd"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/crypto/openpgp"
)

//go:embed rust-release-key.asc
var releaseKey string

const rustFingerprint = "108f66205eaeb0aaa8dd5e1c85ab96e6fa1be5fe"
const distHost = "https://static.rust-lang.org/dist/"
const CompilerRoot = "/opt/fluxo/rust"

var distHTTP = &http.Client{
	Timeout:       8 * time.Minute,
	Transport:     &http.Transport{TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 20 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func HostTarget() (target, architecture string, err error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "x86_64-unknown-linux-gnu", "amd64", nil
	case "linux/arm64":
		return "aarch64-unknown-linux-gnu", "arm64", nil
	default:
		return "", "", errors.New("managed Rust requires x86-64 or ARM64 Linux")
	}
}

type Component struct {
	Name, URL, SHA256 string
}
type Distribution struct {
	Version, Target, ManifestSHA256 string
	CargoVersion                    string
	Components                      []Component
}

func fetch(ctx context.Context, url string, out io.Writer, max int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil || !strings.HasPrefix(url, distHost) {
		return errors.New("invalid Rust distribution URL")
	}
	response, err := distHTTP.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength > max {
		return fmt.Errorf("Rust distribution download unavailable (%d)", response.StatusCode)
	}
	n, err := io.Copy(out, io.LimitReader(response.Body, max+1))
	if err != nil || n > max {
		return errors.New("Rust distribution download failed or exceeded its size limit")
	}
	return nil
}

func verifySignature(data io.Reader, signature []byte) error {
	keys, err := openpgp.ReadArmoredKeyRing(strings.NewReader(releaseKey))
	if err != nil || len(keys) != 1 || hex.EncodeToString(keys[0].PrimaryKey.Fingerprint[:]) != rustFingerprint {
		return errors.New("invalid embedded Rust release key")
	}
	if _, err := openpgp.CheckArmoredDetachedSignature(keys, data, bytes.NewReader(signature)); err != nil {
		return fmt.Errorf("Rust release signature verification failed: %w", err)
	}
	return nil
}

func SignedManifest(ctx context.Context, channel string) (Distribution, error) {
	if channel != "stable" && !minimumVersion.MatchString(channel) {
		return Distribution{}, errors.New("select a numeric stable Rust release")
	}
	url := distHost + "channel-rust-" + channel + ".toml"
	var content, signature bytes.Buffer
	if err := fetch(ctx, url, &content, 4<<20); err != nil {
		return Distribution{}, err
	}
	if err := fetch(ctx, url+".asc", &signature, 16<<10); err != nil {
		return Distribution{}, err
	}
	if err := verifySignature(bytes.NewReader(content.Bytes()), signature.Bytes()); err != nil {
		return Distribution{}, err
	}
	result, err := parseManifest(content.Bytes(), channel)
	if err != nil {
		return Distribution{}, err
	}
	result.ManifestSHA256 = fmt.Sprintf("%x", sha256.Sum256(content.Bytes()))
	return result, nil
}

var releaseDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func parseManifest(data []byte, channel string) (Distribution, error) {
	var manifest struct {
		Format string `toml:"manifest-version"`
		Date   string
		Pkg    map[string]struct {
			Version string
			Target  map[string]struct {
				Available bool
				URL       string
				Hash      string
			}
		}
	}
	if err := toml.Unmarshal(data, &manifest); err != nil || manifest.Format != "2" || !releaseDate.MatchString(manifest.Date) {
		return Distribution{}, errors.New("invalid Rust distribution manifest")
	}
	version, _, _ := strings.Cut(manifest.Pkg["rust"].Version, " ")
	if !ValidVersion(version) || (channel != "stable" && channel != version && !(strings.Count(channel, ".") == 1 && strings.HasPrefix(version, channel+"."))) {
		return Distribution{}, errors.New("Rust distribution version does not match the requested version")
	}
	target, _, err := HostTarget()
	if err != nil {
		return Distribution{}, err
	}
	result := Distribution{Version: version, Target: target, CargoVersion: version}
	for _, name := range []string{"rustc", "cargo", "rust-std"} {
		component := manifest.Pkg[name].Target[target]
		expected := distHost + manifest.Date + "/" + name + "-" + version + "-" + target + ".tar.gz"
		digest, err := hex.DecodeString(component.Hash)
		if !component.Available || component.URL != expected || err != nil || len(digest) != sha256.Size {
			return Distribution{}, fmt.Errorf("Rust distribution is missing a verified %s archive for %s", name, target)
		}
		result.Components = append(result.Components, Component{Name: name, URL: expected, SHA256: component.Hash})
	}
	return result, nil
}

func SafeDirectory(name string) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || stat.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("unsafe managed Rust directory %s", name)
	}
	return nil
}

func ensureCompilerRoot() error {
	for _, dir := range []string{"/", "/opt", "/opt/fluxo", CompilerRoot} {
		err := SafeDirectory(dir)
		if os.IsNotExist(err) && (dir == "/opt/fluxo" || dir == CompilerRoot) {
			if err := os.Mkdir(dir, 0755); err != nil {
				return err
			}
			err = SafeDirectory(dir)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func SyncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func InstallDistribution(ctx context.Context, distribution Distribution) error {
	if err := ensureCompilerRoot(); err != nil {
		return err
	}
	destination := filepath.Join(CompilerRoot, distribution.Version)
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		return errors.New("Rust toolchain destination already exists")
	}
	stage, err := os.MkdirTemp(CompilerRoot, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, component := range distribution.Components {
		if err := installComponent(ctx, stage, distribution, component); err != nil {
			return fmt.Errorf("install Rust %s: %w", component.Name, err)
		}
	}
	if err := os.Chmod(stage, 0755); err != nil {
		return err
	}
	if err := inspectCompiler(ctx, stage, distribution.Version, distribution.Target); err != nil {
		return err
	}
	receipt, err := os.OpenFile(filepath.Join(stage, "fluxo-release.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	err = errors.Join(json.NewEncoder(receipt).Encode(distribution), receipt.Sync(), receipt.Close())
	if err != nil {
		return err
	}
	if err := SyncDirectory(stage); err != nil {
		return err
	}
	if err := os.Rename(stage, destination); err != nil {
		return err
	}
	return SyncDirectory(CompilerRoot)
}

func installComponent(ctx context.Context, stage string, distribution Distribution, component Component) error {
	f, err := os.CreateTemp(stage, ".component-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	if err := fetch(ctx, component.URL, io.MultiWriter(f, digest), 256<<20); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != component.SHA256 {
		return errors.New("Rust archive checksum does not match the signed manifest")
	}
	var signature bytes.Buffer
	if err := fetch(ctx, component.URL+".asc", &signature, 16<<10); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := verifySignature(f, signature.Bytes()); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	name := component.Name
	if name == "rust-std" {
		name += "-" + distribution.Target
	}
	prefix := component.Name + "-" + distribution.Version + "-" + distribution.Target + "/" + name + "/"
	return extractComponent(ctx, f, stage, prefix)
}

// Extract only tool binaries and libraries from the signed rust-installer
// payload. No installer scripts, archive links, owner or special modes.
func extractComponent(ctx context.Context, archive io.Reader, stage, prefix string) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, 2<<30))
	var files int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if files == 0 {
				return errors.New("Rust archive payload is empty")
			}
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !filepath.IsLocal(name) || path.Clean(name) != name || header.Size > 512<<20 {
			return errors.New("unsafe Rust archive path or size")
		}
		if header.Typeflag != tar.TypeDir && header.Typeflag != tar.TypeReg {
			return errors.New("Rust archive contains a link or special entry")
		}
		rel, ok := strings.CutPrefix(name, prefix)
		if !ok || header.Typeflag == tar.TypeDir || !(strings.HasPrefix(rel, "bin/") || strings.HasPrefix(rel, "lib/") || strings.HasPrefix(rel, "libexec/")) {
			continue
		}
		files++
		if files > 20000 {
			return errors.New("Rust archive contains too many files")
		}
		out := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if header.Mode&0111 != 0 {
			mode = 0755
		}
		file, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(file, tr)
		if err := errors.Join(copyErr, file.Sync(), file.Close()); err != nil {
			return err
		}
	}
}

func inspectCompiler(ctx context.Context, directory, version, target string) error {
	stdlib := filepath.Join(directory, "lib", "rustlib", target, "lib")
	if err := SafeDirectory(stdlib); err != nil {
		return errors.New("Rust native standard library directory is missing or unsafe")
	}
	std, err := filepath.Glob(filepath.Join(stdlib, "libstd-*.rlib"))
	if err != nil || len(std) == 0 {
		return errors.New("Rust native standard library is missing")
	}

	for _, tool := range []string{"rustc", "cargo"} {
		bin := filepath.Join(directory, "bin", tool)
		info, err := os.Lstat(bin)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0111 != 0111 {
			return errors.New("unsafe managed Rust compiler file")
		}
		out, err := syscmd.RunApplicationProbe(ctx, 10*time.Second, "fluxo", "/", bin, "--version", "--verbose")
		if err != nil || !strings.HasPrefix(out, tool+" "+version+" ") || !strings.Contains(out, "\nhost: "+target) {
			return fmt.Errorf("managed %s did not report Rust %s for %s", tool, version, target)
		}
	}
	return nil
}

// NativeLinkerReady checks the C runtime required by Cargo's default GNU target.
func NativeLinkerReady(ctx context.Context) error {
	out, err := syscmd.RunApplicationProbe(ctx, 5*time.Second, "fluxo", "/", "/usr/bin/cc", "-print-file-name=Scrt1.o")
	if err != nil {
		return errors.New("the GNU C linker is missing. Install gcc and libc6-dev before deploying Rust sites")
	}
	object := strings.TrimSpace(out)
	if !filepath.IsAbs(object) {
		return errors.New("the GNU C runtime is missing. Install libc6-dev before deploying Rust sites")
	}
	if info, err := os.Stat(object); err != nil || !info.Mode().IsRegular() {
		return errors.New("the GNU C runtime is missing. Install libc6-dev before deploying Rust sites")
	}
	return nil
}
