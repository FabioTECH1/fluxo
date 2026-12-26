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

//go:embed ubuntu_packages_archive.py
var ubuntuArchiveProgram string

var ErrUbuntuPackageEvidenceNeeded = errors.New("Scheduler needs Ubuntu archive evidence for this package revision")

// UbuntuPackageEvidencePending identifies a missing receipt for an eligible
// revision. Do not retry joined failures that may also carry a hard refusal.
func UbuntuPackageEvidencePending(err error) bool {
	for err != nil {
		if err == ErrUbuntuPackageEvidenceNeeded {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

const ubuntuEvidenceDir = "/var/lib/fluxo"
const ubuntuArchiveLimit = 32 << 20

type ubuntuPackageFamily struct {
	source, line string
	first, last  int
	required     []string
	optional     []string
}

// Additional package lines used by the reviewed Ubuntu loader profiles.
var ubuntuPackageFamilies = map[string][]ubuntuPackageFamily{
	"jammy": {
		{source: "pam", line: "1.4.0-11ubuntu2.", first: 8, last: 8, required: []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
		{source: "libcap2", line: "1:2.44-1ubuntu0.22.04.", first: 3, last: 3, required: []string{"libcap2", "libpam-cap"}},
	},
	"noble": {
		{source: "glibc", line: "2.39-0ubuntu8.", first: 12, last: 13, required: []string{"libc6"}},
		{source: "pam", line: "1.5.3-5ubuntu5.", first: 7, last: 7, required: []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
		{source: "libcap2", line: "1:2.66-5ubuntu2.", first: 4, last: 4, required: []string{"libcap2", "libpam-cap"}},
		{source: "libselinux", line: "3.5-2ubuntu2.", first: 1, last: 1, required: []string{"libselinux1"}},
	},
	"resolute": {
		{source: "pam", line: "1.7.0-5ubuntu3.", first: 2, last: 2, required: []string{"libpam0g", "libpam-modules", "libpam-modules-bin"}},
		{source: "libcap2", line: "1:2.75-10ubuntu", first: 2, last: 2, required: []string{"libcap2", "libpam-cap"}},
	},
}

// Only the final Ubuntu packaging revision may advance without a new review.
// A change to the upstream point version can also change the loader profile.
const resoluteSystemd2599Line = "259.9-0ubuntu0."

func systemdFamily(series, version string) (ubuntuPackageFamily, error) {
	f := ubuntuPackageFamily{source: "systemd", required: []string{"libnss-systemd", "libpam-systemd"},
		optional: []string{"systemd", "libsystemd-shared", "libsystemd0", "libudev1"}}
	switch series {
	case "jammy":
		f.line, f.first, f.last = "249.11-0ubuntu3.", 23, 23
	case "noble":
		f.line, f.first, f.last = "255.4-1ubuntu8.", 18, 19
	case "resolute":
		if strings.HasPrefix(version, resoluteSystemd2599Line) {
			f.line, f.first, f.last = resoluteSystemd2599Line, 1, 1
		} else {
			f.line, f.first, f.last = "259.5-0ubuntu3.", 4, 4
		}
	default:
		return ubuntuPackageFamily{}, errors.New("unsupported Ubuntu scheduler series")
	}
	// Retain the old package sets for previously reviewed installations.
	// Require the full native set for newly admitted Jammy and Resolute
	// revisions. Jammy still bundles libsystemd-shared in systemd.
	if n, valid := f.revision(version); valid && series != "noble" && (n > f.last || f.line == resoluteSystemd2599Line) {
		f.required = append(f.required, "systemd", "libsystemd0", "libudev1")
		if series == "jammy" {
			f.optional = []string{"libsystemd-shared"}
		} else {
			f.required, f.optional = append(f.required, "libsystemd-shared"), nil
		}
	}
	return f, nil
}

func (f ubuntuPackageFamily) revision(version string) (int, bool) {
	suffix, ok := strings.CutPrefix(version, f.line)
	n, err := strconv.Atoi(suffix)
	return n, ok && err == nil && n >= f.first && n <= 9999 && strconv.Itoa(n) == suffix
}

type ubuntuPackageUpdate struct {
	Source  string `json:"source"`
	Version string `json:"version"`
}

func ubuntuPackageUpdates(series string, installed map[string]string) (map[string]ubuntuPackageUpdate, error) {
	systemd, err := systemdFamily(series, installed["libnss-systemd"])
	if err != nil {
		return nil, err
	}
	families := append([]ubuntuPackageFamily{systemd}, ubuntuPackageFamilies[series]...)
	return qualifyUbuntuPackageFamilies(series, installed, families)
}

func qualifyUbuntuPackageFamilies(series string, installed map[string]string, families []ubuntuPackageFamily) (map[string]ubuntuPackageUpdate, error) {
	var updates map[string]ubuntuPackageUpdate
	for _, family := range families {
		version := installed[family.required[0]]
		n, ok := family.revision(version)
		if !ok {
			if series == "resolute" && family.source == "systemd" {
				return nil, fmt.Errorf("Scheduler cannot verify systemd %q on Ubuntu 26.04. Supported maintenance lines start at 259.5-0ubuntu3.4 and 259.9-0ubuntu0.1. Check for a newer Fluxo release", version)
			}
			return nil, fmt.Errorf("Scheduler requires the Ubuntu %s %s maintenance line %s%d or later within that line, found %q. Check for a newer Fluxo release",
				ubuntuVersions[series], family.source, family.line, family.first, version)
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
				updates = map[string]ubuntuPackageUpdate{}
			}
			for _, names := range [][]string{family.required, family.optional} {
				for _, name := range names {
					if _, present := installed[name]; present {
						updates[name] = ubuntuPackageUpdate{Source: family.source, Version: version}
					}
				}
			}
		}
	}
	return updates, nil
}

type ubuntuPackageEvidence struct {
	Series       string `json:"series,omitempty"`
	Package      string `json:"package"`
	Architecture string `json:"architecture"`
	Version      string `json:"version"`
	Archive      string `json:"archive_sha256"`
	Manifest     string `json:"manifest_sha256"`
}

func ubuntuEvidencePath(series, name, arch, version string) string {
	return filepath.Join(ubuntuEvidenceDir, "scheduler-"+series+"-"+name+"-"+arch+"-"+strings.ReplaceAll(version, ":", "_")+".json")
}

func requireUbuntuPackageEvidence(path, series, name, arch, version string, manifest []byte) error {
	raw, _, err := readLoaderProtectedFile(path, 4096)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s %s", ErrUbuntuPackageEvidenceNeeded, name, version)
	}
	if err != nil {
		return err
	}
	var proof ubuntuPackageEvidence
	// Old receipts predate the series field. Only Noble ever wrote them.
	if err = json.Unmarshal(raw, &proof); err != nil || (proof.Series != series && !(series == "noble" && proof.Series == "")) || proof.Package != name || proof.Architecture != arch || proof.Version != version ||
		!loaderDigestValid(proof.Archive) || proof.Manifest != hashBytes(manifest) {
		return fmt.Errorf("Scheduler archive evidence disagrees with the installed %s package manifest", name)
	}
	return nil
}

var ubuntuVersions = map[string]string{"jammy": "22.04", "noble": "24.04", "resolute": "26.04"}

func ubuntuHostSeries(raw []byte) (string, error) {
	fields := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || (key != "ID" && key != "VERSION_CODENAME" && key != "VERSION_ID") {
			continue
		}
		if _, duplicate := fields[key]; duplicate {
			return "", errors.New("duplicate Ubuntu scheduler release identity")
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		fields[key] = value
	}
	series := fields["VERSION_CODENAME"]
	if version, known := ubuntuVersions[series]; !known || fields["ID"] != "ubuntu" || fields["VERSION_ID"] != version {
		return "", errors.New("unsupported Ubuntu scheduler release identity")
	}
	return series, nil
}

// PrepareUbuntuPackageEvidence is called by the installer while it owns lifecycle admission.
func PrepareUbuntuPackageEvidence(ctx context.Context, dataDir string) error {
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
	return PrepareUbuntuPackageEvidenceLocked(ctx, dataDir)
}

// PrepareUbuntuPackageEvidenceLocked runs under the existing lifecycle, package
// and native dpkg exclusion. Cron processes only read the protected evidence.
func PrepareUbuntuPackageEvidenceLocked(ctx context.Context, dataDir string) error {
	if dataDir != ubuntuEvidenceDir || os.Geteuid() != 0 {
		return errors.New("Scheduler package qualification requires the installed root scope")
	}
	p := &pamCandidateInspection{observed: map[string]pamCandidateObservation{}, report: pamCandidateReport{Files: map[string]string{}}}
	osRelease, err := p.read("/usr/lib/os-release", 16<<10)
	if err != nil {
		return err
	}
	series, err := ubuntuHostSeries(osRelease)
	if err != nil {
		return err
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
	updates, err := ubuntuPackageUpdates(series, installed)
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
		path := ubuntuEvidencePath(series, name, arch.name, update.Version)
		err = requireUbuntuPackageEvidence(path, series, name, arch.name, update.Version, manifest)
		switch {
		case err == nil:
			delete(updates, name)
		case errors.Is(err, ErrUbuntuPackageEvidenceNeeded):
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
	records, err := signedUbuntuArchiveRecords(ctx, series, arch.name, updates)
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
		if err = verifyUbuntuArchiveManifest(ctx, client, arch.name, update.archivePath(name, arch.name), record, manifest); err != nil {
			return fmt.Errorf("qualify Ubuntu package %s %s: %w", name, update.Version, err)
		}
		if err = p.revalidate(); err != nil {
			return err
		}
		raw, err := json.Marshal(ubuntuPackageEvidence{
			Series: series, Package: name, Architecture: arch.name, Version: update.Version,
			Archive: record.SHA256, Manifest: hashBytes(manifest),
		})
		if err != nil {
			return err
		}
		if err = createLoaderArchiveNoReplace(ubuntuEvidencePath(series, name, arch.name, update.Version), raw); err != nil {
			return err
		}
	}
	return nil
}

func (u ubuntuPackageUpdate) archivePath(name, arch string) string {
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

type ubuntuArchiveRecord struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func signedUbuntuArchiveRecords(ctx context.Context, series, arch string, updates map[string]ubuntuPackageUpdate) (map[string]ubuntuArchiveRecord, error) {
	body, err := json.Marshal(updates)
	if err != nil {
		return nil, err
	}
	output := boundedUbuntuOutput{limit: 4096}
	program := packages.UbuntuArchiveProvenance + "\n" + ubuntuArchiveProgram
	if err = syscmd.RunMaintenance(ctx, string(body), &output, nil, "/usr/bin/python3", "-I", "-c", program, series, arch); err != nil {
		return nil, fmt.Errorf("verify signed Ubuntu package indexes: %w: %s", err, strings.TrimSpace(output.buf.String()))
	}
	var records map[string]ubuntuArchiveRecord
	if err = json.Unmarshal(output.buf.Bytes(), &records); err != nil || len(records) != len(updates) {
		return nil, errors.New("incomplete signed Ubuntu package archive records")
	}
	for name := range updates {
		record := records[name]
		if !loaderDigestValid(record.SHA256) || record.Size < 1 || record.Size > ubuntuArchiveLimit {
			return nil, fmt.Errorf("invalid signed Ubuntu archive record for %s", name)
		}
	}
	return records, nil
}

func verifyUbuntuArchiveManifest(ctx context.Context, client *http.Client, arch, path string, record ubuntuArchiveRecord, manifest []byte) error {
	archive, err := fetchUbuntuArchive(ctx, client, arch, path, record)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	output := boundedUbuntuOutput{limit: 4 << 20}
	if err = syscmd.RunMaintenance(ctx, "", &output, nil, "/usr/bin/dpkg-deb", "--ctrl-tarfile", archive); err != nil {
		return errors.New("could not read authenticated Ubuntu package archive metadata")
	}
	vendorManifest, err := ubuntuArchiveManifest(output.buf.Bytes())
	if err != nil {
		return err
	}
	if !bytes.Equal(manifest, vendorManifest) {
		return errors.New("installed package manifest differs from the authenticated Ubuntu archive")
	}
	return nil
}

func fetchUbuntuArchive(ctx context.Context, client *http.Client, arch, path string, record ubuntuArchiveRecord) (string, error) {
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
		file, err := os.CreateTemp(ubuntuEvidenceDir, ".scheduler-ubuntu-*.deb")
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

func ubuntuArchiveManifest(raw []byte) ([]byte, error) {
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

type boundedUbuntuOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedUbuntuOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errors.New("Ubuntu archive inspection exceeded its output limit")
	}
	return b.buf.Write(p)
}
