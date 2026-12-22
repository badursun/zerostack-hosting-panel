package proxy

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
)

// DNSPropagating means the Cloudflare API holds the correct records for the domain, but
// public DNS resolution has not caught up with them yet.
const DNSPropagating = "propagating"

// DNSPropagatingStale is DNSPropagating after the record has been correct in Cloudflare for
// over an hour while public DNS still answers differently.
const DNSPropagatingStale = "propagating_stale"

const (
	authoritativeQueryTimeout = 1500 * time.Millisecond
	// authoritativeBudget bounds the whole direct-NS attempt so the fallback resolver still
	// runs with its own, still-live context inside CheckCert's timeout.
	authoritativeBudget = 3 * time.Second
)

// authoritativeLookup asks a domain's authoritative nameservers directly, avoiding local
// recursive caches (for example a caching systemd-resolved holding a negative answer). When
// the zone or its authoritative addresses cannot be queried, it falls back to base.
type authoritativeLookup struct {
	base     func(ctx context.Context, host string) ([]netip.Addr, error)
	resolver *net.Resolver
	port     string
	budget   time.Duration

	// Test hooks; nil uses resolver/previewhost/fetch.Public below.
	zoneFn    func(ctx context.Context, host string) (string, error)
	nsFn      func(ctx context.Context, zone string) ([]string, error)
	hostIPsFn func(ctx context.Context, host string) ([]netip.Addr, error)
	allowNS   func(netip.Addr) bool
	hostsFile string
}

// AuthoritativeLookup wraps base with direct authoritative DNS queries using the system resolver.
func AuthoritativeLookup(base func(context.Context, string) ([]netip.Addr, error)) func(context.Context, string) ([]netip.Addr, error) {
	return AuthoritativeLookupWithResolver(base, net.DefaultResolver)
}

// AuthoritativeLookupWithResolver is AuthoritativeLookup using resolver to find the DNS zone,
// its nameservers and their addresses. The address queries themselves go directly to those
// nameservers through the configured DNS server.
func AuthoritativeLookupWithResolver(base func(context.Context, string) ([]netip.Addr, error), resolver *net.Resolver) func(context.Context, string) ([]netip.Addr, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	return (&authoritativeLookup{base: base, resolver: resolver, port: "53"}).LookupIP
}

// LookupIP answers host from its authoritative nameservers when possible and otherwise calls
// base.
func (l *authoritativeLookup) LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	// /etc/hosts is an explicit local override, not a resolver cache; use it through the
	// configured resolver before asking public authoritative servers.
	hostsPath := l.hostsFile
	if hostsPath == "" {
		hostsPath = "/etc/hosts"
	}
	if l.base != nil && inHostsFile(hostsPath, host) {
		return l.base(ctx, host)
	}
	budget := l.budget
	if budget <= 0 {
		budget = authoritativeBudget
	}
	attemptCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if addrs, err, ok := l.authoritative(attemptCtx, host, 0); ok {
		return addrs, err
	}
	if l.base == nil {
		return nil, errors.New("no fallback DNS resolver")
	}
	return l.base(ctx, host)
}

func (l *authoritativeLookup) zoneFor(ctx context.Context, host string) (string, error) {
	if l.zoneFn != nil {
		return l.zoneFn(ctx, host)
	}
	return previewhost.ZoneWithResolver(ctx, host, l.resolver)
}

func (l *authoritativeLookup) nameservers(ctx context.Context, zone string) ([]string, error) {
	if l.nsFn != nil {
		return l.nsFn(ctx, zone)
	}
	records, err := l.resolver.LookupNS(ctx, zone)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(records))
	for _, ns := range records {
		if host := strings.TrimSuffix(strings.TrimSpace(ns.Host), "."); host != "" {
			out = append(out, host)
		}
	}
	return out, nil
}

func (l *authoritativeLookup) hostIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if l.hostIPsFn != nil {
		return l.hostIPsFn(ctx, host)
	}
	return l.resolver.LookupNetIP(ctx, "ip", host)
}

type authoritativeAnswer struct {
	addrs    []netip.Addr
	cname    string
	nxdomain bool
}

