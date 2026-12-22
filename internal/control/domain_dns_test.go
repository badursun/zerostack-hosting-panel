package control

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

const testCloudflareEdgeIP = "104.21.1.2" // scan-private:allow (Cloudflare published ranges)

type checkedDomain struct {
	Name      string `json:"name"`
	DNSState  string `json:"dns_state"`
	DNSDetail string `json:"dns_detail"`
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
	modified := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		records    []fakeCFRecord
		resolved   func(context.Context, string) ([]netip.Addr, error)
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeCloudflare(t)
			fake.add("tok-valid", &fakeCFAccount{
				zones:   []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
				records: map[string][]fakeCFRecord{"z1": tc.records},
			})
			e := newCFEnv(t, fake)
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
			if tc.wantState == "propagating" {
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
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:   []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		missing: map[string]bool{"dns_read": true},
	})
	e := newCFEnv(t, fake)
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
