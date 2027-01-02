// Package content is the per-site content-addressed store (ADR-0003):
//
//	<content>/sites/<site-id>/objects/<sha256>          file bytes
//	<content>/sites/<site-id>/derived/<sha256>.br|.gz   precompressed representations
//	<content>/sites/<site-id>/index/<generation>.json   URL path -> object + metadata
//
// A URL path is only ever mapped to a file through an index entry; the object path is built
// from a validated hex hash, never from the URL.
package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

// IndexVersion is the index format version written by this build.
const IndexVersion = 1

// Encodings that can have precompressed derivatives, in server preference order.
const (
	EncBrotli = "br"
	EncGzip   = "gzip"
)

// DerivedSuffix maps an encoding to its file suffix under derived/.
var DerivedSuffix = map[string]string{EncBrotli: ".br", EncGzip: ".gz"}

// Entry describes one published file.
type Entry struct {
	SHA256 string           `json:"sha256"`
	Size   int64            `json:"size"`
	MTime  time.Time        `json:"mtime"`
	Type   string           `json:"type"`
	Cache  string           `json:"cache"`
	Enc    map[string]int64 `json:"enc,omitempty"` // encoding -> derivative size
	// Serve optionally names the object origin sends instead of the source. The source stays
	// the file for the editor, backups, downloads, Git and analysis (ADR-0020).
	Serve *Serve `json:"serve,omitempty"`
}

// Serve is the representation served for an entry when the site has a derived form (minified
// code). Nil keeps serving the source.
type Serve struct {
	SHA256 string           `json:"sha256"`
	Size   int64            `json:"size"`
	Enc    map[string]int64 `json:"enc,omitempty"`
}

// ETag is the strong validator of the source identity representation.
func (e *Entry) ETag() string { return `"` + e.SHA256[:32] + `"` }

// EncodedETag is the strong validator of an encoded source representation (RFC 9110 §8.8.3:
// different representations need different strong validators).
func (e *Entry) EncodedETag(enc string) string {
	return `"` + e.SHA256[:32] + "-" + DerivedSuffix[enc][1:] + `"`
}

func (e *Entry) servedHash() string {
	if e.Serve != nil {
		return e.Serve.SHA256
	}
	return e.SHA256
}

// ServedSize is the size of the representation origin sends.
func (e *Entry) ServedSize() int64 {
	if e.Serve != nil {
		return e.Serve.Size
	}
	return e.Size
}

// ServedEnc maps encodings to the sizes origin can send.
func (e *Entry) ServedEnc() map[string]int64 {
	if e.Serve != nil {
		return e.Serve.Enc
	}
	return e.Enc
}

// ServedETag is the strong validator of the identity representation origin sends.
func (e *Entry) ServedETag() string { return `"` + e.servedHash()[:32] + `"` }

// ServedEncodedETag is the strong validator of an encoded representation origin sends.
func (e *Entry) ServedEncodedETag(enc string) string {
	return `"` + e.servedHash()[:32] + "-" + DerivedSuffix[enc][1:] + `"`
}

// Redirect is a site-level redirect rule.
type Redirect struct {
	From string `json:"from"`
	To   string `json:"to"`
	Code int    `json:"code"`
}

// Index is one immutable generation of a site.
type Index struct {
	Version    int               `json:"version"`
	Site       string            `json:"site"`
	Generation int64             `json:"generation"`
	CreatedAt  time.Time         `json:"created_at"`
	Files      map[string]*Entry `json:"files"`
	Redirects  []Redirect        `json:"redirects,omitempty"`
	// Dirs lists empty folders created in the file manager (no effect on serving).
	Dirs []string `json:"dirs,omitempty"`
}

var (
	siteIDPattern  = regexp.MustCompile(`^s_[0-9A-Za-z]{1,64}$`)
	draftIDPattern = regexp.MustCompile(`^d_[0-9a-f]{20}$`)
	hashPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidSiteID reports whether id is a well-formed site identifier.
func ValidSiteID(id string) bool { return siteIDPattern.MatchString(id) }

// ValidDraftID reports whether id is a well-formed draft identifier.
func ValidDraftID(id string) bool { return draftIDPattern.MatchString(id) }

// ValidHash reports whether h is a lowercase hex SHA-256.
func ValidHash(h string) bool { return hashPattern.MatchString(h) }

// ValidURLPath reports whether p is a canonical absolute URL path usable as an index key.
func ValidURLPath(p string) bool {
	if p == "" || p[0] != '/' || !utf8.ValidString(p) || len(p) > 2048 {
		return false
	}
	if strings.ContainsAny(p, "\\\x00?#") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	clean := path.Clean(p)
	if strings.HasSuffix(p, "/") && p != "/" {
		clean += "/"
	}
	return clean == p && !strings.Contains(p, "/../") && !strings.HasSuffix(p, "/..")
}

// Validate checks an index completely; serving trusts nothing that did not pass.
func (ix *Index) Validate(site string, generation int64) error {
	var errs []error
	if ix.Version != IndexVersion {
		errs = append(errs, fmt.Errorf("unsupported index version %d", ix.Version))
	}
	if ix.Site != site || ix.Generation != generation {
		errs = append(errs, fmt.Errorf("index identifies %s/%d, expected %s/%d", ix.Site, ix.Generation, site, generation))
	}
	for p, e := range ix.Files {
		switch {
		case e == nil:
			errs = append(errs, fmt.Errorf("%q: empty entry", p))
		case !ValidURLPath(p) || strings.HasSuffix(p, "/"):
			errs = append(errs, fmt.Errorf("%q: invalid path", p))
		case !ValidHash(e.SHA256):
			errs = append(errs, fmt.Errorf("%q: invalid sha256", p))
		case e.Size < 0:
			errs = append(errs, fmt.Errorf("%q: negative size", p))
		case e.Type == "" || strings.ContainsAny(e.Type, "\r\n"):
			errs = append(errs, fmt.Errorf("%q: invalid type", p))
		case e.Cache != policy.CacheImmutable && e.Cache != policy.CacheRevalidate:
			errs = append(errs, fmt.Errorf("%q: invalid cache class %q", p, e.Cache))
		default:
			for enc, size := range e.Enc {
				if _, ok := DerivedSuffix[enc]; !ok || size < 0 {
					errs = append(errs, fmt.Errorf("%q: invalid encoding %q", p, enc))
				}
			}
			if e.Serve != nil {
				switch {
				case !ValidHash(e.Serve.SHA256):
					errs = append(errs, fmt.Errorf("%q: invalid serve sha256", p))
				case e.Serve.Size < 0:
					errs = append(errs, fmt.Errorf("%q: invalid serve size", p))
				default:
					for enc, size := range e.Serve.Enc {
						if _, ok := DerivedSuffix[enc]; !ok || size < 0 {
							errs = append(errs, fmt.Errorf("%q: invalid serve encoding %q", p, enc))
						}
					}
				}
			}
		}
	}
	for _, d := range ix.Dirs {
		if !ValidURLPath(d) || d == "/" || strings.HasSuffix(d, "/") {
			errs = append(errs, fmt.Errorf("invalid dir %q", d))
		}
	}
	for i, r := range ix.Redirects {
		if err := r.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("redirect %d: %w", i, err))
		}
	}
	return errors.Join(errs...)
}

