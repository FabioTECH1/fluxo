package laravelrust

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/sha256"
	_ "crypto/sha512"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fluxo/internal/installdiag"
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
	"github.com/google/uuid"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/crypto/openpgp"
	"golang.org/x/crypto/openpgp/armor"
	"golang.org/x/crypto/openpgp/packet"
	"golang.org/x/sys/unix"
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
	Date                            string
	Payload                         []PayloadFile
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
		return installdiag.HTTP(fmt.Errorf("Rust distribution download unavailable (%d)", response.StatusCode), response.StatusCode)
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
	return verifyReleaseSignature(keys, data, signature, time.Now())

}

func verifyReleaseSignature(keys openpgp.EntityList, data io.Reader, signature []byte, now time.Time) error {
	if err := signatureEnvelope(signature); err != nil {
		return err
	}
	block, err := armor.Decode(bytes.NewReader(signature))
	if err != nil || block.Type != "PGP SIGNATURE" {
		return errors.New("invalid Rust detached signature")
	}
	raw, err := io.ReadAll(io.LimitReader(block.Body, (16<<10)+1))
	if err != nil || len(raw) > 16<<10 {
		return errors.New("invalid Rust detached signature body")
	}
	return verifySignaturePacket(keys, data, raw, now)
}

func signatureEnvelope(signature []byte) error {
	const begin = "-----BEGIN PGP SIGNATURE-----"
	const end = "-----END PGP SIGNATURE-----"
	if len(signature) > 16<<10 {
		return errors.New("Rust detached signature exceeds its envelope limit")
	}
	normalized := strings.ReplaceAll(string(signature), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(normalized, "\n"), "\n")
	if len(lines) < 5 || lines[0] != begin || lines[1] != "" || lines[len(lines)-1] != end {
		return errors.New("Rust release requires one complete detached signature envelope")
	}
	checksum := lines[len(lines)-2]
	if len(checksum) != 5 || checksum[0] != '=' {
		return errors.New("Rust detached signature requires its armored checksum")
	}
	if _, err := base64.StdEncoding.Strict().DecodeString(checksum[1:]); err != nil {
		return errors.New("invalid Rust detached signature checksum")
	}
	body := lines[2 : len(lines)-2]
	for index, line := range body {
		if len(line) == 0 || len(line) > 76 || len(line)%4 != 0 ||
			strings.ContainsRune(line, '\r') || index != len(body)-1 && strings.ContainsRune(line, '=') {
			return errors.New("invalid Rust detached signature body line")
		}
		if _, err := base64.StdEncoding.Strict().DecodeString(line); err != nil {
			return errors.New("invalid Rust detached signature body encoding")
		}
	}
	return nil
}

func verifySignaturePacket(keys openpgp.EntityList, data io.Reader, raw []byte, now time.Time) error {
	if !completeSignaturePacket(raw) {
		return errors.New("invalid or incomplete Rust detached signature packet")
	}
	reader := bytes.NewReader(raw)
	value, err := packet.Read(reader)
	if err != nil {
		return err
	}
	sig, ok := value.(*packet.Signature)
	if !ok || sig.SigType != packet.SigTypeBinary || sig.IssuerKeyId == nil ||
		(sig.Hash != crypto.SHA256 && sig.Hash != crypto.SHA384 && sig.Hash != crypto.SHA512) {
		return errors.New("unsupported Rust detached signature")
	}
	if reader.Len() != 0 {
		return errors.New("Rust release signature must contain exactly one packet")
	}
	if sig.CreationTime.IsZero() || sig.CreationTime.After(now) || expired(now, sig.CreationTime, sig.SigLifetimeSecs) {
		return errors.New("Rust release signature is expired or not yet valid")
	}
	signers := keys.KeysByIdUsage(*sig.IssuerKeyId, packet.KeyFlagSign)
	if len(signers) != 1 {
		return errors.New("Rust release signature has an unknown or revoked signer")
	}
	signer := signers[0]
	if !validSigningKey(signer, now, sig.CreationTime) {
		return errors.New("Rust release signing key is expired, revoked or not yet valid")
	}
	hash := sig.Hash.New()
	if _, err := io.Copy(hash, data); err != nil {
		return err
	}
	if err := signer.PublicKey.VerifySignature(hash, sig); err != nil {
		return fmt.Errorf("Rust release signature verification failed: %w", err)
	}
	return nil
}

