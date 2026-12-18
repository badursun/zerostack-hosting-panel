// Package manifest defines the publication manifest: the only contract between control
// (writer) and origin (reader). It names, for every host, the site and its published index
// generation, and whether the site is active or suspended.
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
)

// Version is the manifest format written by this build. Origin accepts Version and
// Version-1 so control and origin can be restarted one after the other (ADR-0001).
const Version = 1

// FileName is the manifest's name inside the content directory.
const FileName = "manifest.json"

// Site states.
const (
	StateActive    = "active"
	StateSuspended = "suspended"
)

// Headers of the routing probe: origin answers with SiteHeader only when ProbeHeader carries
// the manifest's probe token.
const (
	ProbeHeader = "X-ZeroStack-Probe"
	SiteHeader  = "X-ZeroStack-Site"
)

// Site is one site's published state.
type Site struct {
	State string `json:"state"`
	Index int64  `json:"index"`
}

// Host maps a request host to a site; RedirectTo, if set, makes the host answer every request
// with a 301 to the same path on that host (e.g. www alias → primary domain).
type Host struct {
	Site       string `json:"site"`
	RedirectTo string `json:"redirect_to,omitempty"`
}

// Manifest is the complete published state.
type Manifest struct {
	Version     int       `json:"version"`
	Serial      int64     `json:"serial"`
	GeneratedAt time.Time `json:"generated_at"`
	PublicLang  string    `json:"public_pages_language,omitempty"` // "en", "tr", ... or "auto"
	// ProbeToken lets the control plane ask origin, through the proxy, which site answers
	// for a domain (see ProbeHeader). Never sent to visitors.
	ProbeToken string `json:"probe_token,omitempty"`
	// PreviewHost serves any site to a browser holding a preview cookie signed with
	// PreviewKey (hex); see ADR-0010. Empty disables previews.
	PreviewHost string `json:"preview_host,omitempty"`
	PreviewKey  string `json:"preview_key,omitempty"`
	// PanelOrigin may show site thumbnails in a frame (a CSP frame-ancestors source).
	PanelOrigin string          `json:"panel_origin,omitempty"`
	Sites       map[string]Site `json:"sites"`
	Hosts       map[string]Host `json:"hosts"`
}

// ValidHost reports whether h is a normalized host name (lowercase ASCII/punycode, no port,
// no trailing dot).
func ValidHost(h string) bool {
	if h == "" || len(h) > 253 || strings.HasSuffix(h, ".") || !strings.Contains(h, ".") {
		return false
	}
	for label := range strings.SplitSeq(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// Validate checks internal consistency.
func (m *Manifest) Validate() error {
	var errs []error
	if m.Version != Version && m.Version != Version-1 || m.Version < 1 {
		errs = append(errs, fmt.Errorf("unsupported manifest version %d", m.Version))
	}
	for id, s := range m.Sites {
		if !content.ValidSiteID(id) {
			errs = append(errs, fmt.Errorf("invalid site id %q", id))
		}
		if s.State != StateActive && s.State != StateSuspended {
			errs = append(errs, fmt.Errorf("site %s: invalid state %q", id, s.State))
		}
		if s.Index <= 0 {
			errs = append(errs, fmt.Errorf("site %s: invalid index generation %d", id, s.Index))
		}
	}
	if m.PreviewHost != "" {
		if !ValidHost(m.PreviewHost) {
			errs = append(errs, fmt.Errorf("invalid preview host %q", m.PreviewHost))
		}
		if _, clash := m.Hosts[m.PreviewHost]; clash {
			errs = append(errs, fmt.Errorf("preview host %q is also a site domain", m.PreviewHost))
		}
		if strings.ContainsAny(m.PanelOrigin, " ;,\r\n") {
			errs = append(errs, fmt.Errorf("invalid panel origin %q", m.PanelOrigin))
		}
		if len(m.PreviewKey) < 32 {
			errs = append(errs, fmt.Errorf("preview key missing"))
		}
	}
	for h, target := range m.Hosts {
		if !ValidHost(h) {
			errs = append(errs, fmt.Errorf("invalid host %q", h))
		}
		if _, ok := m.Sites[target.Site]; !ok {
			errs = append(errs, fmt.Errorf("host %s: unknown site %q", h, target.Site))
		}
		if target.RedirectTo != "" && !ValidHost(target.RedirectTo) {
			errs = append(errs, fmt.Errorf("host %s: invalid redirect host", h))
		}
	}
	return errors.Join(errs...)
}

// Parse decodes and validates a manifest.
func Parse(b []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Sites == nil {
		m.Sites = map[string]Site{}
	}
	if m.Hosts == nil {
		m.Hosts = map[string]Host{}
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	return &m, nil
}

// Write validates and atomically writes the manifest to path.
func Write(path string, m *Manifest) error {
	if err := m.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, b, 0o644)
}

// Read loads and validates the manifest at path.
func Read(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}
