// Package sites holds the site domain rules: domain names, dates and renewal status.
package sites

import (
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// DomainError explains why a domain was refused; Suggestion is a cleaned value to offer.
type DomainError struct {
	Code       string
	Suggestion string
}

func (e *DomainError) Error() string { return e.Code }

var idnaProfile = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(true), idna.BidiRule())

// NormalizeDomain turns user input into the ASCII (punycode) host name stored and routed.
// Input with a scheme, path, port, query or credentials is refused with a suggestion.
func NormalizeDomain(input string, reserved ...string) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", &DomainError{Code: "domain.empty"}
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return "", &DomainError{Code: "domain.whitespace"}
	}
	if strings.Contains(s, "://") || strings.ContainsAny(s, "/?#@") || strings.Count(s, ":") == 1 {
		raw := s
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		suggestion := ""
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			suggestion = strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		}
		return "", &DomainError{Code: "domain.not_bare", Suggestion: suggestion}
	}
	s = strings.TrimSuffix(s, ".")
	if _, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return "", &DomainError{Code: "domain.ip_address"}
	}
	ascii, err := idnaProfile.ToASCII(s)
	if err != nil {
		return "", &DomainError{Code: "domain.invalid"}
	}
	ascii = strings.ToLower(ascii)
	if !manifest.ValidHost(ascii) {
		return "", &DomainError{Code: "domain.invalid"}
	}
	last := ascii[strings.LastIndexByte(ascii, '.')+1:]
	if last == "localhost" || last == "local" || last == "internal" || len(last) < 2 || strings.Trim(last, "0123456789") == "" {
		return "", &DomainError{Code: "domain.invalid"}
	}
	for _, r := range reserved {
		if r != "" && ascii == strings.ToLower(r) {
			return "", &DomainError{Code: "domain.reserved"}
		}
	}
	return ascii, nil
}

// DisplayDomain converts a stored ASCII domain to its Unicode form for display.
func DisplayDomain(ascii string) string {
	if u, err := idna.ToUnicode(ascii); err == nil {
		return u
	}
	return ascii
}

// IsApex reports whether a stored domain is a registrable name: its public suffix plus one
// label (example.com, example.co.uk), the name a "www." usually goes in front of.
func IsApex(ascii string) bool {
	d, err := publicsuffix.EffectiveTLDPlusOne(ascii)
	return err == nil && d == ascii
}

// WWWTwin returns the other spelling of a registrable name: www.<apex> for an apex and the
// apex for www.<apex>. Every other name has none ("").
func WWWTwin(ascii string) string {
	if rest, ok := strings.CutPrefix(ascii, "www."); ok {
		if IsApex(rest) {
			return rest
		}
		return "" // never www.www.
	}
	if IsApex(ascii) {
		return "www." + ascii
	}
	return ""
}