// RedirectKey is the lookup key of a rule's old address: the path, and for an address with a
// query its parameters in sorted order, so that "?id=7&lang=tr" and "?lang=tr&id=7" are the same
// old address. Values are compared as they are written (not decoded).
func RedirectKey(from string) string {
	path, query, ok := strings.Cut(from, "?")
	if !ok {
		return from
	}
	return path + "?" + SortQuery(query)
}

// SortQuery puts the parameters of a raw query in sorted order.
func SortQuery(query string) string {
	if !strings.Contains(query, "&") {
		return query
	}
	params := strings.Split(query, "&")
	slices.Sort(params)
	return strings.Join(params, "&")
}

// isTracking reports query parameters that do not make another page.
func isTracking(key string) bool {
	k := strings.ToLower(key)
	return strings.HasPrefix(k, "utm_") || k == "fbclid" || k == "gclid"
}

// WithoutTracking drops the parameters that mail and social networks add to a link (?utm_source=…,
// fbclid). The site export tool (tools/siteexport, a module of its own) decides with the same
// function which addresses are one page; a test keeps the two alike.
func WithoutTracking(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "&")
	out := parts[:0]
	for _, p := range parts {
		k, _, _ := strings.Cut(p, "=")
		if k, err := url.QueryUnescape(k); err == nil && isTracking(k) {
			continue
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "&")
}

// Validate checks a redirect rule for safe use in a Location header.
func (r Redirect) Validate() error {
	if r.Code != 301 && r.Code != 308 {
		return fmt.Errorf("code %d not allowed", r.Code)
	}
	from, query, hasQuery := strings.Cut(r.From, "?")
	if !ValidURLPath(strings.TrimSuffix(from, "/")+"/") && from != "/" {
		return fmt.Errorf("invalid from %q", r.From)
	}
	// An old address with a query (page.asp?id=5) matches that exact query only.
	if hasQuery && (query == "" || len(query) > 1024 || strings.ContainsFunc(query, func(c rune) bool { return c <= 0x20 || c == 0x7f || c == '#' || c == '?' })) {
		return fmt.Errorf("invalid query in from %q", r.From)
	}
	if r.To == "" || len(r.To) > 2048 || strings.ContainsFunc(r.To, func(c rune) bool { return c < 0x20 || c == 0x7f || c == ' ' }) {
		return fmt.Errorf("invalid target")
	}
	if !strings.HasPrefix(r.To, "/") && !strings.HasPrefix(r.To, "https://") {
		return fmt.Errorf("target must be a site path or an https URL")
	}
	if strings.HasPrefix(r.To, "//") {
		return fmt.Errorf("protocol-relative target not allowed")
	}
	return nil
}

// ParseIndex decodes and validates an index.
func ParseIndex(b []byte, site string, generation int64) (*Index, error) {
	var ix Index
	if err := json.Unmarshal(b, &ix); err != nil {
		return nil, fmt.Errorf("index %s/%d: %w", site, generation, err)
	}
	if ix.Files == nil {
		ix.Files = map[string]*Entry{}
	}
	if err := ix.Validate(site, generation); err != nil {
		return nil, fmt.Errorf("index %s/%d: %w", site, generation, err)
	}
	return &ix, nil
}

// Relative paths inside the content root.
func SiteDir(site string) string { return "sites/" + site }
func ObjectPath(site, hash string) string {
	return SiteDir(site) + "/objects/" + hash
}
func DerivedPath(site, hash, enc string) string {
	return SiteDir(site) + "/derived/" + hash + DerivedSuffix[enc]
}

// DraftPath is where a draft's index is kept: beside the generations of its site, never in the
// manifest, so no domain serves it (ADR-0028).
func DraftPath(site, draft string) string { return SiteDir(site) + "/drafts/" + draft + ".json" }

func IndexPath(site string, generation int64) string {
	return SiteDir(site) + "/index/" + strconv.FormatInt(generation, 10) + ".json"
}
