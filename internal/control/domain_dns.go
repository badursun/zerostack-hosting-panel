package control

import (
	"context"
	"crypto/x509"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// cfDNSTruthTimeout bounds the best-effort Cloudflare API/delegation check so it never
// consumes the CheckCert budget or delays a domain observation for long. Tests may lower it.
var cfDNSTruthTimeout = 3 * time.Second

// cfDNSStaleAfter changes the propagating message after an hour of correct Cloudflare
// records while public DNS keeps answering differently.
const cfDNSStaleAfter = time.Hour

// cfDNSTruth is what the connected Cloudflare account stores for a domain. When Known,
// Cloudflare's records are the source of truth; public resolution can only tell whether the
// change has propagated yet.
type cfDNSTruth struct {
	Known      bool
	Missing    bool
	Correct    bool
	Proxied    bool
	Detail     string
	UpdatedAt  time.Time
	StaleAfter time.Duration
}

// cfDNSTruthForDomains reads the exact-name (or matching wildcard) A/AAAA/CNAME records from
// Cloudflare for domains whose active, delegated zone belongs to a connected account. Any
// failure, timeout, inactive zone or different nameserver set leaves the domain out so the
// caller keeps the public DNS result.
func (s *Server) cfDNSTruthForDomains(ctx context.Context, domains []string) map[string]cfDNSTruth {
	out := map[string]cfDNSTruth{}
	if len(domains) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, cfDNSTruthTimeout)
	defer cancel()
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil || len(accounts) == 0 {
		return out
	}
	zones := s.collectCachedCFZones(ctx, accounts)
	if len(zones) == 0 {
		return out
	}
	for _, domain := range domains {
		if ctx.Err() != nil {
			break
		}
		z, ok := matchCFZone(domain, zones)
		if !ok || !strings.EqualFold(strings.TrimSpace(z.Status), "active") {
			continue
		}
		if !s.cfZoneDelegated(ctx, domain, z) {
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

// cfZoneDelegated confirms both that Cloudflare considers the zone active and that the
// domain's current public NS records are the zone's Cloudflare nameservers.
func (s *Server) cfZoneDelegated(ctx context.Context, domain string, z cfZoneRef) bool {
	if len(z.NameServers) == 0 {
		return false
	}
	actual, err := s.lookupDomainNS(ctx, domain)
	if err != nil {
		return false
	}
	return sameNSNames(actual, z.NameServers)
}

func (s *Server) lookupDomainNS(ctx context.Context, domain string) ([]string, error) {
	if s.domainNSLookup != nil {
		names, err := s.domainNSLookup(ctx, domain)
		return normalizeNSNames(names), err
	}
	resolver := dnsResolver(s.cfg.DNSServer)
	servers := zoneServers(s.cfg.DNSServer)
	lookupCtx, cancel := context.WithTimeout(ctx, previewhost.LookupTimeout)
	defer cancel()
	zone, err := previewhost.ZoneWith(lookupCtx, domain,
		func(ctx context.Context, name string) (bool, error) {
			records, err := resolver.LookupNS(ctx, name)
			return len(records) > 0, err
		},
		func(ctx context.Context, name string) (bool, error) {
			return hasSOA(lookupCtx, servers, name)
		})
	if err != nil {
		return nil, err
	}
	records, err := resolver.LookupNS(lookupCtx, zone)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.Host)
	}
	return normalizeNSNames(out), nil
}

func normalizeNSNames(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func sameNSNames(a, b []string) bool {
	return slices.Equal(normalizeNSNames(a), normalizeNSNames(b))
}

func (s *Server) cfDNSTruthForZone(ctx context.Context, z cfZoneRef, domain string) (cfDNSTruth, bool) {
	desired, err := s.cfPublicDNSRecords(domain)
	if err != nil {
		return cfDNSTruth{}, false
	}
	existing, err := s.cfDomainDNSRecords(ctx, z, domain)
	if err != nil {
		return cfDNSTruth{}, false
	}
	truth := cfDNSTruth{Known: true, Missing: len(existing) == 0, StaleAfter: cfDNSStaleAfter}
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
		maxTTL := 0
		for _, r := range existing {
			if r.TTL > maxTTL {
				maxTTL = r.TTL
			}
			if r.ModifiedOn == "" {
				continue
			}
			if t, err := time.Parse(time.RFC3339Nano, r.ModifiedOn); err == nil && t.After(truth.UpdatedAt) {
				truth.UpdatedAt = t
			}
		}
		if maxTTL > 0 {
			if ttlWait := 2 * time.Duration(maxTTL) * time.Second; ttlWait > truth.StaleAfter {
				truth.StaleAfter = ttlWait
			}
		}
	}
	return truth, true
}

// cfDomainDNSRecords returns the managed A/AAAA/CNAME records at the exact name, or at the
// closest matching wildcard name (for example *.example.com for www.example.com).
func (s *Server) cfDomainDNSRecords(ctx context.Context, z cfZoneRef, domain string) ([]cloudflare.DNSRecord, error) {
	records, err := s.cf.ListDNSRecords(ctx, z.Token, z.ID, domain)
	if err != nil {
		return nil, err
	}
	if len(records) > 0 {
		// Any record at the exact name (even a TXT-only name) means a wildcard does not
		// synthesize address records for it (RFC 4592).
		return managedCFRecords(records, domain), nil
	}
	for _, wildcard := range cfWildcardRecordNames(domain, z.Name) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		records, err := s.cf.ListDNSRecords(ctx, z.Token, z.ID, wildcard)
		if err != nil {
			return nil, err
		}
		if matched := managedCFRecords(records, wildcard); len(matched) > 0 {
			return matched, nil
		}
	}
	return []cloudflare.DNSRecord{}, nil
}

