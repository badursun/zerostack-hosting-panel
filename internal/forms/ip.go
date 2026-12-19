package forms

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Cloudflare's published proxy ranges (https://www.cloudflare.com/ips/).
var cloudflareRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", // scan-private:allow (Cloudflare published ranges)
		"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", // scan-private:allow (Cloudflare published ranges)
		"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22", // scan-private:allow (Cloudflare published ranges)
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func isCloudflare(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range cloudflareRanges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// visitorIP resolves the visitor address: X-Forwarded-For only from trusted proxies, and
// CF-Connecting-IP only when the address before it is one of Cloudflare's. IPv6 is counted
// as a /64 so one subscriber gets one identity.
func (s *Service) visitorIP(r *http.Request) netip.Addr {
	base := s.proxies.ClientIP(r)
	if !base.IsValid() {
		return netip.Addr{}
	}
	base = base.Unmap()
	if isCloudflare(base) {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" && !strings.Contains(cf, ",") {
			if a, err := netip.ParseAddr(cf); err == nil {
				base = a.Unmap()
			}
		}
	}
	return canonicalIP(base)
}

func canonicalIP(a netip.Addr) netip.Addr {
	if !a.IsValid() {
		return netip.Addr{}
	}
	a = a.Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.Masked().Addr()
		}
	}
	return a
}

func dayKey(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02")
}

func dayStart(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	lt := t.In(loc)
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
}

// ipHash is a daily HMAC of the visitor's canonical address: useful for counting, useless
// for finding people once the day's derived key is gone.
func (s *Service) ipHash(ip netip.Addr, now time.Time) string {
	if !ip.IsValid() {
		return ""
	}
	day := dayKey(now, s.loc)
	dayKey := hmac.New(sha256.New, s.ipKey)
	dayKey.Write([]byte(day))
	mac := hmac.New(sha256.New, dayKey.Sum(nil))
	mac.Write([]byte(canonicalIP(ip).String()))
	return hex.EncodeToString(mac.Sum(nil))
}
