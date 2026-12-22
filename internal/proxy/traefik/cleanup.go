package traefik

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

const (
	cleanupMaxSize = 1 << 20
	panelUpstream  = "http://zerostack-control:8080"
)

type cleanupRule int

const (
	cleanupUnknown cleanupRule = iota
	cleanupOrigin
	cleanupSite
	cleanupCert
	cleanupPanel
)

func classifyCleanup(name string) (cleanupRule, string) {
	switch {
	case name == serviceName+".yml":
		return cleanupOrigin, ""
	case name == proxy.PanelRouteFile:
		return cleanupPanel, ""
	case certRe.MatchString(name):
		return cleanupCert, ""
	default:
		if m := fileRe.FindStringSubmatch(name); m != nil {
			return cleanupSite, m[1]
		}
		return cleanupUnknown, ""
	}
}

func cleanupKind(rule cleanupRule) string {
	switch rule {
	case cleanupCert:
		return "certificate file"
	default:
		return "route file"
	}
}

// PlanCleanup lists the files ZeroStack owns in the watched directory. Files that carry one
// of ZeroStack's names but do not contain its configuration are listed as skipped, never
// removed. Symbolic links are not followed and files outside the directory are never read.
func (p *Provider) PlanCleanup(_ context.Context) ([]proxy.CleanupItem, error) {
	if p.Dir == "" {
		return nil, errors.New("ZEROSTACK_TRAEFIK_DIR is required")
	}
	root, err := os.OpenRoot(p.Dir)
	if err != nil {
		return nil, fmt.Errorf("traefik directory: %w", err)
	}
	defer root.Close()
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return nil, fmt.Errorf("reading traefik directory: %w", err)
	}
	dir := filepath.Clean(p.Dir)
	items := []proxy.CleanupItem{}
	for _, entry := range entries {
		name := entry.Name()
		rule, site := classifyCleanup(name)
		if rule == cleanupUnknown {
			continue
		}
		item := proxy.CleanupItem{
			ID:    filepath.Join(dir, name),
			Kind:  cleanupKind(rule),
			Panel: rule == cleanupPanel,
		}
		removable, missing, reason := p.checkManaged(root, name, rule, site)
		if missing {
			continue
		}
		item.Removable = removable
		if !removable {
			item.Reason = reason
		}
		items = append(items, item)
	}
	return items, nil
}

// RemoveCleanup re-checks every file right before removing it, so a file changed after the
// listing is left alone. A file that is already gone is not an error: a second run after an
// interruption is safe.
func (p *Provider) RemoveCleanup(_ context.Context, items []proxy.CleanupItem) ([]string, error) {
	if p.Dir == "" {
		return nil, errors.New("ZEROSTACK_TRAEFIK_DIR is required")
	}
	root, err := os.OpenRoot(p.Dir)
	if err != nil {
		return nil, fmt.Errorf("traefik directory: %w", err)
	}
	defer root.Close()
	dir := filepath.Clean(p.Dir)
	removed := []string{}
	var errs []error
	for _, item := range items {
		if !item.Removable {
			continue
		}
		name := filepath.Base(item.ID)
		if name == "" || name == "." || name == string(filepath.Separator) || filepath.Join(dir, name) != filepath.Clean(item.ID) {
			errs = append(errs, fmt.Errorf("%s: not inside %s", item.ID, dir))
			continue
		}
		rule, site := classifyCleanup(name)
		if rule == cleanupUnknown {
			errs = append(errs, fmt.Errorf("%s: not a ZeroStack route file", item.ID))
			continue
		}
		removable, missing, reason := p.checkManaged(root, name, rule, site)
		if missing {
			continue
		}
		if !removable {
			errs = append(errs, fmt.Errorf("%s: %s", item.ID, reason))
			continue
		}
		if err := root.Remove(name); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", item.ID, err))
			continue
		}
		removed = append(removed, item.ID)
	}
	return removed, errors.Join(errs...)
}

