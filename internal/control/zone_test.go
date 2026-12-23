package control

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
	"golang.org/x/net/dns/dnsmessage"
)

// countingCFTransport counts GET /zones calls made by the Cloudflare client.
type countingCFTransport struct {
	base  http.RoundTripper
	calls atomic.Int32
}

func (c *countingCFTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Path == "/zones" {
		c.calls.Add(1)
	}
	return c.base.RoundTrip(r)
}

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
	t.Parallel()
	ctx := context.Background()

	// A zone from a connected Cloudflare account wins, even when it is a sub-zone the static
	// suffix table would shorten to the parent domain.
	fake := newFakeCloudflare(t)
	fake.add("tok-zone", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "team.example.com"}}})
	e := newCFEnv(t, fake)
	e.s.cfg.DNSServer = fakeZoneResolver(t, map[string]bool{"corp.example.com.tr": true}, nil)
	cookie, csrf := e.login()
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-zone"}`); rec.Code != 201 {
		t.Fatalf("connect account: %d %s", rec.Code, rec.Body.String())
	}
	if got := e.s.zoneForHost(ctx, "app.team.example.com"); got != "team.example.com" {
		t.Fatalf("Cloudflare zone = %q, want team.example.com", got)
	}

	// When no connected zone matches, the shared previewhost NS lookup through the configured
	// DNS server is used.
	if got := e.s.zoneForHost(ctx, "panel.corp.example.com.tr"); got != "corp.example.com.tr" {
		t.Fatalf("DNS NS zone = %q, want corp.example.com.tr", got)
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
	t.Parallel()
	// The suggestion the API returns comes from previewhost.PreviewFor, the same rule the
	// installer and control use for the default preview host:
	// panel one level below the zone -> <first label>-preview.<zone>; panel == zone -> p.<zone>.
	for _, c := range []struct {
		panel, zone, want string
		ok                bool
	}{
		{"zerostack.example.com.tr", "example.com.tr", "zerostack-preview.example.com.tr", true},
		{"example.com.tr", "example.com.tr", "p.example.com.tr", true},
		{"panel.example.com", "example.com", "panel-preview.example.com", true},
		{"a.b.example.com", "example.com", "", false},
	} {
		got, ok := previewhost.PreviewFor(c.panel, c.zone)
		if got != c.want || ok != c.ok {
			t.Errorf("PreviewFor(%s, %s) = %q,%v want %q,%v", c.panel, c.zone, got, ok, c.want, c.ok)
		}
	}
}

