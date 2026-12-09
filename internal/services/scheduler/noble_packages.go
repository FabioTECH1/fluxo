package scheduler

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/services/packages"
	"fluxo/internal/syscmd"
)

//go:embed noble_packages_archive.py
var nobleArchiveProgram string

var ErrNoblePackageEvidenceNeeded = errors.New("Scheduler needs Ubuntu archive evidence for this package revision")

const nobleEvidenceDir = "/var/lib/fluxo"
const nobleArchiveLimit = 32 << 20

type noblePackageFamily struct {
	source, line string
	first, last  int
	required     []string
	optional     []string
}

// Each family stays within one reviewed Noble maintenance line. Every member
// must match the same version. Later revisions require evidence for every
// installed member, including the packages that supply PID 1 and NSS.
var noblePackageFamilies = []noblePackageFamily{
	{source: "glibc", line: "2.39-0ubuntu8.", first: 12, last: 13, required: []string{"libc6"}},
	{source: "pam", line: "1.5.3-5ubuntu5.", first: 7, last: 7, required: []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
	{source: "libcap2", line: "1:2.66-5ubuntu2.", first: 4, last: 4, required: []string{"libcap2", "libpam-cap"}},
	{source: "libselinux", line: "3.5-2ubuntu2.", first: 1, last: 1, required: []string{"libselinux1"}},
	{source: "systemd", line: "255.4-1ubuntu8.", first: 18, last: 19, required: []string{"libnss-systemd", "libpam-systemd"},
		optional: []string{"systemd", "libsystemd-shared", "libsystemd0", "libudev1"}},
}

type noblePackageUpdate struct {
	Source  string `json:"source"`
	Version string `json:"version"`
}

func noblePackageUpdates(installed map[string]string) (map[string]noblePackageUpdate, error) {
	var updates map[string]noblePackageUpdate
	for _, family := range noblePackageFamilies {
		version := installed[family.required[0]]
		revision, ok := strings.CutPrefix(version, family.line)
		n, err := strconv.Atoi(revision)
		if !ok || err != nil || n < family.first || n > 9999 || strconv.Itoa(n) != revision {
			return nil, fmt.Errorf("Scheduler requires the Ubuntu 24.04 %s maintenance line %s%d or later within that line, found %q",
				family.source, family.line, family.first, version)
		}
		for _, name := range family.required {
			if installed[name] != version {
				return nil, fmt.Errorf("Scheduler requires matching Ubuntu %s package versions: %s differs from %s", family.source, name, version)
			}
		}
		for _, name := range family.optional {
			actual, present := installed[name]
			if present && actual != version {
				return nil, fmt.Errorf("Scheduler requires matching Ubuntu %s package versions: %s differs from %s", family.source, name, version)
			}
		}
		if n > family.last {
			if updates == nil {
				updates = map[string]noblePackageUpdate{}
			}
			for _, names := range [][]string{family.required, family.optional} {
				for _, name := range names {
					if _, present := installed[name]; present {
						updates[name] = noblePackageUpdate{Source: family.source, Version: version}
					}
				}
			}
		}
	}
	return updates, nil
}

type noblePackageEvidence struct {
	Package      string `json:"package"`
	Architecture string `json:"architecture"`
	Version      string `json:"version"`
	Archive      string `json:"archive_sha256"`
	Manifest     string `json:"manifest_sha256"`
}

func nobleEvidencePath(name, arch, version string) string {
	return filepath.Join(nobleEvidenceDir, "scheduler-noble-"+name+"-"+arch+"-"+strings.ReplaceAll(version, ":", "_")+".json")
}

func requireNoblePackageEvidence(path, name, arch, version string, manifest []byte) error {
	raw, _, err := readLoaderProtectedFile(path, 4096)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s %s", ErrNoblePackageEvidenceNeeded, name, version)
	}
	if err != nil {
		return err
	}
	var proof noblePackageEvidence
	if err = json.Unmarshal(raw, &proof); err != nil || proof.Package != name || proof.Architecture != arch || proof.Version != version ||
		!loaderDigestValid(proof.Archive) || proof.Manifest != hashBytes(manifest) {
		return fmt.Errorf("Scheduler archive evidence disagrees with the installed %s package manifest", name)
	}
	return nil
}

