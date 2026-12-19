// Package traefik manages ZeroStack's routes through Traefik's file provider: one file per
// site, zerostack-<site id>.yml, plus zerostack-origin.yml for the shared service. Files are
// written atomically and only files with ZeroStack's prefix are ever changed or deleted.
// The content is JSON, which is valid YAML, so no YAML library is needed.
package traefik

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// Provider writes Traefik dynamic configuration files.
type Provider struct {
	Dir          string   // directory watched by Traefik's file provider
	EntryPoints  []string // e.g. ["websecure"]
	CertResolver string   // ACME resolver name; empty when certificates come from elsewhere
	Upstream     string   // origin URL, e.g. http://zerostack-origin:8081
	// FormsUpstream is the forms listener URL, e.g. http://zerostack-control:8082. Empty keeps
	// the site route as origin only; set it to route /_zerostack/* to the forms service.
	FormsUpstream string
	API           string // optional Traefik API base URL for inspection
	Client        *http.Client
}

const (
	serviceName      = "zerostack-origin"
	formsServiceName = "zerostack-forms"
)

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	fileRe = regexp.MustCompile(`^zerostack-(s_[0-9A-Za-z]{1,64})\.yml$`)
	certRe = regexp.MustCompile(`^(zerostack-cert-s_[0-9A-Za-z]{1,64})\.yml$`)
)

// New validates the settings.
func New(dir string, entryPoints []string, certResolver, upstream, api string) (*Provider, error) {
	if dir == "" {
		return nil, errors.New("ZEROSTACK_TRAEFIK_DIR is required")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("ZEROSTACK_TRAEFIK_DIR %q is not a directory", dir)
	}
	if len(entryPoints) == 0 {
		return nil, errors.New("ZEROSTACK_TRAEFIK_ENTRYPOINTS is required")
	}
	for _, e := range entryPoints {
		if !nameRe.MatchString(e) {
			return nil, fmt.Errorf("invalid entry point %q", e)
		}
	}
	if certResolver != "" && !nameRe.MatchString(certResolver) {
		return nil, fmt.Errorf("invalid certificate resolver %q", certResolver)
	}
	u, err := url.Parse(upstream)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("origin upstream must be a URL like http://zerostack-origin:8081, got %q", upstream)
	}
	return &Provider{Dir: dir, EntryPoints: entryPoints, CertResolver: certResolver,
		Upstream: strings.TrimSuffix(upstream, "/"), API: strings.TrimSuffix(api, "/"),
		Client: &http.Client{Timeout: 10 * time.Second}}, nil
}

func (p *Provider) Name() string { return "traefik" }

// rule builds Host(`a`) || Host(`b`). Domains are validated host names (letters, digits,
// dots, dashes), so they cannot contain backticks or operators.
func rule(domains []string) string {
	parts := make([]string, len(domains))
	for i, d := range domains {
		parts[i] = "Host(`" + d + "`)"
	}
	return strings.Join(parts, " || ")
}

func (p *Provider) routerTLS() map[string]any {
	if p.CertResolver != "" {
		return map[string]any{"certResolver": p.CertResolver}
	}
	return map[string]any{}
}

func (p *Provider) formsURL() (string, error) {
	raw := strings.TrimSpace(p.FormsUpstream)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("forms upstream must be a URL like http://zerostack-control:8082, got %q", p.FormsUpstream)
	}
	return strings.TrimSuffix(raw, "/"), nil
}

func (p *Provider) routerConfig(r proxy.Route) ([]byte, error) {
	routers := map[string]any{
		r.ID(): map[string]any{
			"rule":        rule(r.Domains),
			"entryPoints": p.EntryPoints,
			"service":     serviceName,
			"tls":         p.routerTLS(),
		},
	}
	forms, err := p.formsURL()
	if err != nil {
		return nil, err
	}
	if forms != "" && r.Site != proxy.PreviewSite && !r.NoForms {
		// The forms router matches only /_zerostack/* on this site's domains; the site router
		// keeps handling every other path. Traefik prefers the longer rule, and this one contains the
		// site's rule; a fixed priority would lose against a site with many domains.
		routers["zerostack-forms-"+r.Site] = map[string]any{
			"rule":        "(" + rule(r.Domains) + ") && PathPrefix(`" + proxy.FormsPathPrefix + "`)",
			"entryPoints": p.EntryPoints,
			"service":     formsServiceName,
			"tls":         p.routerTLS(),
		}
	}
	return json.MarshalIndent(map[string]any{"http": map[string]any{"routers": routers}}, "", "  ")
}