func (l *authoritativeLookup) authoritative(ctx context.Context, host string, depth int) ([]netip.Addr, error, bool) {
	if depth > 8 {
		return nil, nil, false
	}
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return nil, nil, false
	}
	zone, err := l.zoneFor(ctx, h)
	if err != nil {
		return nil, nil, false
	}
	nsNames, err := l.nameservers(ctx, zone)
	if err != nil {
		return nil, nil, false
	}
	servers := []netip.Addr{}
	allow := l.allowNS
	if allow == nil {
		allow = fetch.Public
	}
	for _, name := range nsNames {
		ips, err := l.hostIPs(ctx, name)
		if err != nil {
			continue
		}
		for _, ip := range ips {
			ip = ip.Unmap()
			if !allow(ip) {
				continue
			}
			if !slices.Contains(servers, ip) {
				servers = append(servers, ip)
			}
		}
	}
	if len(servers) == 0 {
		return nil, nil, false
	}
	var addrs []netip.Addr
	var cname string
	nxdomain := false
	definitive := 0
	for _, qtype := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		answer, err := l.queryServers(ctx, servers, h, qtype)
		if err != nil {
			continue
		}
		definitive++
		if answer.nxdomain {
			nxdomain = true
		}
		if answer.cname != "" && cname == "" {
			cname = answer.cname
		}
		for _, ip := range answer.addrs {
			ip = ip.Unmap()
			if !slices.Contains(addrs, ip) {
				addrs = append(addrs, ip)
			}
		}
	}
	if len(addrs) > 0 {
		return addrs, nil, true
	}
	if nxdomain {
		return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}, true
	}
	if cname != "" {
		target := strings.TrimSuffix(cname, ".")
		if caddrs, cerr, ok := l.authoritative(ctx, target, depth+1); ok {
			return caddrs, cerr, true
		}
		return nil, nil, false
	}
	if definitive == 2 {
		return nil, nil, true // both A and AAAA answered NOERROR without addresses
	}
	return nil, nil, false
}

func (l *authoritativeLookup) queryServers(ctx context.Context, servers []netip.Addr, host string, qtype dnsmessage.Type) (authoritativeAnswer, error) {
	var lastErr error
	for _, server := range servers {
		if err := ctx.Err(); err != nil {
			return authoritativeAnswer{}, err
		}
		answer, err := l.queryOne(ctx, server, host, qtype)
		if err == nil {
			return answer, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no authoritative nameserver answered")
	}
	return authoritativeAnswer{}, lastErr
}

func (l *authoritativeLookup) queryOne(ctx context.Context, server netip.Addr, host string, qtype dnsmessage.Type) (authoritativeAnswer, error) {
	var idBytes [2]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return authoritativeAnswer{}, err
	}
	id := binary.BigEndian.Uint16(idBytes[:])
	if id == 0 {
		id = 1
	}
	qname, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return authoritativeAnswer{}, err
	}
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id},
		Questions: []dnsmessage.Question{{Name: qname, Type: qtype, Class: dnsmessage.ClassINET}},
	}
	packed, err := query.Pack()
	if err != nil {
		return authoritativeAnswer{}, err
	}
	deadline := time.Now().Add(authoritativeQueryTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "udp", net.JoinHostPort(server.String(), l.port))
	if err != nil {
		if ctx.Err() != nil {
			return authoritativeAnswer{}, ctx.Err()
		}
		return authoritativeAnswer{}, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return authoritativeAnswer{}, err
	}
	if _, err := conn.Write(packed); err != nil {
		return authoritativeAnswer{}, err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		if ctx.Err() != nil {
			return authoritativeAnswer{}, ctx.Err()
		}
		return authoritativeAnswer{}, err
	}
	var resp dnsmessage.Message
	if err := resp.Unpack(buf[:n]); err != nil {
		return authoritativeAnswer{}, err
	}
	if !resp.Header.Response || resp.Header.ID != id {
		return authoritativeAnswer{}, errors.New("dns response does not match the query")
	}
	if resp.Header.Truncated {
		return authoritativeAnswer{}, errors.New("truncated dns response")
	}
	switch resp.Header.RCode {
	case dnsmessage.RCodeNameError:
		return authoritativeAnswer{nxdomain: true}, nil
	case dnsmessage.RCodeSuccess:
	case dnsmessage.RCodeServerFailure, dnsmessage.RCodeRefused:
		return authoritativeAnswer{}, fmt.Errorf("authoritative server answered %s", resp.Header.RCode)
	default:
		return authoritativeAnswer{}, fmt.Errorf("authoritative server answered %s", resp.Header.RCode)
	}
	if len(resp.Questions) > 0 {
		q := resp.Questions[0]
		if q.Type != qtype || !strings.EqualFold(strings.TrimSuffix(q.Name.String(), "."), host) || q.Class != dnsmessage.ClassINET {
			return authoritativeAnswer{}, errors.New("dns response question does not match the query")
		}
	}
	out := authoritativeAnswer{}
	for _, answer := range resp.Answers {
		if answer.Header.Class != dnsmessage.ClassINET {
			continue
		}
		switch body := answer.Body.(type) {
		case *dnsmessage.AResource:
			if qtype == dnsmessage.TypeA {
				out.addrs = append(out.addrs, netip.AddrFrom4(body.A))
			}
		case *dnsmessage.AAAAResource:
			if qtype == dnsmessage.TypeAAAA {
				out.addrs = append(out.addrs, netip.AddrFrom16(body.AAAA))
			}
		case *dnsmessage.CNAMEResource:
			if out.cname == "" {
				out.cname = body.CNAME.String()
			}
		}
	}
	return out, nil
}

func inHostsFile(path, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, name := range fields[1:] {
			if strings.ToLower(strings.TrimSuffix(name, ".")) == host {
				return true
			}
		}
	}
	return false
}
