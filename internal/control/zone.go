package control

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"golang.org/x/net/dns/dnsmessage"
)

// zoneForHost finds the registered DNS zone of a host: from the connected Cloudflare accounts
// when there are any, otherwise from DNS. NS and SOA lookups use the shared previewhost rule;
// queries go through ZEROSTACK_DNS_SERVER when set. The static suffix table is a fallback when
// neither answers.
func (s *Server) zoneForHost(ctx context.Context, host string) string {
	if accounts, err := s.cloudflareAccounts(ctx); err == nil && len(accounts) > 0 {
		cfCtx, cancel := context.WithTimeout(ctx, previewhost.LookupTimeout)
		z, ok := matchCFZone(host, s.collectCachedCFZones(cfCtx, accounts))
		cancel()
		if ok {
			return strings.ToLower(strings.TrimSuffix(z.Name, "."))
		}
	}
	lookupCtx, cancel := context.WithTimeout(ctx, previewhost.LookupTimeout)
	defer cancel()
	resolver := dnsResolver(s.cfg.DNSServer)
	servers := zoneServers(s.cfg.DNSServer)
	zone, err := previewhost.ZoneWith(lookupCtx, host,
		func(ctx context.Context, name string) (bool, error) {
			records, err := resolver.LookupNS(ctx, name)
			return len(records) > 0, err
		},
		func(ctx context.Context, name string) (bool, error) {
			return hasSOA(lookupCtx, servers, name)
		})
	if err == nil && zone != "" {
		return zone
	}
	return proxy.Zone(host)
}

// dnsResolver returns the resolver named by ZEROSTACK_DNS_SERVER, or the system resolver.
func dnsResolver(server string) *net.Resolver {
	if server == "" {
		return net.DefaultResolver
	}
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: previewhost.LookupTimeout}
			return d.DialContext(ctx, network, server)
		},
	}
}

// zoneServers returns the UDP server for SOA queries: ZEROSTACK_DNS_SERVER when set, otherwise
// the system nameservers from /etc/resolv.conf.
func zoneServers(server string) []string {
	if server != "" {
		return []string{server}
	}
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		addr := fields[1]
		if i := strings.IndexByte(addr, '%'); i >= 0 {
			addr = addr[:i]
		}
		if addr == "" {
			continue
		}
		server := net.JoinHostPort(addr, "53")
		if !seen[server] {
			seen[server] = true
			out = append(out, server)
		}
	}
	return out
}

// hasSOA asks servers whether name has an SOA record. NXDOMAIN or a successful answer without
// SOA means no; other failures try the next server.
func hasSOA(ctx context.Context, servers []string, name string) (bool, error) {
	if name == "" {
		return false, errors.New("empty name")
	}
	if len(servers) == 0 {
		return false, errors.New("no DNS nameserver")
	}
	var idBytes [2]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return false, err
	}
	id := binary.BigEndian.Uint16(idBytes[:])
	if id == 0 {
		id = 1
	}
	qname, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return false, err
	}
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: qname, Type: dnsmessage.TypeSOA, Class: dnsmessage.ClassINET}},
	}
	packed, err := query.Pack()
	if err != nil {
		return false, err
	}
	var lastErr error
	for _, server := range servers {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		found, done, err := querySOA(ctx, server, packed, id)
		if done {
			return found, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return false, lastErr
	}
	return false, nil
}

func querySOA(ctx context.Context, server string, query []byte, id uint16) (found, done bool, err error) {
	deadline := time.Now().Add(1500 * time.Millisecond)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", server)
	if err != nil {
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		return false, false, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return false, false, err
	}
	if _, err := conn.Write(query); err != nil {
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		return false, false, err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		return false, false, err
	}
	var resp dnsmessage.Message
	if err := resp.Unpack(buf[:n]); err != nil {
		return false, false, err
	}
	if resp.Header.ID != id {
		return false, false, errors.New("DNS response id mismatch")
	}
	switch resp.Header.RCode {
	case dnsmessage.RCodeNameError:
		return false, true, nil
	case dnsmessage.RCodeSuccess:
		for _, answer := range resp.Answers {
			if answer.Header.Type == dnsmessage.TypeSOA && answer.Header.Class == dnsmessage.ClassINET {
				return true, true, nil
			}
		}
		return false, true, nil
	default:
		return false, false, fmt.Errorf("DNS server %s answered %s", server, resp.Header.RCode)
	}
}