func (p *Provider) serviceConfig(withForms bool) ([]byte, error) {
	lb := func(upstream string) map[string]any {
		return map[string]any{"loadBalancer": map[string]any{
			"servers": []map[string]string{{"url": upstream}}, "passHostHeader": true,
		}}
	}
	services := map[string]any{serviceName: lb(p.Upstream)}
	if withForms {
		forms, err := p.formsURL()
		if err != nil {
			return nil, err
		}
		if forms != "" {
			services[formsServiceName] = lb(forms)
		}
	}
	return json.MarshalIndent(map[string]any{"http": map[string]any{"services": services}}, "", "  ")
}

func (p *Provider) path(site string) string { return filepath.Join(p.Dir, "zerostack-"+site+".yml") }

// writeIfChanged writes atomically, skipping identical content so Traefik does not reload.
func writeIfChanged(path string, data []byte) error { return writeMode(path, data, 0o644) }

func writeMode(path string, data []byte, mode os.FileMode) error {
	if cur, err := os.ReadFile(path); err == nil && string(cur) == string(data) {
		return nil
	}
	return fsutil.WriteFileAtomic(path, data, mode)
}

// certConfig puts the PEM texts in the file itself; Traefik accepts them in place of paths.
func certConfig(c proxy.Certificate) ([]byte, error) {
	return json.MarshalIndent(map[string]any{"tls": map[string]any{"certificates": []map[string]string{
		{"certFile": c.Chain, "keyFile": c.Key},
	}}}, "", "  ")
}

func (p *Provider) certPath(site string) string {
	return filepath.Join(p.Dir, proxy.CertID(site)+".yml")
}

// Apply writes the service file, one file per desired site, and removes stale site files.
func (p *Provider) Apply(_ context.Context, desired []proxy.Route) error {
	forms, err := p.formsURL()
	if err != nil {
		return err
	}
	anyForms := false
	for _, r := range desired {
		if r.Validate() == nil && r.Site != proxy.PreviewSite && !r.NoForms {
			anyForms = true
			break
		}
	}
	svc, err := p.serviceConfig(forms != "" && anyForms)
	if err != nil {
		return err
	}
	if err := writeIfChanged(filepath.Join(p.Dir, serviceName+".yml"), svc); err != nil {
		return fmt.Errorf("traefik: writing service file: %w", err)
	}
	var errs []error
	wanted, withCert := map[string]bool{}, map[string]bool{}
	for _, r := range desired {
		if err := r.Validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		wanted[r.Site] = true
		if r.Cert != nil {
			withCert[r.Site] = true
			// Holds a private key: readable by the owner, and by a Traefik that runs as root.
			b, err := certConfig(*r.Cert)
			if err == nil {
				err = writeMode(p.certPath(r.Site), b, 0o600)
			}
			errs = append(errs, err)
		}
		b, err := p.routerConfig(r)
		if err == nil {
			err = writeIfChanged(p.path(r.Site), b)
		}
		errs = append(errs, err)
	}
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		if m := certRe.FindStringSubmatch(e.Name()); m != nil {
			if withCert[proxy.SiteOfCert(m[1])] {
				continue
			}
		} else if m := fileRe.FindStringSubmatch(e.Name()); m == nil || wanted[m[1]] {
			continue
		}
		if err := os.Remove(filepath.Join(p.Dir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Inspect checks the site's file and, when the Traefik API is configured, that Traefik loaded
// the router without errors.
func (p *Provider) Inspect(ctx context.Context, r proxy.Route) (bool, error) {
	want, err := p.routerConfig(r)
	if err != nil {
		return false, err
	}
	have, err := os.ReadFile(p.path(r.Site))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || string(have) != string(want) {
		return false, err
	}
	if p.API == "" {
		return true, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.API+"/api/http/routers/"+url.PathEscape(r.ID()+"@file"), nil)
	res, err := p.Client.Do(req)
	if err != nil {
		return false, fmt.Errorf("traefik API unreachable: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return false, nil
	}
	var router struct {
		Status string   `json:"status"`
		Errors []string `json:"error"`
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err := json.Unmarshal(b, &router); err != nil {
		return false, fmt.Errorf("traefik API: %w", err)
	}
	if router.Status != "enabled" {
		return false, fmt.Errorf("traefik reports router %s as %q: %s", r.ID(), router.Status, strings.Join(router.Errors, "; "))
	}
	return true, nil
}
