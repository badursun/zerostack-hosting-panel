package control

import (
	"context"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
)

// The shared layer is wired with the panel's audit log and preview host.
func TestSiteOpsWiring(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Alpha", "alpha.example.com")
	ctx := context.Background()
	agent := siteops.Principal{Kind: siteops.KindAgent, ID: "sess-1", SiteIDs: []string{site}}
	d, err := e.s.ops.CreateDraft(ctx, agent, site)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ops.Write(ctx, agent, siteops.Target{SiteID: site}, "/x.html", []byte("x")); err == nil {
		t.Fatal("agent wrote live")
	}
	rec := e.do(req{method: "GET", path: "/api/audit?action=file.write", cookie: cookie})
	body := rec.Body.String()
	if !strings.Contains(body, `"actor":"agent:sess-1"`) || !strings.Contains(body, `"result":"denied"`) {
		t.Fatalf("audit: %s", body)
	}
	if e.s.cfg.PreviewHost != "" {
		if link, _, err := e.s.ops.PreviewLink(ctx, agent, d.ID); err != nil || !strings.HasPrefix(link, e.s.cfg.PreviewURL) {
			t.Fatalf("preview link: %q %v", link, err)
		}
	}
}
