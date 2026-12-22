package control

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
	"golang.org/x/net/dns/dnsmessage"
)

// fakeZoneResolver answers NS and SOA queries for the listed zone apexes and NXDOMAIN for
// everything else. It is the same NS/SOA probe previewhost.Zone uses through a custom resolver.
func fakeZoneResolver(t *testing.T, nsZones, soaZones map[string]bool) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:n])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			name := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
			wantNS := q.Type == dnsmessage.TypeNS && q.Class == dnsmessage.ClassINET && nsZones[name]
			wantSOA := q.Type == dnsmessage.TypeSOA && q.Class == dnsmessage.ClassINET && soaZones[name]
			answer := wantNS || wantSOA
			rcode := dnsmessage.RCodeSuccess
			if !answer {
				rcode = dnsmessage.RCodeNameError
			}
			b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, RCode: rcode})
			b.EnableCompression()
			if err := b.StartQuestions(); err != nil {
				continue
			}
			_ = b.Question(q)
			if answer {
				if err := b.StartAnswers(); err != nil {
					continue
				}
				rh := dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: dnsmessage.ClassINET, TTL: 60}
				if wantNS {
					_ = b.NSResource(rh, dnsmessage.NSResource{NS: dnsmessage.MustNewName("ns1." + name + ".")})
				} else {
					_ = b.SOAResource(rh, dnsmessage.SOAResource{
						NS: dnsmessage.MustNewName("ns1." + name + "."), MBox: dnsmessage.MustNewName("hostmaster." + name + "."),
						Serial: 1, Refresh: 3600, Retry: 600, Expire: 86400, MinTTL: 60,
					})
				}
			}
			msg, err := b.Finish()
			if err != nil {
				continue
			}
			_, _ = conn.WriteTo(msg, addr)
		}
	}()
	return conn.LocalAddr().String()
}

func TestZoneForHostUsesCloudflareThenDNSThenStatic(t *testing.T) {
	ctx := context.Background()

	// A zone from a connected Cloudflare account wins, even when it is a sub-zone the static
	// suffix table would shorten to the parent domain.
	fake := newFakeCloudflare(t)
	fake.add("tok-zone", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "team.example.com"}}})
	e := newCFEnv(t, fake)
	e.s.cfg.DNSServer = fakeZoneResolver(t, map[string]bool{"corp.adjans.com.tr": true}, nil)
	cookie, csrf := e.login()
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-zone"}`); rec.Code != 201 {
		t.Fatalf("connect account: %d %s", rec.Code, rec.Body.String())
	}
	if got := e.s.zoneForHost(ctx, "app.team.example.com"); got != "team.example.com" {
		t.Fatalf("Cloudflare zone = %q, want team.example.com", got)
	}

	// When no connected zone matches, the shared previewhost NS lookup through the configured
	// DNS server is used.
	if got := e.s.zoneForHost(ctx, "panel.corp.adjans.com.tr"); got != "corp.adjans.com.tr" {
		t.Fatalf("DNS NS zone = %q, want corp.adjans.com.tr", got)
	}

	// A zone that answers SOA only is found through the fallback.
	e3 := newEnvWith(t, func(c *config.Config) {
		c.DNSServer = fakeZoneResolver(t, nil, map[string]bool{"soa.example.com": true})
	})
	if got := e3.s.zoneForHost(ctx, "app.soa.example.com"); got != "soa.example.com" {
		t.Fatalf("DNS SOA zone = %q, want soa.example.com", got)
	}

	// With no accounts and no DNS zone answer the static table is the last fallback.
	e2 := newEnvWith(t, func(c *config.Config) {
		c.DNSServer = fakeZoneResolver(t, nil, nil)
	})
	if got := e2.s.zoneForHost(ctx, "www.example.net"); got != "example.net" {
		t.Fatalf("static zone = %q, want example.net", got)
	}
}

func TestZoneSuggestionMatchesPreviewRule(t *testing.T) {
	// The suggestion the API returns comes from previewhost.PreviewFor, the same rule the
	// installer and control use for the default preview host:
	// panel one level below the zone -> <first label>-preview.<zone>; panel == zone -> p.<zone>.
	for _, c := range []struct {
		panel, zone, want string
		ok                bool
	}{
		{"zerostack.adjans.com.tr", "adjans.com.tr", "zerostack-preview.adjans.com.tr", true},
		{"adjans.com.tr", "adjans.com.tr", "p.adjans.com.tr", true},
		{"panel.example.com", "example.com", "panel-preview.example.com", true},
		{"a.b.example.com", "example.com", "", false},
	} {
		got, ok := previewhost.PreviewFor(c.panel, c.zone)
		if got != c.want || ok != c.ok {
			t.Errorf("PreviewFor(%s, %s) = %q,%v want %q,%v", c.panel, c.zone, got, ok, c.want, c.ok)
		}
	}
}
