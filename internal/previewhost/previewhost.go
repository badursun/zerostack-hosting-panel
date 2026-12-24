// Package previewhost derives the default preview host name from the panel host and its
// DNS zone. A preview must sit one label below the DNS zone (for example
// panel-preview.example.com.tr for panel panel.example.com.tr, or p.example.com when the
// panel is the zone apex), so a wildcard certificate for the zone covers it.
package previewhost

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	// LookupTimeout bounds the DNS zone lookup used for the default preview host.
	LookupTimeout = 2 * time.Second
	queryTimeout  = 1500 * time.Millisecond
)

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// ErrNoSuchName is a DNS answer that the name does not exist (NXDOMAIN).
var ErrNoSuchName = errors.New("no such DNS name")

// Zone finds the DNS zone of the panel's own host name, for the default preview host. Unlike
// ZoneWith it walks up only past names that exist without being a zone apex: when a name does not
// exist or its lookup fails, the search ends without a zone. Otherwise a lookup that failed for
// example.com.tr would make the public suffix com.tr the zone, and the preview host
// example-preview.com.tr a name anyone could register.
func Zone(ctx context.Context, host string) (string, error) {
	return existingZone(ctx, host, net.DefaultResolver, systemZoneServers())
}

func existingZone(ctx context.Context, host string, resolver *net.Resolver, servers []string) (string, error) {
	h := normalizeHost(host)
	if h == "" {
		return "", errors.New("empty host")
	}
	if _, err := netip.ParseAddr(h); err == nil || !strings.Contains(h, ".") {
		return "", fmt.Errorf("no DNS zone for %q", h)
	}
	labels := strings.Split(h, ".")
	for i := 0; i <= len(labels)-2; i++ {
		candidate := strings.Join(labels[i:], ".")
		if records, err := resolver.LookupNS(ctx, candidate); err == nil && len(records) > 0 {
			return candidate, nil
		}
		// The SOA answer tells a name that exists without being a zone (go up) from one that does
		// not exist or could not be asked (stop).
		found, err := lookupZoneRecord(ctx, candidate, dnsmessage.TypeSOA, servers)
		if err != nil {
			return "", fmt.Errorf("DNS zone of %q: %s: %w", h, candidate, err)
		}
		if found {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no DNS zone found for %q", h)
}

// ZoneWithResolver is Zone with an explicit resolver. NS lookups use resolver; SOA
// fallback queries the system resolver's nameservers (net.Resolver has no SOA lookup).
func ZoneWithResolver(ctx context.Context, host string, resolver *net.Resolver) (string, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	hasNS := func(ctx context.Context, name string) (bool, error) {
		records, err := resolver.LookupNS(ctx, name)
		return len(records) > 0, err
	}
	hasSOA := func(ctx context.Context, name string) (bool, error) {
		return lookupZoneRecord(ctx, name, dnsmessage.TypeSOA, systemZoneServers())
	}
	return ZoneWith(ctx, host, hasNS, hasSOA)
}

// ZoneWith is Zone with caller supplied NS and SOA probes (used by tests).
func ZoneWith(ctx context.Context, host string, hasNS, hasSOA func(context.Context, string) (bool, error)) (string, error) {
	h := normalizeHost(host)
	if h == "" {
		return "", errors.New("empty host")
	}
	if _, err := netip.ParseAddr(h); err == nil || !strings.Contains(h, ".") {
		return "", fmt.Errorf("no DNS zone for %q", h)
	}
	labels := strings.Split(h, ".")
	// A zone has at least two labels; never treat a bare TLD as the zone.
	for i := 0; i <= len(labels)-2; i++ {
		candidate := strings.Join(labels[i:], ".")
		if ok, err := hasNS(ctx, candidate); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
		} else if ok {
			return candidate, nil
		}
		if hasSOA != nil {
			if ok, err := hasSOA(ctx, candidate); err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
			} else if ok {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("no DNS zone found for %q", h)
}

// PreviewFor returns the default preview host for a panel host and its DNS zone:
// p.<zone> when the panel is the zone apex, and <first-label>-preview.<zone> when the
// panel host is exactly one label below the zone. Other shapes cannot keep the preview
// one label below the zone and return false.
func PreviewFor(panelHost, zone string) (string, bool) {
	p := normalizeHost(panelHost)
	z := normalizeHost(zone)
	if p == "" || z == "" || strings.Count(z, ".") < 1 {
		return "", false
	}
	if p == z {
		return "p." + z, true
	}
	suffix := "." + z
	if !strings.HasSuffix(p, suffix) {
		return "", false
	}
	label := strings.TrimSuffix(p, suffix)
	if label == "" || strings.Contains(label, ".") {
		return "", false
	}
	return label + "-preview." + z, true
}

// DefaultPreview applies the preview rule using the host's DNS zone. When the zone
// cannot be found (or the panel is deeper than one label below it), it returns the
// previous p.<panel host> default with ok=false so callers can warn.
func DefaultPreview(ctx context.Context, panelHost string) (preview, zone string, ok bool) {
	return DefaultPreviewWith(ctx, panelHost, Zone)
}

// DefaultPreviewWith is DefaultPreview with a caller supplied zone finder (used by tests).
func DefaultPreviewWith(ctx context.Context, panelHost string, findZone func(context.Context, string) (string, error)) (preview, zone string, ok bool) {
	p := normalizeHost(panelHost)
	if p == "" {
		return "", "", false
	}
	found, err := findZone(ctx, p)
	if err == nil {
		if suggestion, yes := PreviewFor(p, found); yes {
			return suggestion, found, true
		}
	}
	return "p." + p, "", false
}

// systemZoneServers reads nameserver entries from /etc/resolv.conf and returns
// host:port addresses for the SOA fallback.
func systemZoneServers() []string {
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
		address := fields[1]
		if i := strings.IndexByte(address, '%'); i >= 0 {
			address = address[:i]
		}
		if address == "" {
			continue
		}
		server := net.JoinHostPort(address, "53")
		if !seen[server] {
			seen[server] = true
			out = append(out, server)
		}
	}
	return out
}

// lookupZoneRecord asks servers whether name has a record of qtype (NS or SOA). The
// response decides for the first server that answers: a successful response without the record
// type means no, NXDOMAIN means no with ErrNoSuchName; other errors try the next server.
func lookupZoneRecord(ctx context.Context, name string, qtype dnsmessage.Type, servers []string) (bool, error) {
	if name == "" {
		return false, errors.New("empty name")
	}
	if len(servers) == 0 {
		return false, errors.New("no DNS nameserver in /etc/resolv.conf")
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
		Questions: []dnsmessage.Question{{Name: qname, Type: qtype, Class: dnsmessage.ClassINET}},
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
		found, done, err := queryZoneServer(ctx, packed, id, qtype, server)
		if done {
			return found, err // ErrNoSuchName for NXDOMAIN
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

func queryZoneServer(ctx context.Context, query []byte, id uint16, qtype dnsmessage.Type, server string) (found, done bool, err error) {
	deadline := time.Now().Add(queryTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "udp", server)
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
	if resp.Header.Truncated {
		return false, false, errors.New("truncated DNS response")
	}
	switch resp.Header.RCode {
	case dnsmessage.RCodeNameError:
		return false, true, ErrNoSuchName
	case dnsmessage.RCodeSuccess:
		for _, answer := range resp.Answers {
			if answer.Header.Type == qtype && answer.Header.Class == dnsmessage.ClassINET {
				return true, true, nil
			}
		}
		return false, true, nil
	default:
		return false, false, fmt.Errorf("DNS server %s answered %s", server, resp.Header.RCode)
	}
}
