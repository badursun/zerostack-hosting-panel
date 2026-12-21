package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	maxCrawlDelay  = 30 * time.Second
	maxRobotsBytes = 512 << 10
	redirectLimit  = 10
	dnsTimeout     = 3 * time.Second
)

var (
	errBlockedURL = errors.New("URL is not allowed")
	errTooManyRed = errors.New("too many redirects")
)

// reservedPrefixes are the IPv4 and IPv6 special-purpose, private, documentation, CGNAT,
// null, loopback, multicast, NAT64, 6to4 and IPv4-embedded ranges that the exporter must
// never contact. Loopback is allowed only when the start address itself is loopback (the
// local fixture tests and a local development site); every other private/reserved range is
// always refused.
var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // this network (RFC 1122) // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("10.0.0.0/8"),      // private // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("127.0.0.0/8"),     // loopback // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("169.254.0.0/16"),  // link-local // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("172.16.0.0/12"),   // private // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("192.88.99.0/24"),  // deprecated 6to4 relay anycast // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("192.168.0.0/16"),  // private // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("198.51.100.0/24"), // documentation // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("224.0.0.0/4"),     // multicast // scan-private:allow (reserved ranges)
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved and limited broadcast // scan-private:allow (reserved ranges)

	netip.MustParsePrefix("::/96"),          // IPv4-compatible and unspecified
	netip.MustParsePrefix("::1/128"),        // loopback
	netip.MustParsePrefix("::ffff:0:0/96"),  // IPv4-mapped
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"), // local-use NAT64
	netip.MustParsePrefix("100::/64"),       // discard-only
	netip.MustParsePrefix("2001::/32"),      // Teredo
	netip.MustParsePrefix("2001:2::/48"),    // benchmarking
	netip.MustParsePrefix("2001:10::/28"),   // ORCHID
	netip.MustParsePrefix("2001:20::/28"),   // ORCHIDv2
	netip.MustParsePrefix("2001:db8::/32"),  // documentation
	netip.MustParsePrefix("2002::/16"),      // 6to4 (may embed a private IPv4 address)
	netip.MustParsePrefix("3fff::/20"),      // documentation
	netip.MustParsePrefix("fc00::/7"),       // unique local
	netip.MustParsePrefix("fe80::/10"),      // link-local
	netip.MustParsePrefix("ff00::/8"),       // multicast
}

// addressAllowed reports whether ip is a public address, or loopback when the start URL is
// itself a loopback fixture/local site.
func addressAllowed(ip netip.Addr, allowLoopback bool) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	if ip.IsLoopback() {
		return allowLoopback
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || !ip.IsGlobalUnicast() {
		return false
	}
	for _, p := range reservedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}

// requestPolicy is the single rule for every outbound URL of the exporter: HTTP(S), no
// userinfo, the site's own host/port, and a resolved address outside private/reserved
// networks. It is used by the Chrome request gate, the robots.txt client and the body
// downloader.
type requestPolicy struct {
	scope         scope
	allowLoopback bool
	resolve       func(context.Context, string) ([]netip.Addr, error)
}

// crawlDelayFor caps a robots.txt Crawl-delay at maxCrawlDelay and then applies the user's
// -delay floor. The returned bool says whether the robots value was capped.
func crawlDelayFor(userDelay, robotsDelay time.Duration) (effective time.Duration, capped bool) {
	effective = robotsDelay
	if effective > maxCrawlDelay {
		effective = maxCrawlDelay
		capped = true
	}
	if userDelay > effective {
		effective = userDelay
	}
	return effective, capped
}

func newRequestPolicy(start *url.URL) *requestPolicy {
	return &requestPolicy{
		scope:         newScope(start),
		allowLoopback: isLoopbackHost(start.Hostname()),
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
	}
}

func (p *requestPolicy) resolveHost(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return nil, fmt.Errorf("empty host")
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a.Unmap()}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	return p.resolve(ctx, host)
}

// allowedAddrs resolves host and refuses the whole lookup when any returned address is
// private or reserved (a mixed answer could still make Chrome connect to the bad one).
func (p *requestPolicy) allowedAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs, err := p.resolveHost(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%s: no addresses", host)
	}
	allowed := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		a = a.Unmap()
		if !addressAllowed(a, p.allowLoopback) {
			return nil, fmt.Errorf("%s resolves to a private or reserved address %s", host, a)
		}
		allowed = append(allowed, a)
	}
	return allowed, nil
}

func (p *requestPolicy) checkHost(ctx context.Context, host string) error {
	_, err := p.allowedAddrs(ctx, host)
	return err
}

// checkURL applies the complete rule, including the site scope. Used before starting a
// download, before following a redirect, and for the start address.
func (p *requestPolicy) checkURL(ctx context.Context, u *url.URL) error {
	if u == nil {
		return errBlockedURL
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: unsupported scheme", errBlockedURL)
	}
	if u.User != nil {
		return fmt.Errorf("%w: URL must not contain user credentials", errBlockedURL)
	}
	if u.Hostname() == "" {
		return fmt.Errorf("%w: empty host", errBlockedURL)
	}
	if !p.scope.allows(u) {
		return fmt.Errorf("%w: %s is outside the site", errBlockedURL, u.Hostname())
	}
	if err := p.checkHost(ctx, u.Hostname()); err != nil {
		return fmt.Errorf("%w: %v", errBlockedURL, err)
	}
	return nil
}

// allowBrowserRequest decides a Fetch.requestPaused question. data:/blob:/about: never use
// the network and are left to the browser; any other scheme (ws, wss, file, ...) is refused.
func (p *requestPolicy) allowBrowserRequest(ctx context.Context, u *url.URL) (allow, external bool, reason string) {
	if u == nil {
		return false, false, "invalid URL"
	}
	switch u.Scheme {
	case "http", "https":
	case "data", "blob", "about":
		return true, false, ""
	default:
		return false, false, "unsupported URL scheme"
	}
	if u.User != nil {
		return false, false, "URL has userinfo"
	}
	if !p.scope.allows(u) {
		return false, true, "outside the site"
	}
	if err := p.checkHost(ctx, u.Hostname()); err != nil {
		return false, false, err.Error()
	}
	return true, false, ""
}

// newPolicyClient returns an HTTP client that applies the same URL/address rule at connect
// and redirect time. It never uses an environment proxy.
func newPolicyClient(p *requestPolicy, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			addrs, err := p.allowedAddrs(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, a := range addrs {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, fmt.Errorf("%s: no allowed address", host)
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= redirectLimit {
				return errTooManyRed
			}
			if req.URL.User != nil {
				return fmt.Errorf("%w: URL must not contain user credentials", errBlockedURL)
			}
			if !p.scope.allows(req.URL) {
				return fmt.Errorf("%w: redirect leaves the site", errBlockedURL)
			}
			if err := p.checkHost(req.Context(), req.URL.Hostname()); err != nil {
				return fmt.Errorf("%w: %v", errBlockedURL, err)
			}
			return nil
		},
	}
}
