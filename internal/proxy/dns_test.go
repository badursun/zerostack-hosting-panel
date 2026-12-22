package proxy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const testCloudflareEdgeIP = "104.21.1.2" // scan-private:allow (Cloudflare published ranges)

type fakeDNSReply struct {
	rcode dnsmessage.RCode
	addrs []netip.Addr
	cname string
}

func startAuthoritativeDNS(t *testing.T, reply func(q dnsmessage.Message) fakeDNSReply) (netip.Addr, string) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var query dnsmessage.Message
			if err := query.Unpack(buf[:n]); err != nil || len(query.Questions) == 0 {
				continue
			}
			answer := reply(query)
			resp := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: query.Header.ID, Response: true, RCode: answer.rcode},
				Questions: query.Questions,
			}
			q := query.Questions[0]
			if answer.cname != "" {
				name, err := dnsmessage.NewName(answer.cname)
				if err == nil {
					resp.Answers = append(resp.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeCNAME, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.CNAMEResource{CNAME: name},
					})
				}
			}
			for _, a := range answer.addrs {
				a = a.Unmap()
				if a.Is4() && q.Type == dnsmessage.TypeA {
					b := a.As4()
					resp.Answers = append(resp.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.AResource{A: b},
					})
				}
				if a.Is6() && q.Type == dnsmessage.TypeAAAA {
					b := a.As16()
					resp.Answers = append(resp.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.AAAAResource{AAAA: b},
					})
				}
			}
			data, err := resp.Pack()
			if err != nil {
				continue
			}
			_, _ = pc.WriteTo(data, addr)
		}
	}()
	host, port, err := net.SplitHostPort(pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	return netip.MustParseAddr(host), port
}

func testLookup(base func(context.Context, string) ([]netip.Addr, error), port string, zones map[string]string) *authoritativeLookup {
	return &authoritativeLookup{
		base:    base,
		port:    port,
		allowNS: func(netip.Addr) bool { return true },
		zoneFn: func(_ context.Context, host string) (string, error) {
			if z, ok := zones[host]; ok {
				return z, nil
			}
			return "", errors.New("no zone")
		},
		nsFn: func(context.Context, string) ([]string, error) { return []string{"ns1.example.com"}, nil },
		hostIPsFn: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host != "ns1.example.com" {
				return nil, errors.New("no such host")
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	}
}

func TestAuthoritativeLookupBypassesStaleCache(t *testing.T) {
	_, port := startAuthoritativeDNS(t, func(q dnsmessage.Message) fakeDNSReply {
		if q.Questions[0].Name.String() == "a.example.com." && q.Questions[0].Type == dnsmessage.TypeA {
			return fakeDNSReply{rcode: dnsmessage.RCodeSuccess, addrs: []netip.Addr{netip.MustParseAddr(testCloudflareEdgeIP)}}
		}
		return fakeDNSReply{rcode: dnsmessage.RCodeSuccess}
	})
	fallbacks := 0
	lookup := testLookup(func(context.Context, string) ([]netip.Addr, error) {
		fallbacks++
		return nil, &net.DNSError{Err: "no such host", Name: "a.example.com", IsNotFound: true}
	}, port, map[string]string{"a.example.com": "example.com"})
	got, err := lookup.LookupIP(context.Background(), "a.example.com")
	if err != nil || len(got) != 1 || got[0].String() != testCloudflareEdgeIP {
		t.Fatalf("LookupIP = %v, %v", got, err)
	}
	if fallbacks != 0 {
		t.Fatalf("fallback used %d times after a fresh authoritative answer", fallbacks)
	}
}

func TestAuthoritativeLookupReturnsAuthoritativeNXDOMAIN(t *testing.T) {
	_, port := startAuthoritativeDNS(t, func(dnsmessage.Message) fakeDNSReply {
		return fakeDNSReply{rcode: dnsmessage.RCodeNameError}
	})
	fallbacks := 0
	lookup := testLookup(func(context.Context, string) ([]netip.Addr, error) {
		fallbacks++
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}, port, map[string]string{"gone.example.com": "example.com"})
	got, err := lookup.LookupIP(context.Background(), "gone.example.com")
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) || !dnsErr.IsNotFound || len(got) != 0 {
		t.Fatalf("LookupIP = %v, %v; want NXDOMAIN", got, err)
	}
	if fallbacks != 0 {
		t.Fatalf("fallback used %d times after authoritative NXDOMAIN", fallbacks)
	}
}

func TestAuthoritativeLookupFallsBackWhenZoneUnknown(t *testing.T) {
	fallbacks := 0
	lookup := testLookup(func(context.Context, string) ([]netip.Addr, error) {
		fallbacks++
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}, "53", map[string]string{})
	got, err := lookup.LookupIP(context.Background(), "panel.example.com")
	if err != nil || len(got) != 1 || got[0].String() != "192.0.2.10" {
		t.Fatalf("LookupIP = %v, %v", got, err)
	}
	if fallbacks != 1 {
		t.Fatalf("fallback used %d times; want 1", fallbacks)
	}
}

