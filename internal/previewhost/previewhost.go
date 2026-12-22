// Package previewhost derives the default preview host name from the panel host and its
// DNS zone. A preview must sit one label below the DNS zone (for example
// panel-preview.example.com.tr for panel panel.example.com.tr, or p.example.com.tr
// when the panel is the zone apex), so a wildcard certificate for the zone covers it.
package previewhost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"
)

// LookupTimeout bounds the DNS zone lookup used for the default preview host.
const LookupTimeout = 2 * time.Second

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// Zone finds the DNS zone that contains host by querying NS records at host and its
// parent suffixes (never guessing public suffixes such as com.tr).
func Zone(ctx context.Context, host string) (string, error) {
	return ZoneWithResolver(ctx, host, net.DefaultResolver)
}

// ZoneWithResolver is Zone with an explicit resolver.
func ZoneWithResolver(ctx context.Context, host string, resolver *net.Resolver) (string, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	return ZoneWith(ctx, host, func(ctx context.Context, name string) (bool, error) {
		records, err := resolver.LookupNS(ctx, name)
		return len(records) > 0, err
	})
}

// ZoneWith is Zone with a caller supplied NS-existence probe (used by tests).
func ZoneWith(ctx context.Context, host string, hasNS func(context.Context, string) (bool, error)) (string, error) {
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
		ok, err := hasNS(ctx, candidate)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			continue
		}
		if ok {
			return candidate, nil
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
