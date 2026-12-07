package laravelgo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/joho/godotenv"
	"golang.org/x/sys/unix"
)

const SSRKind = "laravel_go_ssr"
const SSRReceiptFile = ".fluxo-go-ssr.json"
const SSRListenerFile = ".fluxo-ssr-listener.mjs"
const maxSSRFile = 64 << 20
const maxSSRTree = 1 << 30

// SSRConfig describes the app's effective supported Inertia setting. External
// services remain application-owned and never cause a local daemon to start.
type SSRConfig struct {
	Mode string `json:"mode"`
	URL  string `json:"url,omitempty"`
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
}

type ssrReceipt struct {
	Version       int       `json:"version"`
	Config        SSRConfig `json:"config"`
	SourcePackage string    `json:"source_package,omitempty"`
	SourceLock    string    `json:"source_lock,omitempty"`
	Payload       string    `json:"payload,omitempty"`
}

func ReadSSRConfig(sitePath string) (SSRConfig, error) {
	root, err := os.OpenRoot(sitePath)
	if err != nil {
		return SSRConfig{}, err
	}
	defer root.Close()
	data, err := readProjectFile(root, ".env")
	if err != nil {
		return SSRConfig{}, err
	}
	return ParseSSRConfig(data)
}

func ParseSSRConfig(data []byte) (SSRConfig, error) {
	if len(data) > 1<<20 {
		return SSRConfig{}, errors.New("Go environment exceeds 1 MiB")
	}
	values, err := godotenv.Unmarshal(string(data))
	if err != nil {
		return SSRConfig{}, errors.New("could not read the Go SSR environment")
	}
	enabled := false
	switch strings.ToLower(values["INERTIA_SSR"]) {
	case "", "null", "(null)", "empty", "(empty)", "false", "0", "off", "no", "(false)":
	case "true", "1", "on", "yes", "(true)":
		enabled = true
	default:
		return SSRConfig{}, errors.New("INERTIA_SSR must be true or false")
	}
	if !enabled {
		return SSRConfig{Mode: "disabled"}, nil
	}
	address := values["INERTIA_SSR_URL"]
	switch strings.ToLower(address) {
	case "", "null", "(null)", "empty", "(empty)":
		address = "http://127.0.0.1:13714"
	}
	address = strings.TrimRight(address, "/")
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return SSRConfig{}, errors.New("use an HTTP or HTTPS INERTIA_SSR_URL without credentials, query or fragment")
	}
	config := SSRConfig{Mode: "external", URL: address}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	if ip != nil && ip.IsUnspecified() {
		return SSRConfig{}, errors.New("INERTIA_SSR_URL requires a concrete server address")
	}
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return config, nil
	}
	if u.Scheme != "http" || u.Path != "" {
		return SSRConfig{}, errors.New("local INERTIA_SSR_URL must use HTTP and a root URL")
	}
	port := 80
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil {
			return SSRConfig{}, errors.New("invalid local SSR port")
		}
	}
	if port < 1024 || port > 65535 {
		return SSRConfig{}, errors.New("local SSR requires a port from 1024 to 65535")
	}
	if host == "localhost" {
		return SSRConfig{}, errors.New("use 127.0.0.1 or ::1 for managed INERTIA_SSR_URL; localhost can resolve to a different address")
	}
	if host != "127.0.0.1" && host != "::1" {
		return SSRConfig{}, errors.New("local SSR must use 127.0.0.1, localhost or ::1")
	}
	config.Mode, config.Host, config.Port = "local", host, port
	return config, nil
}

// The generated adapter is flow control for the documented stock Inertia HTTP
// server, not a sandbox against application-owned JavaScript. It prevents a
// stock 0.0.0.0:13714 listener or additional listeners from silently escaping the
// reviewed per-site local URL. Custom SSR implementations can use an external URL.
const SSRListener = `import net from 'node:net';
const host = process.env.FLUXO_GO_SSR_HOST;
const port = Number(process.env.FLUXO_GO_SSR_PORT);
if (!['127.0.0.1', '::1'].includes(host) || !Number.isInteger(port) || port < 1024 || port > 65535) throw new Error('Invalid managed SSR listener');
const original = net.Server.prototype.listen;
let used = false;
net.Server.prototype.listen = function (...args) {
  if (used) throw new Error('Managed SSR permits one HTTP listener');
  const callback = typeof args.at(-1) === 'function' ? args.pop() : undefined;
  let options;
  if (args.length === 1 && args[0] && typeof args[0] === 'object' && !Array.isArray(args[0])) {
    options = args[0];
    if (Object.keys(options).some(key => !['port', 'host', 'backlog', 'exclusive', 'ipv6Only', 'reusePort'].includes(key))) throw new Error('Unsupported SSR listener options');
  } else if (args.length >= 1 && args.length <= 3 && (typeof args[0] === 'number' || typeof args[0] === 'string')) {
    if (typeof args[0] === 'string' && !/^[0-9]+$/.test(args[0])) throw new Error('SSR Unix sockets are not supported');
    if (args.length > 1 && typeof args[1] !== 'string') throw new Error('Unsupported SSR listener arguments');
    if (args.length > 2 && typeof args[2] !== 'number') throw new Error('Unsupported SSR backlog');
    options = { port: Number(args[0]), host: args[1], backlog: args[2] };
  } else throw new Error('Unsupported SSR listener arguments');
  if (!Number.isInteger(Number(options.port)) || Number(options.port) < 1 || Number(options.port) > 65535 || options.reusePort === true) throw new Error('Unsupported SSR listener port');
  used = true;
  const managed = { ...options, port, host, exclusive: true, reusePort: false };
  return callback ? original.call(this, managed, callback) : original.call(this, managed);
};
`

