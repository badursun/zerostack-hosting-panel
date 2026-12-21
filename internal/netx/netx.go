// Package netx resolves the client address behind trusted reverse proxies.
package netx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
)

// Proxies is a set of trusted proxy networks. Entries are CIDRs, addresses or host names
// (for example a Docker container/service name). Host names are resolved by Refresh and
// watched by the control server, so a proxy container that restarts with a new address
// stays trusted; only that container's addresses are trusted, not the whole Docker network.
type Proxies struct {
	state *proxyState
}

type proxyState struct {
	mu       sync.RWMutex
	static   []netip.Prefix
	names    []string
	resolved map[string][]netip.Addr
	resolve  func(ctx context.Context, host string) ([]netip.Addr, error)
}

// ParseProxies parses a comma-separated CIDR, address or host name list.
func ParseProxies(s string) (Proxies, error) {
	return ParseProxiesWithResolver(s, func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	})
}

// ParseProxiesWithResolver is ParseProxies with a custom name resolver (used by tests).
func ParseProxiesWithResolver(s string, resolve func(context.Context, string) ([]netip.Addr, error)) (Proxies, error) {
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	st := &proxyState{
		resolved: map[string][]netip.Addr{},
		resolve:  resolve,
	}
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			p, err := netip.ParsePrefix(part)
			if err != nil {
				return Proxies{}, fmt.Errorf("trusted proxy %q: %w", part, err)
			}
			st.static = append(st.static, p.Masked())
			continue
		}
		if a, err := netip.ParseAddr(part); err == nil {
			st.static = append(st.static, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		if !validProxyName(part) {
			return Proxies{}, fmt.Errorf("trusted proxy %q: not an address, CIDR or host name", part)
		}
		st.names = append(st.names, strings.ToLower(part))
	}
	return Proxies{state: st}, nil
}

// validProxyName accepts a DNS host name or Docker container/service name (letters, digits,
// dots, dashes and underscores; starts and ends with a letter or digit).
func validProxyName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for i, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for j, r := range label {
			ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
			if !ok || (j == 0 || j == len(label)-1) && (r == '_' || r == '-') {
				return false
			}
		}
		if i == 0 && (label[0] == '-' || label[0] == '_') {
			return false
		}
	}
	return true
}

// HasNames reports whether the configuration contains host names that need resolution.
func (p Proxies) HasNames() bool { return p.state != nil && len(p.state.names) > 0 }

// Wide reports whether a CIDR trusts a whole network instead of a single proxy address.
// A host name is not wide; it resolves to the proxy's own addresses.
func (p Proxies) Wide() bool {
	if p.state == nil {
		return false
	}
	for _, pre := range p.state.static {
		if pre.Bits() < pre.Addr().BitLen() {
			return true
		}
	}
	return false
}

// Refresh resolves every configured host name and replaces its previously resolved
// addresses. A failed lookup keeps the last known addresses for that name and returns an
// error so the caller can report it.
func (p Proxies) Refresh(ctx context.Context) error {
	if p.state == nil || len(p.state.names) == 0 {
		return nil
	}
	p.state.mu.RLock()
	names := append([]string(nil), p.state.names...)
	resolve := p.state.resolve
	p.state.mu.RUnlock()

	next := make(map[string][]netip.Addr, len(names))
	var errs []error
	for _, name := range names {
		addrs, err := resolve(ctx, name)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		clean := make([]netip.Addr, 0, len(addrs))
		seen := map[netip.Addr]bool{}
		for _, a := range addrs {
			a = a.Unmap()
			if a.IsValid() && !seen[a] {
				seen[a] = true
				clean = append(clean, a)
			}
		}
		if len(clean) == 0 {
			errs = append(errs, fmt.Errorf("%s: no addresses", name))
			continue
		}
		next[name] = clean
	}
	if len(next) > 0 {
		p.state.mu.Lock()
		for name, addrs := range next {
			p.state.resolved[name] = addrs
		}
		p.state.mu.Unlock()
	}
	return errors.Join(errs...)
}

// Contains reports whether addr is a trusted proxy.
func (p Proxies) Contains(addr netip.Addr) bool {
	if p.state == nil {
		return false
	}
	addr = addr.Unmap()
	p.state.mu.RLock()
	defer p.state.mu.RUnlock()
	for _, pre := range p.state.static {
		if pre.Contains(addr) {
			return true
		}
	}
	for _, addrs := range p.state.resolved {
		for _, a := range addrs {
			if a == addr {
				return true
			}
		}
	}
	return false
}

// Peer returns the TCP peer address of a request.
func Peer(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}

// ClientIP returns the client address: the peer, or — when the peer is a trusted proxy —
// the right-most untrusted address in X-Forwarded-For.
func (p Proxies) ClientIP(r *http.Request) netip.Addr {
	peer := Peer(r)
	if !p.Contains(peer) {
		return peer
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return peer
		}
		a = a.Unmap()
		if !p.Contains(a) {
			return a
		}
	}
	return peer
}

// IsTrustedPeer reports whether the request came directly from a trusted proxy.
func (p Proxies) IsTrustedPeer(r *http.Request) bool { return p.Contains(Peer(r)) }

// Truncate reduces an address for storage in logs: IPv4 /24, IPv6 /48.
func Truncate(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	bits := 24
	if a.Is6() {
		bits = 48
	}
	p, _ := a.Prefix(bits)
	return p.String()
}
