package control

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

const testCloudflareEdgeIP = "104.21.1.2" // scan-private:allow (Cloudflare published ranges)

type checkedDomain struct {
	Name                string `json:"name"`
	DNSState            string `json:"dns_state"`
	DNSDetail           string `json:"dns_detail"`
	DNSPropagatingSince *int64 `json:"dns_propagating_since"`
}

func activeTestZone() cloudflare.Zone {
	return cloudflare.Zone{ID: "z1", Name: "example.com", Status: "active", NameServers: []string{"ns1.example.com", "ns2.example.com"}}
}

func stubCheckerNetwork(e *env) {
	e.s.checker.ZoneFor = func(context.Context, string) string { return "example.com" }
	e.s.checker.EdgeAddr = "127.0.0.1:1"
}

func stubDelegatedNS(e *env) {
	e.s.domainNSLookup = func(context.Context, string) ([]string, error) {
		return []string{"NS1.example.com.", "ns2.example.com"}, nil
	}
}

func checkSiteDomains(t *testing.T, e *env, cookie *http.Cookie, csrf, siteID string) map[string]checkedDomain {
	t.Helper()
	rec := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/domains/check", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("check domains: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Site struct {
			Domains []checkedDomain `json:"domains"`
		} `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	byName := map[string]checkedDomain{}
	for _, d := range out.Site.Domains {
		byName[d.Name] = d
	}
	return byName
}

func TestCloudflareDNSRecordIsSourceOfTruth(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	modified := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		records    []fakeCFRecord
		resolved   func(context.Context, string) ([]netip.Addr, error)
		age        time.Duration
		wantState  string
		wantDetail string
	}{
		{
			name:    "correct proxied record while public resolver is stale",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
			},
			wantState: "propagating",
		},
		{
			name:    "proxied record while public resolution is still unproxied",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
			},
			wantState: "propagating",
		},
		{
			name:    "correct proxied record and public resolution caught up",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}, nil
			},
			wantState:  "proxied",
			wantDetail: testCloudflareEdgeIP,
		},
		{
			name:    "unproxied record while public resolution is still proxied",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: false, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}, nil
			},
			wantState: "propagating",
		},
		{
			name:    "correct unproxied record and public resolution caught up",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: false}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
			},
			wantState:  "ok",
			wantDetail: "192.0.2.10",
		},
		{
			name:    "wrong Cloudflare record overrides a public answer",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "198.51.100.7", TTL: 1, Proxied: true}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
			},
			wantState:  "mismatch",
			wantDetail: "198.51.100.7",
		},
		{
			name:    "missing Cloudflare record overrides a cached public answer",
			records: nil,
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}, nil
			},
			wantState: "nxdomain",
		},
		{
			name:    "correct record still different publicly after an hour is stale propagating",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
			},
			age:       2 * time.Hour,
			wantState: "propagating_stale",
		},
		{
			name:    "long TTL keeps propagation within its doubled TTL",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 7200, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
			},
			age:       3 * time.Hour,
			wantState: "propagating",
		},
		{
			name:    "long TTL eventually becomes stale after twice the TTL",
			records: []fakeCFRecord{{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 7200, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)}},
			resolved: func(context.Context, string) ([]netip.Addr, error) {
				return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
			},
			age:       5 * time.Hour,
			wantState: "propagating_stale",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeCloudflare(t)
			fake.add("tok-valid", &fakeCFAccount{
				zones:   []cloudflare.Zone{activeTestZone()},
				records: map[string][]fakeCFRecord{"z1": tc.records},
			})
			e := newCFEnv(t, fake)
			stubCheckerNetwork(e)
			stubCheckerNetwork(e)
			age := tc.age
			if age == 0 {
				age = 10 * time.Minute
			}
			e.s.now = func() time.Time { return modified.Add(age) }
			stubDelegatedNS(e)
			e.s.cfg.PublicIPs = "192.0.2.10"
			e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
			e.s.checker.LookupIP = tc.resolved
			cookie, csrf := e.login()
			connectDNSAccount(t, e, cookie, csrf, "tok-valid")
			siteID := e.createSite(cookie, csrf, "DNS Truth", "a.example.com")
			got := checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
			if got.DNSState != tc.wantState || got.DNSDetail != tc.wantDetail {
				t.Fatalf("dns = %q (%q), want %q (%q)", got.DNSState, got.DNSDetail, tc.wantState, tc.wantDetail)
			}
			if tc.wantState == "propagating" || tc.wantState == "propagating_stale" {
				rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare", cookie: cookie})
				if rec.Code != http.StatusOK {
					t.Fatalf("cloudflare status: %d %s", rec.Code, rec.Body.String())
				}
				var cf struct {
					Domains []struct {
						Domain          string `json:"domain"`
						Proxied         *bool  `json:"proxied"`
						RecordUpdatedAt *int64 `json:"record_updated_at"`
					} `json:"domains"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &cf); err != nil {
					t.Fatal(err)
				}
				wantProxied := tc.records[0].Proxied
				if len(cf.Domains) != 1 || cf.Domains[0].Proxied == nil || *cf.Domains[0].Proxied != wantProxied ||
					cf.Domains[0].RecordUpdatedAt == nil || *cf.Domains[0].RecordUpdatedAt != modified.UnixMilli() {
					t.Fatalf("cloudflare domain status = %s", rec.Body.String())
				}
			}
		})
	}
}