func PrepareSSRAssets(checkout string) error {
	config, err := ReadSSRConfig(checkout)
	if err != nil {
		return err
	}
	if config.Mode != "local" {
		return nil
	}
	root, err := ssrOpenDirectory(checkout)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := ssrOpen(root, "bootstrap/ssr", unix.O_RDONLY|unix.O_DIRECTORY, 0)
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

func StageSSRAssets(checkout, candidate string) error {
	config, err := ReadSSRConfig(checkout)
	if err != nil {
		return err
	}
	root, err := ssrOpenDirectory(checkout)
	if err != nil {
		return err
	}
	defer root.Close()
	dest, err := ssrCandidate(root, checkout, candidate)
	if err != nil {
		return err
	}
	defer dest.Close()
	receipt := ssrReceipt{Version: 1, Config: config}
	if config.Mode == "local" {
		source, err := ssrOpen(root, "bootstrap/ssr", unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return errors.New("build SSR with npm run build:ssr before activation")
		}
		defer source.Close()
		if err := ssrBundle(source); err != nil {
			return err
		}
		target, err := ssrMakeDirs(dest, "bootstrap/ssr")
		if err != nil {
			return err
		}
		defer target.Close()
		count, total := 0, int64(0)
		if err := ssrCopyTree(source, target, &count, &total); err != nil {
			return err
		}
		if receipt.SourcePackage, err = ssrCopyManifest(root, dest, "package.json", true); err != nil {
			return err
		}
		for _, name := range []string{"npm-shrinkwrap.json", "package-lock.json"} {
			hash, err := ssrCopyManifest(root, dest, name, false)
			if err != nil {
				return err
			}
			if hash != "" {
				receipt.SourceLock = name + ":" + hash
				break
			}
		}
		if err := ssrWrite(dest, SSRListenerFile, []byte(SSRListener)); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return ssrWrite(dest, SSRReceiptFile, raw)
}

func CaptureSSRAssets(ctx context.Context, checkout, candidate string) error {
	config, err := ReadSSRConfig(checkout)
	if err != nil {
		return err
	}
	root, err := ssrOpenDirectory(checkout)
	if err != nil {
		return err
	}
	defer root.Close()
	dest, err := ssrCandidate(root, checkout, candidate)
	if err != nil {
		return err
	}
	defer dest.Close()
	receipt, err := ssrReadReceipt(dest)
	if errors.Is(err, os.ErrNotExist) && config.Mode != "local" {
		raw, encodeErr := json.Marshal(ssrReceipt{Version: 1, Config: config})
		if encodeErr != nil {
			return encodeErr
		}
		return ssrWrite(dest, SSRReceiptFile, raw)
	}
	if err != nil {
		return err
	}
	if receipt.Config != config {
		return errors.New("Inertia SSR settings changed during the Go build")
	}
	if config.Mode == "local" {
		for _, item := range []struct{ name, hash string }{{"package.json", receipt.SourcePackage}} {
			hash, err := ssrFileHash(root, item.name)
			if err != nil || hash != item.hash {
				return errors.New("frontend package.json changed during the Go build")
			}
		}
		if receipt.SourceLock != "" {
			name, wanted, _ := strings.Cut(receipt.SourceLock, ":")
			for _, dir := range []*os.File{root, dest} {
				hash, err := ssrFileHash(dir, name)
				if err != nil || hash != wanted {
					return errors.New("frontend lockfile changed during the Go build")
				}
			}
		}
		if hash, err := ssrFileHash(dest, "package.json"); err != nil || hash != receipt.SourcePackage {
			return errors.New("release package.json changed during the Go build")
		}
		receipt.Payload, err = ssrPayload(ctx, dest)
		if err != nil {
			return err
		}
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return ssrWrite(dest, SSRReceiptFile, raw)
}

// VerifySSRRelease validates the recorded bundle and artifact-local dependency
// snapshot. Runtime URL changes are allowed when the same enabled bundle is
// available; enabling a release built without SSR requires a deployment first.
func VerifySSRRelease(ctx context.Context, sitePath, release string, config SSRConfig) error {
	root, err := ssrOpenDirectory(sitePath)
	if err != nil {
		return err
	}
	defer root.Close()
	dest, err := ssrCandidate(root, sitePath, release)
	if err != nil {
		return err
	}
	defer dest.Close()
	receipt, err := ssrReadReceipt(dest)
	if errors.Is(err, os.ErrNotExist) && config.Mode != "local" {
		return nil
	}
	if err != nil {
		return err
	}
	if config.Mode != "local" {
		return nil
	}
	if receipt.Config.Mode != "local" || receipt.Payload == "" {
		return errors.New("deploy a fresh Go SSR bundle before enabling the local SSR server")
	}
	actual, err := ssrPayload(ctx, dest)
	if err != nil {
		return err
	}
	if actual != receipt.Payload {
		return errors.New("the Go SSR release payload changed; redeploy before starting it")
	}
	return nil
}

func ssrOpenDirectory(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
func ssrOpen(root *os.File, name string, flags, mode int) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return nil, errors.New("invalid Go SSR asset path")
	}
	fd, err := unix.Openat2(int(root.Fd()), name, &unix.OpenHow{Flags: uint64(flags | unix.O_CLOEXEC | unix.O_NOFOLLOW), Mode: uint64(mode), Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
func ssrCandidate(root *os.File, checkout, candidate string) (*os.File, error) {
	relative, err := filepath.Rel(checkout, candidate)
	if err != nil || !strings.HasPrefix(relative, ".fluxo-go/releases/") || filepath.Dir(relative) != ".fluxo-go/releases" {
		return nil, errors.New("Go SSR candidate must be a managed release")
	}
	return ssrOpen(root, relative, unix.O_RDONLY|unix.O_DIRECTORY, 0)
}
func ssrMakeDirs(root *os.File, path string) (*os.File, error) {
	parent, err := ssrOpen(root, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(path, "/") {
		if err = unix.Mkdirat(int(parent.Fd()), part, 0755); err != nil && !errors.Is(err, unix.EEXIST) {
			parent.Close()
			return nil, err
		}
		next, err := ssrOpen(parent, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = next
	}
	return parent, nil
}
func ssrRegular(file *os.File) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || info.Size() > maxSSRFile {
		return nil, errors.New("SSR assets must be bounded, single-link regular files")
	}
	return info, nil
}
func ssrBundle(dir *os.File) error {
	file, err := ssrOpen(dir, "app.js", unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return errors.New("SSR requires a fresh bootstrap/ssr/app.js")
	}
	defer file.Close()
	info, err := ssrRegular(file)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("SSR requires a nonempty bootstrap/ssr/app.js")
	}
	return nil
}
func ssrWrite(root *os.File, name string, data []byte) error {
	tmp := ".fluxo-ssr-write-" + strconv.Itoa(os.Getpid())
	file, err := ssrOpen(root, tmp, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(int(root.Fd()), tmp, 0)
	_, err = file.Write(data)
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	var before unix.Stat_t
	if err = unix.Fstatat(int(root.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW); err == nil && (before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1) {
		return errors.New("unsafe SSR destination")
	}
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return unix.Renameat(int(root.Fd()), tmp, int(root.Fd()), name)
}
func ssrCopyManifest(source, dest *os.File, name string, required bool) (string, error) {
	file, err := ssrOpen(source, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) && !required {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err := ssrRegular(file); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
	if err != nil || len(data) > 1<<20 {
		return "", errors.New("SSR package metadata exceeds 1 MiB")
	}
	if err := ssrWrite(dest, name, data); err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}
func ssrCopyTree(source, dest *os.File, count *int, total *int64) error {
	entries, err := ssrEntries(source, 10000-*count)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		*count++
		if *count > 10000 {
			return errors.New("SSR asset tree has too many entries")
		}
		if entry.IsDir() {
			child, err := ssrOpen(source, entry.Name(), unix.O_RDONLY|unix.O_DIRECTORY, 0)
			if err != nil {
				return err
			}
			target, err := ssrMakeDirs(dest, entry.Name())
			if err != nil {
				child.Close()
				return err
			}
			err = ssrCopyTree(child, target, count, total)
			child.Close()
			target.Close()
			if err != nil {
				return err
			}
			continue
		}
		file, err := ssrOpen(source, entry.Name(), unix.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		info, err := ssrRegular(file)
		if err != nil {
			file.Close()
			return err
		}
		*total += info.Size()
		if *total > maxSSRTree {
			file.Close()
			return errors.New("SSR assets exceed 1 GiB")
		}
		data, err := io.ReadAll(io.LimitReader(file, maxSSRFile+1))
		file.Close()
		if err != nil {
			return err
		}
		if err = ssrWrite(dest, entry.Name(), data); err != nil {
			return err
		}
	}
	return nil
}
func ssrFileHash(root *os.File, name string) (string, error) {
	file, err := ssrOpen(root, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err := ssrRegular(file); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func ssrReadReceipt(root *os.File) (ssrReceipt, error) {
	var receipt ssrReceipt
	file, err := ssrOpen(root, SSRReceiptFile, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return receipt, err
	}
	defer file.Close()
	if info, err := ssrRegular(file); err != nil || info.Size() > 8192 {
		return receipt, errors.New("invalid Go SSR release receipt")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 8193))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&receipt); err != nil {
		return receipt, err
	}
	if receipt.Version != 1 || decoder.Decode(new(any)) != io.EOF {
		return receipt, errors.New("invalid Go SSR release receipt")
	}
	return receipt, nil
}
func ssrPayload(ctx context.Context, root *os.File) (string, error) {
	bundle, err := ssrOpen(root, "bootstrap/ssr", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return "", err
	}
	defer bundle.Close()
	if err := ssrBundle(bundle); err != nil {
		return "", err
	}
	launcher, err := ssrOpen(root, SSRListenerFile, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(launcher, 16<<10))
	launcher.Close()
	if err != nil || string(raw) != SSRListener {
		return "", errors.New("Go SSR listener adapter changed")
	}
	h := sha256.New()
	count, total := 0, int64(0)
	for _, name := range []string{"bootstrap/ssr", "node_modules", "package.json", "package-lock.json", "npm-shrinkwrap.json", SSRListenerFile} {
		var stat unix.Stat_t
		err := unix.Fstatat(int(root.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) && (name == "package-lock.json" || name == "npm-shrinkwrap.json") {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("SSR runtime dependency snapshot is incomplete: %w", err)
		}
		if err := ssrHashEntry(ctx, root, h, name, &count, &total); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func ssrHashEntry(ctx context.Context, root *os.File, h io.Writer, name string, count *int, total *int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	*count++
	if *count > 100000 {
		return errors.New("SSR payload has too many entries")
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(int(root.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	size := stat.Size
	if stat.Mode&unix.S_IFMT == unix.S_IFDIR {
		size = 0
	}
	fmt.Fprintf(h, "%d:%s:%o:%d\n", len(name), name, stat.Mode, size)
	if stat.Mode&unix.S_IFMT == unix.S_IFLNK {
		if !strings.HasPrefix(name, "node_modules/") {
			return errors.New("SSR release links must stay inside node_modules")
		}
		target := make([]byte, 4097)
		n, err := unix.Readlinkat(int(root.Fd()), name, target)
		if err != nil || n >= len(target) {
			return errors.New("invalid SSR dependency link")
		}
		resolved := filepath.Clean(filepath.Join(filepath.Dir(name), string(target[:n])))
		if filepath.IsAbs(string(target[:n])) || !strings.HasPrefix(resolved, "node_modules/") {
			return errors.New("SSR dependency link leaves its snapshot")
		}
		file, err := ssrOpen(root, resolved, unix.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		file.Close()
		_, err = h.Write(target[:n])
		return err
	}
	file, err := ssrOpen(root, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		entries, err := ssrEntries(file, 100000-*count)
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if err := ssrHashEntry(ctx, root, h, filepath.Join(name, entry.Name()), count, total); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err := ssrRegular(file); err != nil {
		return err
	}
	*total += info.Size()
	if *total > maxSSRTree {
		return errors.New("SSR runtime snapshot exceeds 1 GiB")
	}
	buffer := make([]byte, 32<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := file.Read(buffer)
		if n > 0 {
			if _, writeErr := h.Write(buffer[:n]); writeErr != nil {
				return writeErr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func ssrEntries(dir *os.File, remaining int) ([]os.DirEntry, error) {
	var entries []os.DirEntry
	for {
		batch, err := dir.ReadDir(64)
		if len(entries)+len(batch) > remaining {
			return nil, errors.New("SSR tree has too many entries")
		}
		entries = append(entries, batch...)
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
