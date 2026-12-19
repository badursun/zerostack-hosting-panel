package traefik

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

const testPanelYAML = `http:
  routers:
    zero-panel:
      rule: Host(` + "`panel.example.com`" + `)
      entryPoints: [websecure]
      service: zero-panel
      tls: {}
  services:
    zero-panel:
      loadBalancer:
        servers:
          - url: "http://zerostack-control:8080"
`

func cleanupProvider(t *testing.T, dir string) *Provider {
	t.Helper()
	p, err := New(dir, []string{"websecure"}, "", "http://zerostack-origin:8081", "")
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = "http://zerostack-control:8082"
	return p
}

func TestPlanCleanupListsOnlyZeroStackFilesAndSkipsForeignContent(t *testing.T) {
	dir := t.TempDir()
	p := cleanupProvider(t, dir)
	ctx := context.Background()
	if err := p.Apply(ctx, []proxy.Route{
		{Site: "s_a", Domains: []string{"a.example.com"}},
		{Site: proxy.PreviewSite, Domains: []string{"p.example.com"}, NoForms: true},
	}); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	panel := write(proxy.PanelRouteFile, testPanelYAML)
	cert := write("zerostack-cert-s_a.yml", `{"tls":{"certificates":[{"certFile":"-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----\n","keyFile":"-----BEGIN PRIVATE KEY-----\nAA==\n-----END PRIVATE KEY-----\n"}]}}`)
	// A file with ZeroStack's name but foreign routing must be skipped, not removed.
	bad := write("zerostack-s_bad.yml", `{"http":{"routers":{"zerostack-site-s_bad":{"rule":"Host(`+"`bad.example.com`"+`)","service":"someone-else"}}}}`)
	// Other files are not ours at all and never listed.
	write("certs.yml", "tls: {}\n")
	write("10-other.yml", "http: {}\n")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "zerostack-s_nested.yml"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A symbolic link with our name is listed as skipped and its target is never read or removed.
	outside := t.TempDir()
	target := filepath.Join(outside, "outside.yml")
	if err := os.WriteFile(target, []byte(testPanelYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "zerostack-s_link.yml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	items, err := p.PlanCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]proxy.CleanupItem{}
	for _, it := range items {
		byName[filepath.Base(it.ID)] = it
	}
	for _, name := range []string{"zerostack-origin.yml", "zerostack-s_a.yml", "zerostack-s_preview.yml", "zerostack-cert-s_a.yml", proxy.PanelRouteFile} {
		it, ok := byName[name]
		if !ok || !it.Removable || it.Reason != "" {
			t.Fatalf("%s: want removable, got %+v", name, it)
		}
	}
	if !byName[proxy.PanelRouteFile].Panel {
		t.Fatal("panel route item does not carry the Panel flag")
	}
	if _, ok := byName["certs.yml"]; ok {
		t.Fatal("unrelated file was listed")
	}
	if _, ok := byName["zerostack-s_nested.yml"]; ok {
		t.Fatal("nested file was listed")
	}
	for _, name := range []string{"zerostack-s_bad.yml", "zerostack-s_link.yml"} {
		it, ok := byName[name]
		if !ok || it.Removable || it.Reason == "" {
			t.Fatalf("%s: want skipped, got %+v", name, it)
		}
	}
	if !strings.Contains(byName["zerostack-s_link.yml"].Reason, "symbolic link") {
		t.Fatalf("symlink reason: %q", byName["zerostack-s_link.yml"].Reason)
	}

	removed, err := p.RemoveCleanup(ctx, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 5 {
		t.Fatalf("removed %d: %v", len(removed), removed)
	}
	for _, path := range []string{panel, cert, filepath.Join(dir, "zerostack-origin.yml"), filepath.Join(dir, "zerostack-s_a.yml"), filepath.Join(dir, "zerostack-s_preview.yml")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s still exists: %v", path, err)
		}
	}
	for _, path := range []string{bad, filepath.Join(dir, "certs.yml"), filepath.Join(dir, "10-other.yml"), link, target} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("kept file %s missing: %v", path, err)
		}
	}
	// Running the same removal again is harmless (already missing files are not errors).
	again, err := p.RemoveCleanup(ctx, items)
	if err != nil || len(again) != 0 {
		t.Fatalf("second removal: removed=%v err=%v", again, err)
	}
	// A file whose content changed after listing is refused at removal time.
	if err := os.WriteFile(filepath.Join(dir, "zerostack-s_new.yml"), []byte(`{"http":{"routers":{"zerostack-site-s_new":{"rule":"Host(`+"`new.example.com`"+`)","service":"zerostack-origin"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "zerostack-s_new.yml"), []byte(`{"http":{"routers":{"other":{"rule":"Host(`+"`x`"+`)","service":"other"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = p.RemoveCleanup(ctx, []proxy.CleanupItem{{ID: filepath.Join(dir, "zerostack-s_new.yml"), Removable: true}})
	if err == nil {
		t.Fatal("changed file was removed without re-checking its content")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "zerostack-s_new.yml")); statErr != nil {
		t.Fatal("foreign file was deleted")
	}
}

func TestPanelRouteVerification(t *testing.T) {
	okCases := map[string]string{
		"installer": testPanelYAML,
		"readme inline": "http:\n" +
			"  routers:\n" +
			"    zero-panel:\n" +
			"      rule: Host(`panel.example.com`)\n" +
			"      entryPoints: [websecure]\n" +
			"      service: zero-panel\n" +
			"      tls: {certResolver: le}\n" +
			"  services:\n" +
			"    zero-panel:\n" +
			"      loadBalancer:\n" +
			"        servers: [{url: \"http://zerostack-control:8080\"}]\n",
		"json": `{"http":{"routers":{"zero-panel":{"rule":"Host(` + "`panel.example.com`" + `)","service":"zero-panel","entryPoints":["websecure"],"tls":{}}},"services":{"zero-panel":{"loadBalancer":{"servers":[{"url":"http://zerostack-control:8080"}]}}}}}`,
	}
	for name, body := range okCases {
		if ok, reason := verifyPanelFile([]byte(body)); !ok {
			t.Errorf("%s: rejected valid panel route: %s", name, reason)
		}
	}
	badCases := map[string]string{
		"other router":   "http:\n  routers:\n    other-panel:\n      rule: Host(`panel.example.com`)\n      service: other-panel\n  services:\n    other-panel:\n      loadBalancer:\n        servers:\n          - url: \"http://zerostack-control:8080\"\n",
		"other upstream": "http:\n  routers:\n    zero-panel:\n      rule: Host(`panel.example.com`)\n      service: zero-panel\n  services:\n    zero-panel:\n      loadBalancer:\n        servers:\n          - url: \"http://someone-else:8080\"\n",
		"other service":  "http:\n  routers:\n    zero-panel:\n      rule: Host(`panel.example.com`)\n      service: other-panel\n  services:\n    zero-panel:\n      loadBalancer:\n        servers:\n          - url: \"http://zerostack-control:8080\"\n",
		"extra router":   "http:\n  routers:\n    zero-panel:\n      rule: Host(`panel.example.com`)\n      service: zero-panel\n    other:\n      rule: Host(`other.example.com`)\n      service: other\n  services:\n    zero-panel:\n      loadBalancer:\n        servers:\n          - url: \"http://zerostack-control:8080\"\n",
		"not yaml":       "this is not a route file\n",
	}
	for name, body := range badCases {
		if ok, _ := verifyPanelFile([]byte(body)); ok {
			t.Errorf("%s: accepted foreign panel route", name)
		}
	}
}

func TestManagedContentVerification(t *testing.T) {
	dir := t.TempDir()
	p := cleanupProvider(t, dir)
	ctx := context.Background()
	if err := p.Apply(ctx, []proxy.Route{{Site: "s_a", Domains: []string{"a.example.com"}}}); err != nil {
		t.Fatal(err)
	}
	origin, err := os.ReadFile(filepath.Join(dir, "zerostack-origin.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, reason := p.verifyManaged(origin, cleanupOrigin, ""); !ok {
		t.Fatalf("generated origin file rejected: %s", reason)
	}
	if err := os.WriteFile(filepath.Join(dir, "zerostack-origin.yml"), []byte(`{"http":{"services":{"zerostack-origin":{"loadBalancer":{"servers":[{"url":"http://other:8081"}]}}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	badOrigin, _ := os.ReadFile(filepath.Join(dir, "zerostack-origin.yml"))
	if ok, _ := p.verifyManaged(badOrigin, cleanupOrigin, ""); ok {
		t.Fatal("origin file with another upstream accepted")
	}
	site, err := os.ReadFile(filepath.Join(dir, "zerostack-s_a.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, reason := verifySiteFile(site, "s_a"); !ok {
		t.Fatalf("generated site file rejected: %s", reason)
	}
	if ok, _ := verifySiteFile(site, "s_b"); ok {
		t.Fatal("site file accepted for another site")
	}
	if ok, _ := verifySiteFile([]byte(`{"http":{"routers":{"other":{"rule":"Host(`+"`x`"+`)","service":"zerostack-origin"}}}}`), "s_a"); ok {
		t.Fatal("foreign router accepted as site file")
	}
	if ok, _ := verifyCertFile([]byte(`{"tls":{"certificates":[{"certFile":"not a cert","keyFile":"not a key"}]}}`)); ok {
		t.Fatal("foreign cert file accepted")
	}
}