func TestCloudflareDNSTruthFallsBackWhenAPICannotBeRead(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:   []cloudflare.Zone{activeTestZone()},
		missing: map[string]bool{"dns_read": true},
	})
	e := newCFEnv(t, fake)
	stubCheckerNetwork(e)
	stubDelegatedNS(e)
	e.s.cfg.PublicIPs = "192.0.2.10"
	e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}, nil
	}
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	siteID := e.createSite(cookie, csrf, "DNS Fallback", "a.example.com")
	got := checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "proxied" {
		t.Fatalf("dns = %q, want public result proxied", got.DNSState)
	}
}

func TestCloudflareDNSTruthSkipsInactiveOrUndelegatedZones(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	for _, tc := range []struct {
		name      string
		zone      cloudflare.Zone
		zoneNS    []string
		wantState string
	}{
		{
			name:   "pending zone",
			zone:   cloudflare.Zone{ID: "z1", Name: "example.com", Status: "pending", NameServers: []string{"ns1.example.com", "ns2.example.com"}},
			zoneNS: []string{"ns1.example.com", "ns2.example.com"}, wantState: "ok",
		},
		{
			name:   "different public nameservers",
			zone:   activeTestZone(),
			zoneNS: []string{"ns1.other.example", "ns2.other.example"}, wantState: "ok",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeCloudflare(t)
			fake.add("tok-valid", &fakeCFAccount{
				zones:   []cloudflare.Zone{tc.zone},
				records: map[string][]fakeCFRecord{},
			})
			e := newCFEnv(t, fake)
			stubCheckerNetwork(e)
			e.s.domainNSLookup = func(context.Context, string) ([]string, error) { return tc.zoneNS, nil }
			e.s.cfg.PublicIPs = "192.0.2.10"
			e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
			e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
			}
			cookie, csrf := e.login()
			connectDNSAccount(t, e, cookie, csrf, "tok-valid")
			siteID := e.createSite(cookie, csrf, "No Truth", "a.example.com")
			got := checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
			if got.DNSState != tc.wantState {
				t.Fatalf("dns = %q, want public result %q", got.DNSState, tc.wantState)
			}
		})
	}
}

func TestCloudflareDNSRecordWildcardMatchesSubdomain(t *testing.T) {
	t.Parallel()
	modified := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{activeTestZone()},
		records: map[string][]fakeCFRecord{"z1": {
			{ID: "w1", Type: "A", Name: "*.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)},
		}},
	})
	e := newCFEnv(t, fake)
	stubCheckerNetwork(e)
	e.s.now = func() time.Time { return modified.Add(5 * time.Minute) }
	stubDelegatedNS(e)
	e.s.cfg.PublicIPs = "192.0.2.10"
	e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "www.example.com", IsNotFound: true}
	}
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	siteID := e.createSite(cookie, csrf, "Wildcard", "www.example.com")
	got := checkSiteDomains(t, e, cookie, csrf, siteID)["www.example.com"]
	if got.DNSState != "propagating" {
		t.Fatalf("wildcard dns = %q, want propagating", got.DNSState)
	}
}

func TestRestartCertificateRefusesWhileDNSPropagates(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	modified := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{activeTestZone()},
		records: map[string][]fakeCFRecord{"z1": {
			{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)},
		}},
	})
	e := newCFEnv(t, fake)
	stubCheckerNetwork(e)
	e.s.now = func() time.Time { return modified.Add(5 * time.Minute) }
	stubDelegatedNS(e)
	e.s.cfg.PublicIPs = "192.0.2.10"
	e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
	}
	e.s.provider = &fakeProxy{}
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	siteID := e.createSite(cookie, csrf, "Retry", "a.example.com")
	rec := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/domains/a.example.com/certificate", "{}")
	if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "domain.dns_first" {
		t.Fatalf("restart certificate while propagating: %d %s", rec.Code, rec.Body.String())
	}
}

type blockZonesTransport struct{ base http.RoundTripper }

func (t blockZonesTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/zones") {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return t.base.RoundTrip(req)
}