func managedCFRecords(records []cloudflare.DNSRecord, name string) []cloudflare.DNSRecord {
	out := []cloudflare.DNSRecord{}
	for _, r := range records {
		r = canonicalCFRecord(r)
		if r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME" {
			continue
		}
		if !strings.EqualFold(r.Name, name) {
			continue
		}
		out = append(out, r)
	}
	sortCFRecords(out, false)
	return out
}

func cfWildcardRecordNames(domain, zone string) []string {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	z := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(zone), "."))
	if d == "" || z == "" || d == z || !strings.HasSuffix(d, "."+z) {
		return nil
	}
	dl := strings.Split(d, ".")
	zl := strings.Split(z, ".")
	if len(dl) <= len(zl) {
		return nil
	}
	out := make([]string, 0, len(dl)-len(zl))
	for i := 1; i <= len(dl)-len(zl); i++ {
		out = append(out, "*."+strings.Join(dl[i:], "."))
	}
	return out
}

// applyCFDNSTruth makes Cloudflare's record the DNS source of truth. When Cloudflare is
// correct but public DNS has not caught up yet, the domain is propagating (yellow), not a
// mismatch (red). After an hour it stays yellow but reports the stale delivery instead.
func applyCFDNSTruth(st *proxy.DomainState, truth cfDNSTruth, now time.Time) {
	if !truth.Known {
		return
	}
	if truth.Correct {
		expected := proxy.DNSOK
		if truth.Proxied {
			expected = proxy.DNSProxied
		}
		if st.DNS != expected {
			staleAfter := truth.StaleAfter
			if staleAfter <= 0 {
				staleAfter = cfDNSStaleAfter
			}
			if !truth.UpdatedAt.IsZero() && now.Sub(truth.UpdatedAt) > staleAfter {
				st.DNS = proxy.DNSPropagatingStale
			} else {
				st.DNS = proxy.DNSPropagating
			}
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
		applyCFDNSTruth(&st, truth, s.nowTime())
	}
	return st
}