func TestZoneForHostCachesCloudflareZonesAndInvalidates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := newFakeCloudflare(t)
	fake.add("tok-one", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "team.example.com"}}})
	fake.add("tok-two", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z2", Name: "other.example.com"}}})
	e := newCFEnv(t, fake)
	base := fake.srv.Client().Transport
	if base == nil {
		base = http.DefaultTransport
	}
	ct := &countingCFTransport{base: base}
	e.s.cf = cloudflare.NewClient(fake.srv.URL, &http.Client{Transport: ct})
	now := time.Unix(1_800_000_000, 0)
	e.s.now = func() time.Time { return now }
	cookie, csrf := e.login()
	connect := func(token string) string {
		t.Helper()
		rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"`+token+`"}`)
		if rec.Code != 201 {
			t.Fatalf("connect %s: %d %s", token, rec.Code, rec.Body.String())
		}
		var created cfAccountView
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
		return created.ID
	}

	id1 := connect("tok-one")
	// N domains in one pass ask Cloudflare once per account, not once per domain.
	for _, host := range []string{"a.team.example.com", "b.team.example.com", "c.team.example.com"} {
		if got := e.s.zoneForHost(ctx, host); got != "team.example.com" {
			t.Fatalf("zoneForHost(%s) = %q", host, got)
		}
	}
	if got := ct.calls.Load(); got != 1 {
		t.Fatalf("zone lists fetched = %d, want 1 for one account", got)
	}
	// Still cached inside the TTL.
	now = now.Add(6 * time.Minute)
	if got := e.s.zoneForHost(ctx, "d.team.example.com"); got != "team.example.com" || ct.calls.Load() != 1 {
		t.Fatalf("cached lookup: zone=%q calls=%d", got, ct.calls.Load())
	}
	// After the TTL a new call refreshes the list.
	now = now.Add(5 * time.Minute)
	if got := e.s.zoneForHost(ctx, "e.team.example.com"); got != "team.example.com" || ct.calls.Load() != 2 {
		t.Fatalf("expired lookup: zone=%q calls=%d", got, ct.calls.Load())
	}
	// Adding an account invalidates the cache; the next check asks every account once.
	id2 := connect("tok-two")
	if ct.calls.Load() != 2 {
		t.Fatalf("connect fetched zones: %d", ct.calls.Load())
	}
	if got := e.s.zoneForHost(ctx, "x.other.example.com"); got != "other.example.com" || ct.calls.Load() != 4 {
		t.Fatalf("after adding account: zone=%q calls=%d", got, ct.calls.Load())
	}
	// A second pass uses both cached lists.
	if got := e.s.zoneForHost(ctx, "y.team.example.com"); got != "team.example.com" || ct.calls.Load() != 4 {
		t.Fatalf("after add cached pass: zone=%q calls=%d", got, ct.calls.Load())
	}
	// Removing an account invalidates the cache too.
	if rec := e.do(req{method: "DELETE", path: "/api/cloudflare/accounts/" + id2, cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 200 {
		t.Fatalf("remove account: %d %s", rec.Code, rec.Body.String())
	}
	if got := e.s.zoneForHost(ctx, "z.team.example.com"); got != "team.example.com" || ct.calls.Load() != 5 {
		t.Fatalf("after removing account: zone=%q calls=%d", got, ct.calls.Load())
	}
	// Replacing the token under the same account id cannot reuse the old cached zones.
	if err := e.s.secrets.Set(ctx, cfTokenSecret(id1), "tok-two"); err != nil {
		t.Fatal(err)
	}
	if got := e.s.zoneForHost(ctx, "x.other.example.com"); got != "other.example.com" || ct.calls.Load() != 6 {
		t.Fatalf("after token change: zone=%q calls=%d", got, ct.calls.Load())
	}
}

// slowZonesTransport holds every zone listing for a while, as a slow Cloudflare API would.
type slowZonesTransport struct {
	base  http.RoundTripper
	delay time.Duration
	calls atomic.Int32
}

func (s *slowZonesTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Path == "/zones" {
		s.calls.Add(1)
		select {
		case <-time.After(s.delay):
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	return s.base.RoundTrip(r)
}

// A check whose short budget ends while Cloudflare is still listing zones goes on without them, but
// the listing is not cut off with it: it finishes, fills the cache, and the next check uses it
// without asking again. Callers at the same time share one listing.
func TestSlowZoneListingOutlivesAShortCheck(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-slow", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "team.example.com"}}})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-slow"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	base := fake.srv.Client().Transport
	if base == nil {
		base = http.DefaultTransport
	}
	slow := &slowZonesTransport{base: base, delay: 300 * time.Millisecond}
	e.s.cf = cloudflare.NewClient(fake.srv.URL, &http.Client{Transport: slow})
	e.s.invalidateCFZoneCache()
	accounts, err := e.s.cloudflareAccounts(context.Background())
	if err != nil || len(accounts) != 1 {
		t.Fatalf("accounts=%v err=%v", accounts, err)
	}

	short := func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, code := e.s.cachedCFZones(ctx, accounts[0])
		return code
	}
	if code := short(); code != cloudflare.CodeTimeout {
		t.Fatalf("short check: code %q, want %q", code, cloudflare.CodeTimeout)
	}
	if code := short(); code != cloudflare.CodeTimeout {
		t.Fatalf("second short check: code %q", code)
	}
	if got := slow.calls.Load(); got != 1 {
		t.Fatalf("zone listings = %d, want one shared listing", got)
	}
	// The listing goes on and fills the cache; a check after it gets the zones at once.
	deadline := time.Now().Add(5 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		zones, code := e.s.cachedCFZones(ctx, accounts[0])
		cancel()
		if code == "" && len(zones) == 1 && zones[0].ID == "z1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("zones never cached: %v %q", zones, code)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := slow.calls.Load(); got != 1 {
		t.Fatalf("zone listings = %d after the cache filled, want 1", got)
	}
	if got := e.s.zoneForHost(context.Background(), "a.team.example.com"); got != "team.example.com" {
		t.Fatalf("zoneForHost = %q", got)
	}
}
