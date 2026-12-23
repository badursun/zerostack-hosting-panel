package origin

import (
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// site is one published site as origin serves it. Immutable once built.
type site struct {
	id          string
	state       string
	gen         int64
	index       *content.Index              // nil if no valid generation could be loaded
	redirects   map[string]content.Redirect // by content.RedirectKey
	queryPaths  map[string]bool             // lowercased paths of rules with a query; nil when none
	folded      func() *content.Folded      // built when a path is first not found as it is written
	maintenance *manifest.Maintenance
	holding     *holding.Page // nil: use the installation default
	traffic     *traffic
}

type hostRef struct {
	site       *site
	redirectTo string
}

// snapshot is everything a request needs, swapped atomically on manifest change.
type snapshot struct {
	serial      int64
	publicLang  string
	probeToken  string
	hosts       map[string]hostRef
	sites       int
	holdingPage holding.Page
	contact     holding.Contact
	logos       map[string]string // logo hash → data URI (empty when unavailable)
	// Preview host (ADR-0010): sites by id, served to holders of a signed cookie.
	previewHost string
	previewKey  []byte
	panelOrigin string // the only page that may frame thumbnails
	siteByID    map[string]*site
}

// emptySnapshot serves 404 for everything (no manifest yet: fail closed).
var emptySnapshot = &snapshot{hosts: map[string]hostRef{}, publicLang: "en", holdingPage: holding.Page{Template: holding.TemplatePlain}, logos: map[string]string{}}

type indexLoader interface {
	LoadIndex(site string, generation int64) (*content.Index, error)
	OpenObject(site string, e *content.Entry) (*os.File, error)
}

// buildSnapshot turns a manifest into a snapshot, reusing already-loaded indexes from prev.
// A site whose new index cannot be loaded keeps its previous generation if there was one;
// otherwise it is served as unavailable.
func buildSnapshot(prev *snapshot, m *manifest.Manifest, loader indexLoader, log *slog.Logger) *snapshot {
	previous := map[string]*site{}
	if prev != nil {
		for _, h := range prev.hosts {
			if h.site != nil {
				previous[h.site.id] = h.site
			}
		}
	}
	sites := make(map[string]*site, len(m.Sites))
	for id, ms := range m.Sites {
		s := &site{id: id, state: ms.State, gen: ms.Index, maintenance: ms.Maintenance, holding: ms.Holding}
		if old, ok := previous[id]; ok && old.gen == ms.Index && old.index != nil {
			s.index, s.redirects, s.queryPaths, s.folded = old.index, old.redirects, old.queryPaths, old.folded
		} else if ix, err := loader.LoadIndex(id, ms.Index); err == nil {
			s.index, s.redirects, s.queryPaths = ix, redirectMap(ix), queryPaths(ix)
			s.folded = sync.OnceValue(func() *content.Folded { return content.Fold(ix) })
		} else {
			log.Error("site index unavailable", "site", id, "generation", ms.Index, "error", err)
			if old, ok := previous[id]; ok && old.index != nil {
				log.Warn("keeping previous generation", "site", id, "generation", old.gen)
				s.index, s.redirects, s.folded, s.gen = old.index, old.redirects, old.folded, old.gen
			}
		}
		sites[id] = s
	}
	lang := m.PublicLang
	if lang == "" {
		lang = "en"
	}
	key, _ := hex.DecodeString(m.PreviewKey)
	holdingPage := holding.Page{Template: holding.TemplatePlain}
	var contact holding.Contact
	if m.Holding != nil {
		holdingPage, contact = m.Holding.Page, m.Holding.Contact
	}
	snap := &snapshot{serial: m.Serial, publicLang: lang, probeToken: m.ProbeToken, previewHost: m.PreviewHost, previewKey: key,
		panelOrigin: m.PanelOrigin, siteByID: sites, hosts: make(map[string]hostRef, len(m.Hosts)), sites: len(sites),
		holdingPage: holdingPage, contact: contact, logos: map[string]string{}}
	loadLogo := func(l *holding.Logo) {
		if l == nil {
			return
		}
		if _, seen := snap.logos[l.SHA256]; seen {
			return
		}
		snap.logos[l.SHA256] = ""
		f, err := loader.OpenObject(holding.StoreSite, &content.Entry{SHA256: l.SHA256, Size: l.Size, Type: l.Type})
		if err != nil {
			log.Warn("holding logo unavailable", "sha256", l.SHA256, "error", err)
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, holding.MaxLogoBytes+1))
		f.Close()
		if err != nil || int64(len(data)) != l.Size {
			log.Warn("holding logo unreadable", "sha256", l.SHA256, "error", err)
			return
		}
		uri, err := holding.DataURI(*l, data)
		if err != nil {
			log.Warn("holding logo invalid", "sha256", l.SHA256, "error", err)
			return
		}
		snap.logos[l.SHA256] = uri
	}
	if m.Holding != nil {
		loadLogo(m.Holding.Page.Logo)
	}
	for _, ms := range m.Sites {
		if ms.Holding != nil {
			loadLogo(ms.Holding.Logo)
		}
	}
	for h, target := range m.Hosts {
		snap.hosts[h] = hostRef{site: sites[target.Site], redirectTo: target.RedirectTo}
	}
	return snap
}

func redirectMap(ix *content.Index) map[string]content.Redirect {
	if len(ix.Redirects) == 0 {
		return nil
	}
	m := make(map[string]content.Redirect, len(ix.Redirects))
	for _, r := range ix.Redirects {
		key := content.RedirectKey(r.From)
		if _, dup := m[key]; !dup {
			m[key] = r
		}
	}
	return m
}

// queryPaths lists the paths (lowercased) that have a rule for an old address with a query, so
// that a request with a query costs one map lookup unless its path has such a rule.
func queryPaths(ix *content.Index) map[string]bool {
	var m map[string]bool
	for _, r := range ix.Redirects {
		if path, _, ok := strings.Cut(r.From, "?"); ok {
			if m == nil {
				m = map[string]bool{}
			}
			m[strings.ToLower(path)] = true
		}
	}
	return m
}
