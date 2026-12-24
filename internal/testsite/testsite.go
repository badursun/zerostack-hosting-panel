// Package testsite builds a deterministic content store with sample sites for tests and
// benchmarks. Content is generated from a fixed seed, so sizes and hashes never change.
package testsite

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// MTime is the modification time of every generated file.
var MTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// Hosts used by the sample store.
const (
	AlphaHost    = "alpha.example.com"
	AlphaWWW     = "www.alpha.example.com"
	BetaHost     = "beta.example.com"
	OffHost      = "off.example.com"
	Alpha        = "s_alpha"
	Beta         = "s_beta"
	Off          = "s_off"
	BigFileBytes = 20 << 20
)

// Store is a generated content store.
type Store struct {
	Dir      string // content directory (holds manifest.json)
	store    content.Store
	manifest *manifest.Manifest
	Files    map[string]map[string][]byte // site → path → bytes (current generation)
}

func text(rng *rand.Rand, words int, prefix string) []byte {
	vocab := strings.Fields("lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor incididunt ut labore et dolore magna aliqua static hosting fast")
	var b bytes.Buffer
	b.WriteString(prefix)
	for i := range words {
		b.WriteString(vocab[rng.IntN(len(vocab))])
		if i%16 == 15 {
			b.WriteString("\n")
		} else {
			b.WriteByte(' ')
		}
	}
	return b.Bytes()
}

func binary(rng *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

func html(title, body string) []byte {
	return []byte(fmt.Sprintf("<!doctype html><html><head><meta charset=\"utf-8\"><title>%s</title>"+
		"<link rel=\"stylesheet\" href=\"/css/style.css\"></head><body><h1>%s</h1>%s</body></html>", title, title, body))
}

// Options controls optional heavy fixtures.
type Options struct {
	BigFile bool // include a 20 MiB binary at /downloads/big.bin
}

// Build writes the sample store under dir/content and returns it.
func Build(dir string, opt Options) (*Store, error) {
	rng := rand.New(rand.NewPCG(1, 2))
	s := &Store{
		Dir:   filepath.Join(dir, "content"),
		Files: map[string]map[string][]byte{},
		manifest: &manifest.Manifest{
			Version: manifest.Version, Serial: 1, PublicLang: "en",
			Sites: map[string]manifest.Site{}, Hosts: map[string]manifest.Host{},
		},
	}
	s.store = content.Store{Root: s.Dir}

	alpha := map[string][]byte{
		"/index.html":             html("Alpha", string(text(rng, 1200, "<p>"))),
		"/about/index.html":       html("About Alpha", string(text(rng, 300, "<p>"))),
		"/hakkimizda.html":        html("Hakkimizda", string(text(rng, 200, "<p>"))),
		"/404.html":               html("Alpha not found", "<p>alpha custom 404</p>"),
		"/css/style.css":          text(rng, 3000, "body{margin:0}\n/* "),
		"/assets/app.3f9a1c2b.js": text(rng, 8000, "// app bundle\n"),
		"/js/legacy.js":           text(rng, 2000, "// legacy script\n"),
		"/img/logo.svg":           []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">` + strings.Repeat(`<rect width="1" height="1"/>`, 60) + `</svg>`),
		"/img/photo.png":          binary(rng, 30000),
		"/tiny.txt":               []byte("tiny\n"),
		"/fonts/site.woff2":       binary(rng, 12000),
	}
	if opt.BigFile {
		alpha["/downloads/big.bin"] = binary(rng, BigFileBytes)
	}
	beta := map[string][]byte{
		"/index.html":       html("Beta", string(text(rng, 800, "<p>beta "))),
		"/secret-beta.html": html("Beta only", "<p>beta private page</p>"),
		"/css/style.css":    text(rng, 1500, "body{padding:0}\n/* beta "),
	}
	off := map[string][]byte{"/index.html": html("Off", "<p>suspended site</p>")}

	for _, site := range []struct {
		id    string
		files map[string][]byte
		state string
		redir []content.Redirect
	}{
		{Alpha, alpha, manifest.StateActive, []content.Redirect{
			{From: "/hakkimizda.asp", To: "/hakkimizda.html", Code: 301},
			{From: "/haber.asp?id=7", To: "/hakkimizda.html", Code: 301},
			{From: "/urun.asp?lang=tr&id=3", To: "/about/", Code: 301},
			{From: "/old/", To: "/about/", Code: 301},
			{From: "/external", To: "https://www.example.org/x", Code: 308},
		}},
		{Beta, beta, manifest.StateActive, nil},
		{Off, off, manifest.StateSuspended, nil},
	} {
		if err := s.Publish(site.id, site.files, site.redir, site.state); err != nil {
			return nil, err
		}
	}
	s.manifest.Hosts[AlphaHost] = manifest.Host{Site: Alpha}
	s.manifest.Hosts[AlphaWWW] = manifest.Host{Site: Alpha, RedirectTo: AlphaHost}
	s.manifest.Hosts[BetaHost] = manifest.Host{Site: Beta}
	s.manifest.Hosts[OffHost] = manifest.Host{Site: Off}
	return s, s.WriteManifest()
}

// Publish writes a new index generation for site with exactly files and updates the
// in-memory manifest (call WriteManifest to publish it).
func (s *Store) Publish(site string, files map[string][]byte, redirects []content.Redirect, state string) error {
	gen := s.manifest.Sites[site].Index + 1
	ix := &content.Index{Version: content.IndexVersion, Site: site, Generation: gen, CreatedAt: MTime, Redirects: redirects}
	for p, b := range files {
		if err := s.store.AddFile(ix, p, b, MTime); err != nil {
			return err
		}
	}
	if err := s.store.WriteIndex(ix); err != nil {
		return err
	}
	s.manifest.Sites[site] = manifest.Site{State: state, Index: gen}
	s.Files[site] = files
	return nil
}

// SetState changes a site's state in the in-memory manifest.
func (s *Store) SetState(site, state string) {
	ms := s.manifest.Sites[site]
	ms.State = state
	s.manifest.Sites[site] = ms
}

// SetPublicLang changes the public page language setting.
func (s *Store) SetPublicLang(lang string) { s.manifest.PublicLang = lang }

// WriteManifest bumps the serial and atomically writes the manifest.
func (s *Store) WriteManifest() error {
	s.manifest.Serial++
	s.manifest.GeneratedAt = time.Now().UTC()
	return manifest.Write(filepath.Join(s.Dir, manifest.FileName), s.manifest)
}

// Manifest returns the in-memory manifest.
func (s *Store) Manifest() *manifest.Manifest { return s.manifest }

// WriteDraft writes a draft of site with exactly files, over its current generation (ADR-0028).
func (s *Store) WriteDraft(site, draft string, files map[string][]byte) error {
	ix := &content.Index{Version: content.IndexVersion, Site: site, Generation: s.manifest.Sites[site].Index, CreatedAt: MTime}
	for p, b := range files {
		if err := s.store.AddFile(ix, p, b, MTime); err != nil {
			return err
		}
	}
	return s.store.WriteDraft(ix, draft)
}