// PrepareNoblePackageEvidence is called by the installer while it owns lifecycle admission.
func PrepareNoblePackageEvidence(ctx context.Context, dataDir string) error {
	release, err := packages.Acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	releaseNative, err := packages.NativeDPKG(ctx)
	if err != nil {
		return err
	}
	defer releaseNative()
	return PrepareNoblePackageEvidenceLocked(ctx, dataDir)
}

// PrepareNoblePackageEvidenceLocked runs under the existing lifecycle, package
// and native dpkg exclusion. Cron processes only read the protected evidence.
func PrepareNoblePackageEvidenceLocked(ctx context.Context, dataDir string) error {
	if dataDir != nobleEvidenceDir || os.Geteuid() != 0 {
		return errors.New("Scheduler package qualification requires the installed root scope")
	}
	p := &pamCandidateInspection{observed: map[string]pamCandidateObservation{}, report: pamCandidateReport{Files: map[string]string{}}}
	osRelease, err := p.read("/usr/lib/os-release", 16<<10)
	if err != nil {
		return err
	}
	var ubuntu, noble bool
	for _, line := range strings.Split(string(osRelease), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "ID":
			ubuntu = strings.Trim(value, `"`) == "ubuntu"
		case "VERSION_CODENAME":
			noble = strings.Trim(value, `"`) == "noble"
		}
	}
	if !ubuntu || !noble {
		return nil
	}
	arch, err := nativePAMArchitecture()
	if err != nil {
		return err
	}
	raw, err := p.read("/var/lib/dpkg/status", 32<<20)
	if err != nil {
		return err
	}
	installed, err := pamInstalledFor(arch, raw)
	if err != nil {
		return err
	}
	updates, err := noblePackageUpdates(installed)
	if err != nil {
		// Unsupported package families confer no new evidence. Full profile
		// qualification reports the exact error when a provider needs them.
		return nil
	}
	manifests := make(map[string][]byte, len(updates))
	for name, update := range updates {
		manifest, err := p.vendorManifest(name, arch.name)
		if err != nil {
			return err
		}
		path := nobleEvidencePath(name, arch.name, update.Version)
		err = requireNoblePackageEvidence(path, name, arch.name, update.Version, manifest)
		switch {
		case err == nil:
			delete(updates, name)
		case errors.Is(err, ErrNoblePackageEvidenceNeeded):
			manifests[name] = manifest
		default:
			return err
		}
	}
	if len(updates) == 0 {
		return nil
	}
	if err = (rootLoaderFilePolicy{}).trustDirectory(dataDir); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	records, err := signedNobleArchiveRecords(ctx, arch.name, updates)
	if err != nil {
		return err
	}
	client := &http.Client{
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	for _, name := range slices.Sorted(maps.Keys(updates)) {
		update := updates[name]
		manifest := manifests[name]
		record := records[name]
		if err = verifyNobleArchiveManifest(ctx, client, arch.name, update.archivePath(name, arch.name), record, manifest); err != nil {
			return fmt.Errorf("qualify Ubuntu package %s %s: %w", name, update.Version, err)
		}
		if err = p.revalidate(); err != nil {
			return err
		}
		raw, err := json.Marshal(noblePackageEvidence{
			Package: name, Architecture: arch.name, Version: update.Version,
			Archive: record.SHA256, Manifest: hashBytes(manifest),
		})
		if err != nil {
			return err
		}
		if err = createLoaderArchiveNoReplace(nobleEvidencePath(name, arch.name, update.Version), raw); err != nil {
			return err
		}
	}
	return nil
}

func (u noblePackageUpdate) archivePath(name, arch string) string {
	bucket := u.Source[:1]
	if strings.HasPrefix(u.Source, "lib") {
		bucket = u.Source[:4]
	}
	version := u.Version
	if _, noEpoch, ok := strings.Cut(version, ":"); ok {
		version = noEpoch
	}
	return fmt.Sprintf("pool/main/%s/%s/%s_%s_%s.deb", bucket, u.Source, name, version, arch)
}