func TestAuthoritativeLookupFallsBackWhenNoAuthoritativeAnswer(t *testing.T) {
	_, port := startAuthoritativeDNS(t, func(dnsmessage.Message) fakeDNSReply {
		return fakeDNSReply{rcode: dnsmessage.RCodeServerFailure}
	})
	fallbacks := 0
	lookup := testLookup(func(context.Context, string) ([]netip.Addr, error) {
		fallbacks++
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}, port, map[string]string{"panel.example.com": "example.com"})
	got, err := lookup.LookupIP(context.Background(), "panel.example.com")
	if err != nil || len(got) != 1 || got[0].String() != "192.0.2.10" {
		t.Fatalf("LookupIP = %v, %v", got, err)
	}
	if fallbacks != 1 {
		t.Fatalf("fallback used %d times; want 1", fallbacks)
	}
}

func TestAuthoritativeLookupFollowsCNAME(t *testing.T) {
	_, port := startAuthoritativeDNS(t, func(q dnsmessage.Message) fakeDNSReply {
		switch q.Questions[0].Name.String() {
		case "alias.example.com.":
			return fakeDNSReply{rcode: dnsmessage.RCodeSuccess, cname: "target.example.com."}
		case "target.example.com.":
			if q.Questions[0].Type == dnsmessage.TypeA {
				return fakeDNSReply{rcode: dnsmessage.RCodeSuccess, addrs: []netip.Addr{netip.MustParseAddr("192.0.2.20")}}
			}
		}
		return fakeDNSReply{rcode: dnsmessage.RCodeSuccess}
	})
	lookup := testLookup(func(context.Context, string) ([]netip.Addr, error) {
		t.Fatal("fallback called for CNAME inside authoritative data")
		return nil, nil
	}, port, map[string]string{"alias.example.com": "example.com", "target.example.com": "example.com"})
	got, err := lookup.LookupIP(context.Background(), "alias.example.com")
	if err != nil || len(got) != 1 || got[0].String() != "192.0.2.20" {
		t.Fatalf("LookupIP = %v, %v", got, err)
	}
}

func TestAuthoritativeLookupFallsBackWithLiveContextWhenSilent(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, _, err := pc.ReadFrom(buf); err != nil {
				return
			}
			// Never answer: the authoritative attempt must expire inside its own budget.
		}
	}()
	host, port, err := net.SplitHostPort(pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = host
	fallbackAlive := false
	lookup := testLookup(func(ctx context.Context, _ string) ([]netip.Addr, error) {
		fallbackAlive = ctx.Err() == nil
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}, port, map[string]string{"panel.example.com": "example.com"})
	lookup.budget = 40 * time.Millisecond
	parentCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := lookup.LookupIP(parentCtx, "panel.example.com")
	if err != nil || len(got) != 1 || got[0].String() != "192.0.2.10" {
		t.Fatalf("LookupIP = %v, %v", got, err)
	}
	if !fallbackAlive {
		t.Fatal("fallback received a cancelled context after the authoritative budget expired")
	}
}

func TestAuthoritativeLookupRejectsNonPublicNameserverAddresses(t *testing.T) {
	fallbacks := 0
	lookup := &authoritativeLookup{
		base: func(context.Context, string) ([]netip.Addr, error) {
			fallbacks++
			return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
		},
		port:   "53",
		zoneFn: func(context.Context, string) (string, error) { return "example.com", nil },
		nsFn:   func(context.Context, string) ([]string, error) { return []string{"ns.example.com"}, nil },
		hostIPsFn: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	}
	got, err := lookup.LookupIP(context.Background(), "panel.example.com")
	if err != nil || len(got) != 1 || got[0].String() != "192.0.2.10" || fallbacks != 1 {
		t.Fatalf("LookupIP = %v, %v, fallbacks=%d", got, err, fallbacks)
	}
}

func TestAuthoritativeLookupRespectsHostsFile(t *testing.T) {
	hosts := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(hosts, []byte("203.0.113.10 cert.example.com # local override\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	zones := 0
	lookup := &authoritativeLookup{
		base: func(_ context.Context, host string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("203.0.113.10")}, nil
		},
		hostsFile: hosts,
		zoneFn: func(context.Context, string) (string, error) {
			zones++
			return "example.com", nil
		},
	}
	got, err := lookup.LookupIP(context.Background(), "cert.example.com")
	if err != nil || len(got) != 1 || got[0].String() != "203.0.113.10" {
		t.Fatalf("LookupIP = %v, %v", got, err)
	}
	if zones != 0 {
		t.Fatalf("authoritative lookup ran despite /etc/hosts entry (%d zone lookups)", zones)
	}
}
