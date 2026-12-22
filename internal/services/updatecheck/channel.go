package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const recentReleases = "https://api.github.com/repos/FabioTECH1/fluxo/releases?per_page=20"

var testVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-test\.[1-9][0-9]*$`)

// IsTestVersion identifies the opt-in channel from the installed binary alone.
func IsTestVersion(version string) bool {
	return testVersion.MatchString(version) && semver.IsValid("v"+version)
}

// AllowsUpgrade takes unprefixed versions. Test builds may advance within
// their own series or leave it for a promoted stable release.
func AllowsUpgrade(from, to string) bool {
	if !semver.IsValid("v"+from) || semver.Canonical("v"+to) != "v"+to || semver.Compare("v"+to, "v"+from) <= 0 {
		return false
	}
	if semver.Prerelease("v"+to) == "" {
		return true
	}
	return IsTestVersion(from) && IsTestVersion(to) && strings.SplitN(from, "-", 2)[0] == strings.SplitN(to, "-", 2)[0]
}

// The stable manifest remains authoritative for promotion. Only test binaries
// query GitHub's recent releases, and only until a stable upgrade is available.
func (c *Checker) testOffer(ctx context.Context, from string, stable releaseManifest) (releaseManifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, recentReleases, nil)
	if err != nil {
		return releaseManifest{}, err
	}
	req.Header.Set("User-Agent", "Fluxo-Update-Check")
	res, err := c.client.Do(req)
	if err != nil {
		return releaseManifest{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return releaseManifest{}, errors.New("cannot check Fluxo test releases")
	}
	var releases []struct {
		Tag                          string    `json:"tag_name"`
		URL                          string    `json:"html_url"`
		PublishedAt                  time.Time `json:"published_at"`
		Body                         string
		Immutable, Draft, Prerelease bool
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, &releases) != nil || len(releases) == 0 {
		return releaseManifest{}, errors.New("invalid Fluxo test release list")
	}
	best := stable
	for _, r := range releases {
		v := strings.TrimPrefix(r.Tag, "v")
		if !r.Immutable || r.Draft || !r.Prerelease || r.Tag != "v"+v || !IsTestVersion(v) || !AllowsUpgrade(from, v) || len(v) > 64 || semver.Compare(r.Tag, "v"+strings.TrimPrefix(best.Version, "v")) <= 0 {
			continue
		}
		if r.PublishedAt.IsZero() || r.URL != "https://github.com/FabioTECH1/fluxo/releases/tag/"+r.Tag {
			return releaseManifest{}, errors.New("invalid Fluxo test release metadata")
		}
		notes, _ := json.Marshal(r.Body)
		if len(notes) > 12*1024 {
			r.Body = ""
		}
		best = releaseManifest{Version: v, Tag: r.Tag, ReleaseURL: r.URL, PublishedAt: r.PublishedAt.UTC().Format(time.RFC3339), ReleaseNotes: r.Body}
	}
	return best, nil
}