func (p *Provider) checkManaged(root *os.Root, name string, rule cleanupRule, site string) (removable, missing bool, reason string) {
	info, err := root.Lstat(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, true, ""
		}
		return false, false, "cannot inspect file"
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, false, "symbolic link, not followed"
	}
	if !info.Mode().IsRegular() {
		return false, false, "not a regular file"
	}
	if info.Size() > cleanupMaxSize {
		return false, false, "too large to be a ZeroStack route file"
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return false, false, "cannot read file"
	}
	ok, reason := p.verifyManaged(data, rule, site)
	return ok, false, reason
}

func (p *Provider) verifyManaged(data []byte, rule cleanupRule, site string) (bool, string) {
	switch rule {
	case cleanupOrigin:
		return p.verifyOriginFile(data)
	case cleanupSite:
		return verifySiteFile(data, site)
	case cleanupCert:
		return verifyCertFile(data)
	case cleanupPanel:
		return verifyPanelFile(data)
	default:
		return false, "not a ZeroStack route file"
	}
}

func objectKeys(raw []byte) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

type cleanupService struct {
	LoadBalancer struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
	} `json:"loadBalancer"`
}

func serviceURLs(s cleanupService) []string {
	out := make([]string, 0, len(s.LoadBalancer.Servers))
	for _, srv := range s.LoadBalancer.Servers {
		out = append(out, srv.URL)
	}
	return out
}

func (p *Provider) verifyOriginFile(data []byte) (bool, string) {
	const bad = "not ZeroStack's service file"
	top, ok := objectKeys(data)
	if !ok || len(top) != 1 {
		return false, bad
	}
	httpRaw, ok := top["http"]
	if !ok {
		return false, bad
	}
	httpObj, ok := objectKeys(httpRaw)
	if !ok || len(httpObj) != 1 {
		return false, bad
	}
	servicesRaw, ok := httpObj["services"]
	if !ok {
		return false, bad
	}
	var services map[string]cleanupService
	if err := json.Unmarshal(servicesRaw, &services); err != nil || services == nil {
		return false, bad
	}
	origin, hasOrigin := services[serviceName]
	if !hasOrigin {
		return false, bad
	}
	originURLs := serviceURLs(origin)
	if len(originURLs) != 1 || originURLs[0] != p.Upstream {
		return false, "service file points somewhere else"
	}
	if forms, hasForms := services[formsServiceName]; hasForms {
		want, err := p.formsURL()
		if err != nil || want == "" {
			return false, bad
		}
		formsURLs := serviceURLs(forms)
		if len(formsURLs) != 1 || formsURLs[0] != want {
			return false, "forms service points somewhere else"
		}
	}
	if len(services) != 1 {
		if _, ok := services[formsServiceName]; !ok || len(services) != 2 {
			return false, bad
		}
	}
	return true, ""
}

func verifySiteFile(data []byte, site string) (bool, string) {
	const bad = "not ZeroStack's site route file"
	top, ok := objectKeys(data)
	if !ok || len(top) != 1 {
		return false, bad
	}
	httpRaw, ok := top["http"]
	if !ok {
		return false, bad
	}
	httpObj, ok := objectKeys(httpRaw)
	if !ok || len(httpObj) != 1 {
		return false, bad
	}
	routersRaw, ok := httpObj["routers"]
	if !ok {
		return false, bad
	}
	var routers map[string]struct {
		Rule    string `json:"rule"`
		Service string `json:"service"`
	}
	if err := json.Unmarshal(routersRaw, &routers); err != nil || len(routers) == 0 || len(routers) > 2 {
		return false, bad
	}
	primary := proxy.RoutePrefix + site
	forms := "zerostack-forms-" + site
	for id, r := range routers {
		if r.Rule == "" {
			return false, bad
		}
		switch id {
		case primary:
			if r.Service != serviceName {
				return false, "site route points somewhere else"
			}
		case forms:
			if r.Service != formsServiceName {
				return false, "forms route points somewhere else"
			}
		default:
			return false, bad
		}
	}
	if _, ok := routers[primary]; !ok {
		return false, bad
	}
	return true, ""
}