func TestSlowCloudflareAPIStillUsesPublicDNSResult(t *testing.T) {
	modified := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{activeTestZone()},
		records: map[string][]fakeCFRecord{"z1": {
			{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true, ModifiedOn: modified.Format(time.RFC3339)},
		}},
	})
	e := newCFEnv(t, fake)
	stubCheckerNetwork(e)
	e.s.now = func() time.Time { return modified.Add(5 * time.Minute) }
	stubDelegatedNS(e)
	e.s.cfg.PublicIPs = "192.0.2.10"
	e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	baseCtxAlive := false
	e.s.checker.LookupIP = func(ctx context.Context, _ string) ([]netip.Addr, error) {
		baseCtxAlive = ctx.Err() == nil
		return []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}, nil
	}
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	// Cloudflare API hangs until the best-effort truth context expires.
	e.s.cf = cloudflare.NewClient(fake.srv.URL, &http.Client{Transport: blockZonesTransport{fake.srv.Client().Transport}})
	oldTimeout := cfDNSTruthTimeout
	cfDNSTruthTimeout = 60 * time.Millisecond
	defer func() { cfDNSTruthTimeout = oldTimeout }()
	siteID := e.createSite(cookie, csrf, "Slow CF", "a.example.com")
	got := checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "proxied" {
		t.Fatalf("dns = %q, want public result proxied despite slow Cloudflare API", got.DNSState)
	}
	if !baseCtxAlive {
		t.Fatal("CheckCert lookup ran with a cancelled context after the Cloudflare timeout")
	}
}

func TestCloudflareDNSFirstSeenTracksMissingModifiedOn(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	now := base
	publicMatches := true
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{activeTestZone()},
		records: map[string][]fakeCFRecord{"z1": {
			{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true},
		}},
	})
	e := newCFEnv(t, fake)
	e.s.now = func() time.Time { return now }
	stubCheckerNetwork(e)
	stubDelegatedNS(e)
	e.s.cfg.PublicIPs = "192.0.2.10"
	e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		if publicMatches {
			return []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
	}
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	siteID := e.createSite(cookie, csrf, "First Seen", "a.example.com")
	// Public DNS matches the proxied Cloudflare record: no propagation window is stored.
	got := checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "proxied" || got.DNSPropagatingSince != nil {
		t.Fatalf("matching public DNS: %+v", got)
	}
	// The public answer starts differing later; the window starts now, not when the record
	// was first seen.
	now = base.Add(2 * time.Hour)
	publicMatches = false
	got = checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "propagating" || got.DNSPropagatingSince == nil || *got.DNSPropagatingSince != now.UnixMilli() {
		t.Fatalf("diverged: %+v", got)
	}
	now = base.Add(3*time.Hour + time.Minute)
	got = checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "propagating_stale" || got.DNSPropagatingSince == nil || *got.DNSPropagatingSince != base.Add(2*time.Hour).UnixMilli() {
		t.Fatalf("still different after an hour: %+v", got)
	}
	// Matching again clears the window; a later divergence gets a new start time.
	publicMatches = true
	got = checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "proxied" || got.DNSPropagatingSince != nil {
		t.Fatalf("matched again: %+v", got)
	}
	now = base.Add(4 * time.Hour)
	publicMatches = false
	got = checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "propagating" || got.DNSPropagatingSince == nil || *got.DNSPropagatingSince != now.UnixMilli() {
		t.Fatalf("second divergence: %+v", got)
	}
	// A wrong Cloudflare record clears the window; fixing it starts a new one.
	fake.mu.Lock()
	fake.accounts["tok-valid"].records["z1"][0].Content = "198.51.100.7"
	fake.mu.Unlock()
	now = base.Add(5 * time.Hour)
	got = checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "mismatch" || got.DNSPropagatingSince != nil {
		t.Fatalf("wrong Cloudflare record: %+v", got)
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].records["z1"][0].Content = "192.0.2.10"
	fake.mu.Unlock()
	now = base.Add(6 * time.Hour)
	got = checkSiteDomains(t, e, cookie, csrf, siteID)["a.example.com"]
	if got.DNSState != "propagating" || got.DNSPropagatingSince == nil || *got.DNSPropagatingSince != now.UnixMilli() {
		t.Fatalf("after fix: %+v", got)
	}
}

func TestCloudflareDNSWildcardDoesNotCoverExactNonAddressName(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{activeTestZone()},
		records: map[string][]fakeCFRecord{"z1": {
			{ID: "w1", Type: "A", Name: "*.example.com", Content: "192.0.2.10", TTL: 1, Proxied: true},
			{ID: "txt1", Type: "TXT", Name: "www.example.com", Content: "v=spf1 -all", TTL: 300},
		}},
	})
	e := newCFEnv(t, fake)
	stubCheckerNetwork(e)
	stubDelegatedNS(e)
	e.s.cfg.PublicIPs = "192.0.2.10"
	e.s.checker.PublicIPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "www.example.com", IsNotFound: true}
	}
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	siteID := e.createSite(cookie, csrf, "Exact TXT", "www.example.com")
	got := checkSiteDomains(t, e, cookie, csrf, siteID)["www.example.com"]
	if got.DNSState != "nxdomain" {
		t.Fatalf("exact TXT name must not inherit wildcard A record: %+v", got)
	}
}
