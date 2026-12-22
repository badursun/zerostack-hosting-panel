package proxy

import "strings"

// registryLabels are the second-level names under which a country's registry sells domains,
// as deploy/install.sh also lists them (example.com.tr is registered at the third label).
var registryLabels = map[string]bool{
	"com": true, "net": true, "org": true, "gen": true, "web": true, "info": true, "biz": true,
	"co": true, "ac": true, "edu": true, "gov": true, "or": true, "ne": true, "go": true,
	"ltd": true, "plc": true, "me": true, "sch": true, "k12": true, "bel": true, "av": true,
	"dr": true, "name": true, "tv": true, "tel": true, "bbs": true, "pol": true,
}

func hostLabels(host string) []string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return nil
	}
	return strings.Split(host, ".")
}

// registeredLabelCount says how many labels the registered domain has: example.com 2,
// example.com.tr 3.
func registeredLabelCount(labels []string) int {
	if len(labels) > 2 && len(labels[len(labels)-1]) == 2 && registryLabels[labels[len(labels)-2]] {
		return 3
	}
	return 2
}

// Zone returns the registered domain (zone) a host belongs to.
func Zone(host string) string {
	labels := hostLabels(host)
	if len(labels) == 0 {
		return ""
	}
	n := registeredLabelCount(labels)
	if len(labels) <= n {
		return strings.Join(labels, ".")
	}
	return strings.Join(labels[len(labels)-n:], ".")
}

// BeyondOneLevel reports whether a host is more than one label below its registered zone.
// Cloudflare's free Universal SSL certificate covers the zone and one level below it
// (*.example.com), but not names such as p.sub.example.com.
func BeyondOneLevel(host string) bool {
	labels := hostLabels(host)
	if len(labels) == 0 {
		return false
	}
	return len(labels) > registeredLabelCount(labels)+1
}

// BeyondZoneOneLevel reports whether host is more than one label below zone. The preview
// placement rule itself (one-level suggestion, apex fallback) lives in internal/previewhost.
func BeyondZoneOneLevel(host, zone string) bool {
	host, zone = strings.ToLower(strings.TrimSuffix(host, ".")), strings.ToLower(strings.TrimSuffix(zone, "."))
	if host == "" || zone == "" || !strings.HasSuffix(host, "."+zone) {
		return BeyondOneLevel(host)
	}
	prefix := strings.TrimSuffix(host, "."+zone)
	return strings.Contains(prefix, ".")
}