func verifyCertFile(data []byte) (bool, string) {
	const bad = "not ZeroStack's certificate file"
	top, ok := objectKeys(data)
	if !ok || len(top) != 1 {
		return false, bad
	}
	tlsRaw, ok := top["tls"]
	if !ok {
		return false, bad
	}
	tlsObj, ok := objectKeys(tlsRaw)
	if !ok || len(tlsObj) != 1 {
		return false, bad
	}
	certsRaw, ok := tlsObj["certificates"]
	if !ok {
		return false, bad
	}
	var certs []struct {
		CertFile string `json:"certFile"`
		KeyFile  string `json:"keyFile"`
	}
	if err := json.Unmarshal(certsRaw, &certs); err != nil || len(certs) != 1 {
		return false, bad
	}
	if !strings.HasPrefix(certs[0].CertFile, "-----BEGIN CERTIFICATE-----") ||
		!strings.HasPrefix(certs[0].KeyFile, "-----BEGIN ") {
		return false, bad
	}
	return true, ""
}

func verifyPanelFile(data []byte) (bool, string) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err == nil {
		return verifyPanelJSON(top)
	}
	return verifyPanelYAML(data)
}

func verifyPanelJSON(top map[string]json.RawMessage) (bool, string) {
	const bad = "not ZeroStack's panel route (expected router/service zero-panel to " + panelUpstream + ")"
	if len(top) != 1 {
		return false, bad
	}
	httpRaw, ok := top["http"]
	if !ok {
		return false, bad
	}
	httpObj, ok := objectKeys(httpRaw)
	if !ok || len(httpObj) != 2 {
		return false, bad
	}
	routersRaw, ok := httpObj["routers"]
	if !ok {
		return false, bad
	}
	servicesRaw, ok := httpObj["services"]
	if !ok {
		return false, bad
	}
	var routers map[string]struct {
		Rule    string `json:"rule"`
		Service string `json:"service"`
	}
	var services map[string]cleanupService
	if err := json.Unmarshal(routersRaw, &routers); err != nil || len(routers) != 1 {
		return false, bad
	}
	if err := json.Unmarshal(servicesRaw, &services); err != nil || len(services) != 1 {
		return false, bad
	}
	r, ok := routers[proxy.PanelRouteID]
	if !ok || r.Service != proxy.PanelRouteID || !strings.Contains(r.Rule, "Host(") {
		return false, bad
	}
	s, ok := services[proxy.PanelRouteID]
	if !ok {
		return false, bad
	}
	urls := serviceURLs(s)
	if len(urls) != 1 || strings.TrimSuffix(urls[0], "/") != panelUpstream {
		return false, bad
	}
	return true, ""
}

type yamlLine struct {
	indent int
	text   string
}