// The OpenPGP reader buffers a packet before parsing its MPIs. Checking its
// outer reader afterward cannot establish consumption inside the packet body.
func completeSignaturePacket(raw []byte) bool {
	const signatureTag = 2
	if len(raw) < 2 || raw[0]&0x80 == 0 {
		return false
	}
	tag := raw[0]
	body := raw[1:]
	var length int64
	if tag&0x40 == 0 {
		if (tag>>2)&15 != signatureTag || tag&3 == 3 {
			return false
		}
		lengthBytes := 1 << (tag & 3)
		if len(body) < lengthBytes {
			return false
		}
		for _, octet := range body[:lengthBytes] {
			length = length<<8 | int64(octet)
		}
		body = body[lengthBytes:]
	} else {
		if tag&63 != signatureTag {
			return false
		}
		first := body[0]
		body = body[1:]
		switch {
		case first < 192:
			length = int64(first)
		case first < 224 && len(body) >= 1:
			length = (int64(first)-192)<<8 + int64(body[0]) + 192
			body = body[1:]
		case first == 255 && len(body) >= 4:
			length = int64(binary.BigEndian.Uint32(body))
			body = body[4:]
		default:
			return false
		}
	}
	if length != int64(len(body)) || len(body) < 4 || body[0] != 4 {
		return false
	}
	count := 1
	switch packet.PublicKeyAlgorithm(body[2]) {
	case packet.PubKeyAlgoRSA, packet.PubKeyAlgoRSASignOnly:
	case packet.PubKeyAlgoDSA, packet.PubKeyAlgoECDSA:
		count = 2
	default:
		return false
	}
	body = body[4:]
	for range 2 {
		if len(body) < 2 {
			return false
		}
		size := int(binary.BigEndian.Uint16(body))
		if size > len(body)-2 {
			return false
		}
		body = body[2+size:]
	}
	if len(body) < 2 {
		return false
	}
	body = body[2:] // signed hash prefix
	for range count {
		if len(body) < 2 {
			return false
		}
		bitLength := int(binary.BigEndian.Uint16(body))
		size := (bitLength + 7) / 8
		if size == 0 || size > len(body)-2 {
			return false
		}
		body = body[2+size:]
	}
	return len(body) == 0
}

func expired(now, start time.Time, lifetime *uint32) bool {
	return lifetime != nil && *lifetime != 0 && !now.Before(start.Add(time.Duration(*lifetime)*time.Second))
}