type nobleArchiveRecord struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func signedNobleArchiveRecords(ctx context.Context, arch string, updates map[string]noblePackageUpdate) (map[string]nobleArchiveRecord, error) {
	body, err := json.Marshal(updates)
	if err != nil {
		return nil, err
	}
	output := boundedNobleOutput{limit: 4096}
	program := packages.UbuntuArchiveProvenance + "\n" + nobleArchiveProgram
	if err = syscmd.RunMaintenance(ctx, string(body), &output, nil, "/usr/bin/python3", "-I", "-c", program, arch); err != nil {
		return nil, fmt.Errorf("verify signed Ubuntu package indexes: %w: %s", err, strings.TrimSpace(output.buf.String()))
	}
	var records map[string]nobleArchiveRecord
	if err = json.Unmarshal(output.buf.Bytes(), &records); err != nil || len(records) != len(updates) {
		return nil, errors.New("incomplete signed Ubuntu package archive records")
	}
	for name := range updates {
		record := records[name]
		if !loaderDigestValid(record.SHA256) || record.Size < 1 || record.Size > nobleArchiveLimit {
			return nil, fmt.Errorf("invalid signed Ubuntu archive record for %s", name)
		}
	}
	return records, nil
}

func verifyNobleArchiveManifest(ctx context.Context, client *http.Client, arch, path string, record nobleArchiveRecord, manifest []byte) error {
	archive, err := fetchNobleArchive(ctx, client, arch, path, record)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	output := boundedNobleOutput{limit: 4 << 20}
	if err = syscmd.RunMaintenance(ctx, "", &output, nil, "/usr/bin/dpkg-deb", "--ctrl-tarfile", archive); err != nil {
		return errors.New("could not read authenticated Ubuntu package archive metadata")
	}
	vendorManifest, err := nobleArchiveManifest(output.buf.Bytes())
	if err != nil {
		return err
	}
	if !bytes.Equal(manifest, vendorManifest) {
		return errors.New("installed package manifest differs from the authenticated Ubuntu archive")
	}
	return nil
}

func fetchNobleArchive(ctx context.Context, client *http.Client, arch, path string, record nobleArchiveRecord) (string, error) {
	bases := []string{"https://archive.ubuntu.com/ubuntu/", "https://security.ubuntu.com/ubuntu/"}
	if arch == "arm64" {
		bases = []string{"https://ports.ubuntu.com/ubuntu-ports/"}
	}
	for _, base := range bases {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return "", err
		}
		response, err := client.Do(request)
		if err != nil {
			return "", fmt.Errorf("download signed-index Ubuntu archive: %w", err)
		}
		if response.StatusCode == http.StatusNotFound {
			response.Body.Close()
			continue
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK || (response.ContentLength >= 0 && response.ContentLength != record.Size) {
			return "", errors.New("Ubuntu archive response differs from the signed package index")
		}
		file, err := os.CreateTemp(nobleEvidenceDir, ".scheduler-ubuntu-*.deb")
		if err != nil {
			return "", err
		}
		sha := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(file, sha), io.LimitReader(response.Body, record.Size+1))
		closeErr := file.Close()
		if err = errors.Join(copyErr, closeErr); err != nil {
			os.Remove(file.Name())
			return "", fmt.Errorf("read Ubuntu package archive: %w", err)
		}
		if written != record.Size || hex.EncodeToString(sha.Sum(nil)) != record.SHA256 {
			os.Remove(file.Name())
			return "", errors.New("Ubuntu archive differs from its signed size or SHA-256")
		}
		return file.Name(), nil
	}
	return "", errors.New("Ubuntu archive is unavailable for the installed revision")
}

func nobleArchiveManifest(raw []byte) ([]byte, error) {
	reader := tar.NewReader(bytes.NewReader(raw))
	var manifest []byte
	for {
		header, err := reader.Next()
		if err == io.EOF && manifest != nil {
			return manifest, nil
		}
		if err != nil {
			return nil, errors.New("authenticated Ubuntu package has no readable manifest")
		}
		if strings.TrimPrefix(header.Name, "./") != "md5sums" {
			continue
		}
		if manifest != nil || header.Typeflag != tar.TypeReg || header.Size < 1 || header.Size > 1<<20 {
			return nil, errors.New("invalid authenticated Ubuntu package manifest")
		}
		manifest, err = io.ReadAll(reader)
		if err != nil {
			return nil, err
		}
	}
}

type boundedNobleOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedNobleOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errors.New("Ubuntu archive inspection exceeded its output limit")
	}
	return b.buf.Write(p)
}
