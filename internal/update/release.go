package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"golang.org/x/mod/semver"
)

const (
	// Format is the release.json format this build understands.
	Format = 1
	// MaxDescription and MaxBinary bound what is read before and after the signature check.
	MaxDescription = 1 << 20
	MaxBinary      = 256 << 20
)

// Release is a verified release description.
type Release struct {
	Format  int    `json:"format"`
	Version string `json:"version"` // vX.Y.Z or vX.Y.Z-rc.N
	// MinUpdatableFrom is the oldest version that can update to this one directly.
	MinUpdatableFrom string           `json:"min_updatable_from"`
	SchemaVersion    int              `json:"schema_version"`
	PublishedAt      time.Time        `json:"published_at"`
	Changelog        string           `json:"changelog_md"`
	Assets           map[string]Asset `json:"assets"` // "linux/amd64" → binary
	// Clients are programs for the machines that use the panel, not for the server: the MCP
	// stdio bridge zerostack-mcp ("darwin/arm64" → binary). The updater never installs them.
	Clients map[string]Asset `json:"clients,omitempty"`
}

// Asset is one binary.
type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Reasons why a correctly signed release is not for this installation.
var (
	ErrInvalid    = errors.New("release description is not valid")
	ErrNotNewer   = errors.New("release is not newer than the running version")
	ErrTooOld     = errors.New("running version is too old to update to this release directly")
	ErrNoAsset    = errors.New("release has no binary for this platform")
	ErrPreRelease = errors.New("release is a pre-release")
)

var (
	versionRe  = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(-rc\.[1-9][0-9]{0,3})?$`)
	hashRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	platformRe = regexp.MustCompile(`^[a-z0-9]{1,20}/[a-z0-9]{1,20}$`)
)

// ValidVersion reports whether v is a release version. It is used in paths, so it is strict.
func ValidVersion(v string) bool { return versionRe.MatchString(v) }

// Open checks the signature and then the contents of a release description.
func Open(raw, sig []byte, keys Keys) (Release, error) {
	var r Release
	if len(raw) > MaxDescription {
		return r, ErrInvalid
	}
	if err := keys.verify(raw, sig); err != nil {
		return r, err
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Release{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := r.Validate(); err != nil {
		return Release{}, err
	}
	return r, nil
}

// Validate checks everything that is used later. The release workflow calls it before signing.
func (r Release) Validate() error {
	bad := func(what string) error { return fmt.Errorf("%w: %s", ErrInvalid, what) }
	switch {
	case r.Format != Format:
		return bad("format")
	case !ValidVersion(r.Version):
		return bad("version")
	case !ValidVersion(r.MinUpdatableFrom) || semver.Compare(r.MinUpdatableFrom, r.Version) > 0:
		return bad("min_updatable_from")
	case r.SchemaVersion < 1:
		return bad("schema_version")
	case r.PublishedAt.IsZero():
		return bad("published_at")
	case len(r.Assets) == 0:
		return bad("assets")
	}
	for platform, a := range r.Clients {
		u, err := url.Parse(a.URL)
		if !platformRe.MatchString(platform) || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			!hashRe.MatchString(a.SHA256) || a.Size <= 0 || a.Size > MaxBinary {
			return bad("client " + platform)
		}
	}
	for platform, a := range r.Assets {
		u, err := url.Parse(a.URL)
		if !platformRe.MatchString(platform) || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			!hashRe.MatchString(a.SHA256) || a.Size <= 0 || a.Size > MaxBinary {
			return bad("asset " + platform)
		}
	}
	return nil
}

// For returns the binary that updates an installation running version on platform, or the reason
// why there is none. Pre-releases are only offered when asked for.
func (r Release) For(version, platform string, preReleases bool) (Asset, error) {
	switch {
	case !ValidVersion(version), semver.Compare(r.Version, version) <= 0:
		// A development build has no place in the order of releases.
		return Asset{}, ErrNotNewer
	case semver.Prerelease(r.Version) != "" && !preReleases:
		return Asset{}, ErrPreRelease
	case semver.Compare(version, r.MinUpdatableFrom) < 0:
		return Asset{}, ErrTooOld
	}
	a, ok := r.Assets[platform]
	if !ok {
		return Asset{}, ErrNoAsset
	}
	return a, nil
}