func stripYAMLQuotes(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func yamlKeyValue(text string) (string, string, bool) {
	key, value, ok := strings.Cut(text, ":")
	if !ok {
		return "", "", false
	}
	return strings.Trim(strings.TrimSpace(key), `"'`), strings.TrimSpace(value), true
}

func yamlSection(lines []yamlLine, start, indent int) (block []yamlLine, next int) {
	for i := start; i < len(lines); i++ {
		if lines[i].indent <= indent {
			return block, i
		}
		block = append(block, lines[i])
	}
	return block, len(lines)
}

func yamlDirectKeys(block []yamlLine) (keys []string, childIndent int, ok bool) {
	childIndent = -1
	for _, l := range block {
		if childIndent == -1 || l.indent < childIndent {
			childIndent = l.indent
		}
	}
	if childIndent == -1 {
		return nil, 0, true
	}
	for _, l := range block {
		if l.indent != childIndent {
			continue
		}
		key, _, isKV := yamlKeyValue(l.text)
		if !isKV || key == "" || strings.HasPrefix(l.text, "-") {
			return nil, childIndent, false
		}
		keys = append(keys, key)
	}
	return keys, childIndent, true
}

var yamlURLRe = regexp.MustCompile(`(?i)(?:^|[\s{,\[])(?:-\s*)?url\s*:\s*(?:"([^"]*)"|'([^']*)'|([^\s,}\]]+))`)

// verifyPanelYAML checks the small block-YAML shape deploy/install.sh writes (and the
// equivalent example in the Traefik README): http.routers.zero-panel -> service zero-panel,
// and http.services.zero-panel with a server URL pointing at zerostack-control:8080.
func verifyPanelYAML(data []byte) (bool, string) {
	const bad = "not ZeroStack's panel route (expected router/service zero-panel to " + panelUpstream + ")"
	raw := strings.TrimPrefix(string(data), "\ufeff")
	lines := []yamlLine{}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "---" {
			continue
		}
		indent := 0
		for indent < len(line) && line[indent] == ' ' {
			indent++
		}
		if indent < len(line) && line[indent] == '\t' {
			return false, bad
		}
		lines = append(lines, yamlLine{indent: indent, text: trimmed})
	}
	if len(lines) == 0 || lines[0].indent != 0 || lines[0].text != "http:" {
		return false, bad
	}
	for _, l := range lines[1:] {
		if l.indent == 0 {
			return false, bad
		}
	}
	httpBlock := lines[1:]
	httpKeys, httpIndent, ok := yamlDirectKeys(httpBlock)
	if !ok || len(httpKeys) != 2 {
		return false, bad
	}
	if !((httpKeys[0] == "routers" && httpKeys[1] == "services") || (httpKeys[0] == "services" && httpKeys[1] == "routers")) {
		return false, bad
	}
	routersIdx, servicesIdx := -1, -1
	for i, l := range httpBlock {
		if l.indent == httpIndent {
			if l.text == "routers:" {
				routersIdx = i
			}
			if l.text == "services:" {
				servicesIdx = i
			}
		}
	}
	if routersIdx < 0 || servicesIdx < 0 {
		return false, bad
	}
	routersBlock, _ := yamlSection(httpBlock, routersIdx+1, httpIndent)
	servicesBlock, _ := yamlSection(httpBlock, servicesIdx+1, httpIndent)
	routerKeys, routerIndent, ok := yamlDirectKeys(routersBlock)
	if !ok || len(routerKeys) != 1 || routerKeys[0] != proxy.PanelRouteID {
		return false, bad
	}
	serviceKeys, serviceIndent, ok := yamlDirectKeys(servicesBlock)
	if !ok || len(serviceKeys) != 1 || serviceKeys[0] != proxy.PanelRouteID {
		return false, bad
	}
	hasService, hasRule := false, false
	for _, l := range routersBlock {
		if l.indent <= routerIndent {
			continue
		}
		key, value, ok := yamlKeyValue(l.text)
		if !ok {
			continue
		}
		switch key {
		case "service":
			if stripYAMLQuotes(value) != proxy.PanelRouteID {
				return false, bad
			}
			hasService = true
		case "rule":
			if stripYAMLQuotes(value) == "" || !strings.Contains(value, "Host(") {
				return false, bad
			}
			hasRule = true
		}
	}
	if !hasService || !hasRule {
		return false, bad
	}
	urls := []string{}
	for _, l := range servicesBlock {
		if l.indent <= serviceIndent {
			continue
		}
		for _, m := range yamlURLRe.FindAllStringSubmatch(l.text, -1) {
			u := m[1]
			if u == "" {
				u = m[2]
			}
			if u == "" {
				u = m[3]
			}
			if strings.TrimSuffix(u, "/") != panelUpstream {
				return false, bad
			}
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		return false, bad
	}
	return true, ""
}
