package control

import (
	"context"
	"crypto/x509"
	"slices"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// cfDNSTruth is what the connected Cloudflare account stores for a domain. When Known,
// Cloudflare's records are the source of truth; public resolution can only tell whether the
// change has propagated yet.
type cfDNSTruth struct {
	Known   bool
	Missing bool
	Correct bool
	Proxied bool
	Detail  string
}

// cfDNSTruthForDomains reads the exact-name A/AAAA/CNAME records from Cloudflare for every
// domain whose zone belongs to a connected account. Domains without a readable Cloudflare
// record are left out so the caller keeps the public DNS result.
func (s *Server) cfDNSTruthForDomains(ctx context.Context, domains []string) map[string]cfDNSTruth {
	out := map[string]cfDNSTruth{}
	if len(domains) == 0 {
		return out
	}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil || len(accounts) == 0 {
		return out
	}
	zones, _, _ := s.collectCFZones(ctx, accounts)
	if len(zones) == 0 {
		return out
	}
	for _, domain := range domains {
		z, ok := matchCFZone(domain, zones)
		if !ok {
			continue
		}
		truth, ok := s.cfDNSTruthForZone(ctx, z, domain)
		if ok {
			out[domain] = truth
		}
	}
	return out
}

func (s *Server) cfDNSTruthForDomain(ctx context.Context, domain string) (cfDNSTruth, bool) {
	truth, ok := s.cfDNSTruthForDomains(ctx, []string{domain})[domain]
	return truth, ok
}

func (s *Server) cfDNSTruthForZone(ctx context.Context, z cfZoneRef, domain string) (cfDNSTruth, bool) {
	records, err := s.cf.ListDNSRecords(ctx, z.Token, z.ID, domain)
	if err != nil {
		return cfDNSTruth{}, false
	}
	desired, err := s.cfPublicDNSRecords(domain)
	if err != nil {
		return cfDNSTruth{}, false
	}
	existing := []cloudflare.DNSRecord{}
	for _, r := range records {
		r = canonicalCFRecord(r)
		if r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME" {
			continue
		}
		if !strings.EqualFold(r.Name, domain) {
			continue
		}
		existing = append(existing, r)
	}
	sortCFRecords(existing, false)
	truth := cfDNSTruth{Known: true, Missing: len(existing) == 0}
	if len(existing) > 0 {
		truth.Proxied = slices.ContainsFunc(existing, func(r cloudflare.DNSRecord) bool { return r.Proxied })
		truth.Correct = len(cfDNSChanges(existing, desired)) == 0
		if !truth.Correct {
			parts := make([]string, 0, len(existing))
			for _, r := range existing {
				parts = append(parts, r.Content)
			}
			truth.Detail = strings.Join(parts, ", ")
		}
	}
	return truth, true
}

// applyCFDNSTruth makes Cloudflare's record the DNS source of truth. When Cloudflare is
// correct but public DNS has not caught up yet, the domain is propagating (yellow), not a
// mismatch (red).
func applyCFDNSTruth(st *proxy.DomainState, truth cfDNSTruth) {
	if !truth.Known {
		return
	}
	if truth.Correct {
		expected := proxy.DNSOK
		if truth.Proxied {
			expected = proxy.DNSProxied
		}
		if st.DNS != expected {
			st.DNS = proxy.DNSPropagating
			st.DNSDetail = ""
		}
		return
	}
	if truth.Missing {
		st.DNS = proxy.DNSMissing
		st.DNSDetail = ""
		return
	}
	st.DNS = proxy.DNSMismatch
	st.DNSDetail = truth.Detail
}

func (s *Server) checkDomainState(ctx context.Context, domain, site string, own *x509.Certificate) proxy.DomainState {
	st := s.checker.CheckCert(ctx, domain, site, own)
	if truth, ok := s.cfDNSTruthForDomain(ctx, domain); ok {
		applyCFDNSTruth(&st, truth)
	}
	return st
}