func validSigningKey(key openpgp.Key, now, signed time.Time) bool {
	if key.PublicKey.CreationTime.After(signed) || len(key.Entity.Revocations) > 0 ||
		key.SelfSignature.SigType == packet.SigTypeSubkeyRevocation ||
		key.SelfSignature.RevocationReason != nil || key.SelfSignature.CreationTime.After(signed) ||
		expired(now, key.PublicKey.CreationTime, key.SelfSignature.KeyLifetimeSecs) ||
		expired(now, key.SelfSignature.CreationTime, key.SelfSignature.SigLifetimeSecs) {
		return false
	}
	// A subkey cannot outlive its primary identity.
	for _, primary := range (openpgp.EntityList{key.Entity}).KeysById(key.Entity.PrimaryKey.KeyId) {
		if primary.PublicKey == key.Entity.PrimaryKey && !primary.PublicKey.CreationTime.After(signed) &&
			!primary.SelfSignature.CreationTime.After(signed) && primary.SelfSignature.RevocationReason == nil &&
			!expired(now, primary.PublicKey.CreationTime, primary.SelfSignature.KeyLifetimeSecs) &&
			!expired(now, primary.SelfSignature.CreationTime, primary.SelfSignature.SigLifetimeSecs) {
			return true
		}
	}
	return false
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
	result := Distribution{Version: version, Target: target, CargoVersion: version, Date: manifest.Date}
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
	if !ok || !info.IsDir() || stat.Uid != 0 || UnsafeManagedMode(info.Mode()) {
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
		if dir == "/opt/fluxo" || dir == CompilerRoot {
			// Also settle a parent sync from a previously interrupted creation.
			if err := SyncDirectory(filepath.Dir(dir)); err != nil {
				return err
			}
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

func checkDistribution(distribution Distribution) error {
	native, _, err := HostTarget()
	if err != nil || !ValidVersion(distribution.Version) || distribution.CargoVersion != distribution.Version ||
		distribution.Target != native || !releaseDate.MatchString(distribution.Date) ||
		!digestValid(distribution.ManifestSHA256) || len(distribution.Components) != 3 {
		return errors.New("invalid reviewed Rust distribution")
	}
	for i, name := range []string{"rustc", "cargo", "rust-std"} {
		part := distribution.Components[i]
		expected := distHost + distribution.Date + "/" + name + "-" + distribution.Version + "-" + native + ".tar.gz"
		if part.Name != name || part.URL != expected || !digestValid(part.SHA256) {
			return errors.New("invalid reviewed Rust component")
		}
	}
	return nil
}

const bootstrapOperation = "7ad19c9a-078d-43b9-b774-276c2fb9ba13"

func InstallDistribution(ctx context.Context, distribution Distribution, verify func() error) error {
	if err := verify(); err != nil {
		return err
	}
	// The stopped-panel installer has its lease; retain a separate durable file
	// for its owned stage because the new panel database may not exist yet.
	path := filepath.Join(CompilerRoot, ".bootstrap-stage.json")
	if err := ensureCompilerRoot(); err != nil {
		return err
	}
	root, err := os.OpenRoot(CompilerRoot)
	if err != nil {
		return err
	}
	raw, readErr := readRegular(root, ".bootstrap-stage.json", 1024)
	if readErr == nil {
		info, err := root.Lstat(".bootstrap-stage.json")
		if err != nil {
			root.Close()
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || st.Nlink != 1 || UnsafeManagedMode(info.Mode()) || info.Mode().Perm() != 0600 {
			root.Close()
			return errors.New("unsafe Rust installer stage journal")
		}
	}
	root.Close()
	if readErr == nil {
		var expected Identity
		if json.Unmarshal(raw, &expected) != nil {
			return errors.New("invalid Rust installer stage journal")
		}
		if err := CleanupStage(bootstrapOperation, expected); err != nil {
			return err
		}
		published, err := PublishedStage(ctx, distribution.Version, distribution.ManifestSHA256, expected)
		if err != nil {
			return err
		}
		if published {
			return settleBootstrapJournal(path)
		}
	} else if !os.IsNotExist(readErr) {
		return readErr
	} else if existing, err := Installation(distribution.Version); err == nil {
		if existing.ManifestSHA256 != distribution.ManifestSHA256 {
			return errors.New("existing Rust compiler does not match the pinned release receipt")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := WriteStageReceipt(path, Identity{}); err != nil {
		return err
	}
	identity, err := StageDistribution(ctx, distribution, bootstrapOperation, func(identity Identity) error { return WriteStageReceipt(path, identity) }, verify)
	if err != nil {
		if cleanup := CleanupStage(bootstrapOperation, identity); cleanup != nil {
			return errors.Join(err, cleanup)
		}
	}
	return errors.Join(err, settleBootstrapJournal(path))
}

func settleBootstrapJournal(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return SyncDirectory(CompilerRoot)
}

func WriteStageReceipt(path string, identity Identity) error {
	file, err := os.CreateTemp(CompilerRoot, ".receipt-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(json.NewEncoder(file).Encode(identity), file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return SyncDirectory(CompilerRoot)
}

func CleanupStage(operation string, expected Identity) error {
	if uuid.Validate(operation) != nil {
		return errors.New("invalid Rust stage operation")
	}
	name := ".install-" + operation
	if expected.Inode == 0 {
		return unboundStageAbsent(filepath.Join(CompilerRoot, name))
	}
	return RemoveOwnedTree(name, expected)
}

func unboundStageAbsent(path string) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("unbound Rust staging directory was preserved for review")
}

func PublishedStage(ctx context.Context, version, manifest string, expected Identity) (bool, error) {
	receipt, err := Installation(version)
	if os.IsNotExist(err) {
		if _, statErr := os.Lstat(filepath.Join(CompilerRoot, version)); os.IsNotExist(statErr) {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	identity, err := TreeIdentity(version)
	if err != nil {
		return false, err
	}
	if !stageMatches(identity, expected) || receipt.ManifestSHA256 != manifest {
		return false, errors.New("published Rust compiler does not match the recorded stage")
	}
	if err := Ready(ctx, version); err != nil {
		return false, err
	}
	return true, SyncDirectory(CompilerRoot)
}

func stageMatches(published, staged Identity) bool {
	return staged.Inode != 0 && published.Device == staged.Device && published.Inode == staged.Inode
}

func StageDistribution(ctx context.Context, distribution Distribution, operation string, bind func(Identity) error, verify ...func() error) (Identity, error) {
	var identity Identity
	if err := checkDistribution(distribution); err != nil {
		return identity, err
	}
	if uuid.Validate(operation) != nil {
		return identity, errors.New("invalid Rust stage operation")
	}
	if err := ensureCompilerRoot(); err != nil {
		return identity, err
	}
	destination := filepath.Join(CompilerRoot, distribution.Version)
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		return identity, errors.New("Rust toolchain destination already exists")
	}
	stage := filepath.Join(CompilerRoot, ".install-"+operation)
	if err := os.Mkdir(stage, 0700); err != nil {
		return identity, err
	}
	identity, err := directoryIdentity(stage)
	if err != nil {
		return identity, err
	}
	if err := bind(identity); err != nil {
		return identity, errors.Join(err, CleanupStage(operation, identity))
	}
	if err := SyncDirectory(CompilerRoot); err != nil {
		return identity, err
	}
	for _, part := range distribution.Components {
		if err := installComponent(ctx, stage, distribution, part); err != nil {
			return identity, fmt.Errorf("install Rust %s: %w", part.Name, err)
		}
	}
	distribution.Payload, err = managedPayload(ctx, stage, 0, true)
	if err != nil {
		return identity, err
	}
	if err := checkReceipt(distribution); err != nil {
		return identity, err
	}
	if err := os.Chmod(stage, 0755); err != nil {
		return identity, err
	}
	if err := inspectCompiler(ctx, stage, distribution.Version, distribution.Target); err != nil {
		return identity, err
	}
	receipt, err := os.OpenFile(filepath.Join(stage, "fluxo-release.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return identity, err
	}
	err = errors.Join(json.NewEncoder(receipt).Encode(distribution), receipt.Sync(), receipt.Close())
	if err != nil {
		return identity, err
	}
	if err := SyncDirectory(stage); err != nil {
		return identity, err
	}
	if err := ctx.Err(); err != nil {
		return identity, err
	}
	for _, check := range verify {
		if err := check(); err != nil {
			return identity, err
		}
	}
	current, err := directoryIdentity(stage)
	if err != nil || current != identity {
		return identity, errors.New("Rust compiler staging directory changed before publication")
	}
	if err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE); err != nil {
		return identity, err
	}
	return identity, SyncDirectory(CompilerRoot)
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
		return installdiag.At(errors.New("Rust archive checksum does not match the signed manifest"), "", "checksum_mismatch")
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
	return extractComponentLimit(ctx, archive, stage, prefix, 2<<30)
}

func extractComponentLimit(ctx context.Context, archive io.Reader, stage, prefix string, limit int64) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer gz.Close()
	bounded := &io.LimitedReader{R: cancelReader{ctx, gz}, N: limit + 1}
	physical := &physicalTarStream{source: bounded}
	tr := tar.NewReader(physical)
	selected := map[string]bool{}
	directories := map[string]bool{}
	var inventory []byte
	var logical int64
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if !physical.complete {
				return errors.New("Rust archive did not contain a complete tar terminator")
			}
			break
		}
		if err != nil {
			return err
		}
		count++
		logical += header.Size
		if count > 20000 || logical > limit || bounded.N <= 1 {
			return errors.New("Rust archive exceeded expanded limits")
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !filepath.IsLocal(name) || path.Clean(name) != name || header.Size > 512<<20 ||
			(header.Typeflag != tar.TypeDir && header.Typeflag != tar.TypeReg) {
			return errors.New("unsafe Rust archive entry")
		}
		for key := range header.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return errors.New("sparse Rust archive entry")
			}
		}
		rel, ok := strings.CutPrefix(name, prefix)
		if header.Typeflag == tar.TypeDir {
			if ok {
				directories[rel] = true
			}
			continue
		}
		if !ok {
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return err
			}
			continue
		}
		if rel == "manifest.in" {
			if inventory != nil || header.Size > 1<<20 {
				return errors.New("invalid Rust component inventory")
			}
			inventory, err = io.ReadAll(tr)
			if err != nil {
				return err
			}
			continue
		}
		if !payloadPath(rel) {
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return err
			}
			continue
		}
		if selected[rel] {
			return errors.New("duplicate Rust payload")
		}
		selected[rel] = true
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
		_, err = io.Copy(file, tr)
		if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	// Only tar block padding may follow the terminator. Reading through the
	// gzip trailer also verifies the checksum and the total expansion limit.
	extra, err := io.Copy(tarPadding{}, bounded)
	if err != nil {
		return err
	}
	if bounded.N <= 1 || len(selected) == 0 || extra%512 != 0 {
		return errors.New("Rust archive truncated or missing payload")
	}
	return checkComponentInventory(inventory, selected, directories)
}

type tarPadding struct{}

func (tarPadding) Write(data []byte) (int, error) {
	for _, value := range data {
		if value != 0 {
			return 0, errors.New("Rust archive contains data after its tar terminator")
		}
	}
	return len(data), nil
}

func checkComponentInventory(data []byte, files, directories map[string]bool) error {
	if len(data) == 0 {
		return errors.New("Rust archive has no component inventory")
	}
	covered := map[string]bool{}
	declared := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		kind, name, ok := strings.Cut(line, ":")
		if !ok || !filepath.IsLocal(name) || path.Clean(name) != name || (kind != "file" && kind != "dir") || declared[name] {
			return errors.New("invalid Rust component inventory entry")
		}
		declared[name] = true
		if !payloadPath(name) && name != "bin" && name != "lib" && name != "libexec" {
			continue
		}
		if kind == "file" {
			if !files[name] {
				return fmt.Errorf("Rust archive is missing %s", name)
			}
			covered[name] = true
			continue
		}
		found := false
		for file := range files {
			if strings.HasPrefix(file, name+"/") {
				covered[file] = true
				found = true
			}
		}
		if !found || !directories[name] {
			return fmt.Errorf("Rust archive is missing directory %s", name)
		}
	}
	if len(covered) != len(files) {
		return errors.New("Rust archive contains unlisted runtime payload")
	}
	return nil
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
		if !ok || stat.Uid != 0 || !info.Mode().IsRegular() || UnsafeManagedMode(info.Mode()) || info.Mode().Perm()&0111 != 0111 {
			return errors.New("unsafe managed Rust compiler file")
		}
		handle, err := os.OpenFile(bin, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		observed, statErr := handle.Stat()
		capErr := rejectFileCapabilities(handle, unix.Fgetxattr)
		handle.Close()
		if statErr != nil || capErr != nil || !sameFileState(info, observed) {
			return errors.Join(errors.New("unsafe Rust compiler probe identity"), statErr, capErr)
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
