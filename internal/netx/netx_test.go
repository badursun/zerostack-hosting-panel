package netx

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	p, err := ParseProxies("10.0.0.0/8, 192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ remote, xff, want string }{
		{"203.0.113.9:1234", "", "203.0.113.9"},
		{"203.0.113.9:1234", "198.51.100.1", "203.0.113.9"},                    // untrusted peer: header ignored
		{"10.1.2.3:443", "198.51.100.1", "198.51.100.1"},                       // trusted proxy
		{"10.1.2.3:443", "192.0.2.44, 198.51.100.1, 10.9.9.9", "198.51.100.1"}, // spoofed left-most ignored
		{"10.1.2.3:443", "garbage", "10.1.2.3"},
		{"192.168.1.5:80", "", "192.168.1.5"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := p.ClientIP(r).String(); got != c.want {
			t.Errorf("%s xff=%q: %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
	for _, bad := range []string{"bad/proxy", "-bad", "bad name", "10.0.0.0/99"} {
		if _, err := ParseProxies(bad); err == nil {
			t.Fatalf("accepted invalid proxy %q", bad)
		}
	}
}

// Only X-Forwarded-For from a trusted peer is considered: Forwarded, X-Forwarded-Proto and
// headers from an untrusted peer never move the client address.
func TestForwardedAndProtoIgnoredForClientIP(t *testing.T) {
	p, err := ParseProxies("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, remote string
		headers      map[string]string
		want         string
	}{
		{"untrusted peer with all headers", "203.0.113.9:1234", map[string]string{
			"X-Forwarded-For": "198.51.100.1", "X-Forwarded-Host": "panel.example.com", "X-Forwarded-Proto": "https", "Forwarded": "for=198.51.100.2;proto=https",
		}, "203.0.113.9"},
		{"trusted peer, only Forwarded", "10.1.2.3:443", map[string]string{
			"Forwarded": "for=198.51.100.2;proto=https", "X-Forwarded-Proto": "https",
		}, "10.1.2.3"},
		{"trusted peer, right-most untrusted wins", "10.1.2.3:443", map[string]string{
			"X-Forwarded-For": "192.0.2.1, 198.51.100.1, 10.9.9.9", "Forwarded": "for=192.0.2.9",
		}, "198.51.100.1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := p.ClientIP(r).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.77:1"
	if got := Truncate(Peer(r)); got != "203.0.113.0/24" {
		t.Fatal(got)
	}
	r.RemoteAddr = "[2001:db8:abcd:1234::1]:1"
	if got := Truncate(Peer(r)); got != "2001:db8:abcd::/48" {
		t.Fatal(got)
	}
}

func TestProxyNameIsResolvedAndRefreshed(t *testing.T) {
	p, err := ParseProxies("203.0.113.2, proxy")
	if err != nil {
		t.Fatal(err)
	}
	if !p.HasNames() || p.Wide() {
		t.Fatalf("HasNames=%v Wide=%v", p.HasNames(), p.Wide())
	}
	if wide, _ := ParseProxies("10.0.0.0/8"); !wide.Wide() {
		t.Fatal("a network CIDR must be reported as wide")
	}
	current := netip.MustParseAddr("10.1.0.5")
	fail := false
	p.state.resolve = func(context.Context, string) ([]netip.Addr, error) {
		if fail {
			return nil, errors.New("dns down")
		}
		return []netip.Addr{current}, nil
	}
	if p.Contains(current) {
		t.Fatal("name trusted before it was resolved")
	}
	if err := p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !p.Contains(current) {
		t.Fatal("resolved container address not trusted")
	}
	// A restart of the proxy container must move trust to its new address.
	previous := current
	current = netip.MustParseAddr("10.1.0.9")
	if err := p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.Contains(previous) || !p.Contains(current) {
		t.Fatal("refresh did not replace the old address")
	}
	// A failed DNS lookup keeps the last known address and reports the error.
	fail = true
	if err := p.Refresh(context.Background()); err == nil {
		t.Fatal("failed lookup not reported")
	}
	if !p.Contains(current) {
		t.Fatal("failed lookup dropped the last known address")
	}
	// A same-network peer that is not the proxy cannot use X-Forwarded-For.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.0.77:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := p.ClientIP(r).String(); got != "10.1.0.77" {
		t.Fatalf("same-network peer spoofed client address: %s", got)
	}
	// The proxy's new address is trusted and its XFF is used.
	r.RemoteAddr = "10.1.0.9:1234"
	if got := p.ClientIP(r).String(); got != "198.51.100.1" {
		t.Fatalf("refreshed proxy address did not trust XFF: %s", got)
	}
}
