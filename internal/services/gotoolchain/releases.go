package gotoolchain

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fluxo/internal/installdiag"
	"fmt"
	"go/version"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	SupportedBranch  = "go1.27"
	BootstrapVersion = "go1.27.4"
	metadataURL      = "https://go.dev/dl/?mode=json&include=all"
	assetBase        = "https://dl.google.com/go/"
	maxMetadata      = 16 << 20
	maxArchive       = 128 << 20
)

type Release struct {
	Version  string `json:"version"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Kind     string `json:"kind"`
}

func CompatibleVersion(value string) bool {
	patch, found := strings.CutPrefix(value, SupportedBranch+".")
	number, err := strconv.ParseUint(patch, 10, 32)
	return found && err == nil && strconv.FormatUint(number, 10) == patch
}

func (r Release) validate(arch string) error {
	spec := r.Version + ".linux-" + arch + ".tar.gz"
	sha, err := hex.DecodeString(r.SHA256)
	if !CompatibleVersion(r.Version) || r.OS != "linux" || arch != "amd64" && arch != "arm64" ||
		r.Arch != arch || r.Filename != spec || err != nil || len(sha) != 32 ||
		r.SHA256 != strings.ToLower(r.SHA256) || r.Size <= 0 || r.Size > maxArchive || r.Kind != "archive" {
		return errors.New("invalid official Go Linux archive identity")
	}
	return nil
}

// Bootstrap uses the same verified staging path as Runtime > Go, with an
// installer-pinned release and authenticated digest even if metadata is offline.
func BootstrapRelease() (Release, error) {
	r := Release{Version: BootstrapVersion, OS: "linux", Arch: runtime.GOARCH,
		Filename: BootstrapVersion + ".linux-" + runtime.GOARCH + ".tar.gz", Kind: "archive"}
	switch runtime.GOARCH {
	case "amd64":
		r.SHA256, r.Size = "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840", 70680823
	case "arm64":
		r.SHA256, r.Size = "3392582988a273a87ab5043ee1b2c9c17a2c3c00580bf9326c47a2e0aaaeac92", 67129258
	}
	return r, r.validate(runtime.GOARCH)
}

func get(ctx context.Context, address string, timeout time.Duration) (*http.Response, error) {
	client := http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("official Go download redirected outside its fixed endpoint")
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, installdiag.HTTP(fmt.Errorf("official Go download returned HTTP %d", res.StatusCode), res.StatusCode)
	}
	return res, nil
}

func Published(ctx context.Context) ([]Release, error) {
	res, err := get(ctx, metadataURL, 15*time.Second)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return decodeMetadata(res.Body, runtime.GOARCH)
}

func decodeMetadata(input io.Reader, arch string) ([]Release, error) {
	raw, err := io.ReadAll(io.LimitReader(input, maxMetadata+1))
	if err != nil || len(raw) > maxMetadata {
		return nil, errors.New("official Go metadata exceeded the read limit")
	}
	var catalog []struct {
		Version string    `json:"version"`
		Stable  bool      `json:"stable"`
		Files   []Release `json:"files"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, fmt.Errorf("invalid official Go metadata: %w", err)
	}
	seen := make(map[string]bool)
	var out []Release
	for _, release := range catalog {
		if !release.Stable || !CompatibleVersion(release.Version) {
			continue
		}
		for _, file := range release.Files {
			if file.OS != "linux" || file.Arch != arch || file.Kind != "archive" {
				continue
			}
			if file.Version != release.Version || file.validate(arch) != nil || seen[file.Version] {
				return nil, errors.New("invalid or ambiguous official Go release")
			}
			seen[file.Version] = true
			out = append(out, file)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no compatible Go patch releases were found")
	}
	slices.SortFunc(out, func(a, b Release) int { return version.Compare(b.Version, a.Version) })
	return out, nil
}
