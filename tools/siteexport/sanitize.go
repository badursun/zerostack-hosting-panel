package main

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	emailLikeRe  = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
	hexTokenRe   = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)
	tokenCharsRe = regexp.MustCompile(`^[A-Za-z0-9_\-+/=.]+$`)
	uuidRe       = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func sensitiveKey(key string) bool {
	norm := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(key)))
	if norm == "" {
		return false
	}
	switch norm {
	case "key", "code", "sig", "sid", "otp", "csrf", "xsrf", "pwd":
		return true
	}
	for _, suffix := range []string{
		"token", "secret", "password", "passwd", "apikey", "accesskey", "privatekey",
		"sessionid", "session", "signature", "authorization", "auth", "email", "mail",
	} {
		if strings.HasSuffix(norm, suffix) {
			return true
		}
	}
	return false
}

// sensitiveQuery reports whether a query value must not appear in a report, redirect
// output, or output file name: e-mail addresses, token-like values (hex or long mixed
// alphanumeric strings), and values of clearly sensitive parameter names (including
// camelCase names such as accessToken, sessionId and apiKey).
func sensitiveQuery(key, value string) bool {
	if sensitiveKey(key) {
		return value != ""
	}
	v := strings.TrimSpace(value)
	if v == "" {
		return false
	}
	if emailLikeRe.MatchString(v) {
		return true
	}
	if len(v) >= 16 && hexTokenRe.MatchString(v) {
		return true
	}
	if len(v) >= 24 && tokenCharsRe.MatchString(v) {
		return true
	}
	if len(v) >= 16 && tokenCharsRe.MatchString(v) {
		letters, digits := false, false
		for _, r := range v {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
				letters = true
			case r >= '0' && r <= '9':
				digits = true
			}
		}
		return letters && digits
	}
	return false
}

func unescapeQueryPart(s string) string {
	if v, err := url.QueryUnescape(s); err == nil {
		return v
	}
	return s
}

func maskRawQuery(raw string) string {
	if raw == "" {
		return raw
	}
	parts := strings.Split(raw, "&")
	for i, part := range parts {
		if part == "" {
			continue
		}
		keyRaw, valRaw, hasValue := strings.Cut(part, "=")
		if !hasValue || valRaw == "" {
			continue
		}
		if sensitiveQuery(unescapeQueryPart(keyRaw), unescapeQueryPart(valRaw)) {
			parts[i] = keyRaw + "=REDACTED"
		}
	}
	return strings.Join(parts, "&")
}

func maskFragment(frag string) string {
	if frag == "" {
		return frag
	}
	if strings.Contains(frag, "=") || strings.Contains(frag, "&") {
		parts := strings.Split(frag, "&")
		for i, part := range parts {
			keyRaw, valRaw, hasValue := strings.Cut(part, "=")
			if !hasValue {
				if sensitiveQuery("", unescapeQueryPart(part)) {
					parts[i] = "REDACTED"
				}
				continue
			}
			if sensitiveQuery(unescapeQueryPart(keyRaw), unescapeQueryPart(valRaw)) {
				parts[i] = keyRaw + "=REDACTED"
			}
		}
		return strings.Join(parts, "&")
	}
	if sensitiveQuery("", unescapeQueryPart(frag)) {
		return "REDACTED"
	}
	return frag
}

// sensitivePathSegment reports whether one URL path segment looks like an e-mail address or
// an opaque token (hex/base64-like blob without ordinary slug separators). Ordinary file and
// directory names such as page-token-a1b2c3d4.html are not treated as secrets.
func sensitivePathSegment(seg string) bool {
	if emailLikeRe.MatchString(seg) {
		return true
	}
	if uuidRe.MatchString(seg) {
		return true
	}
	if len(seg) >= 16 && hexTokenRe.MatchString(seg) {
		return true
	}
	if len(seg) >= 20 && tokenCharsRe.MatchString(seg) && !strings.ContainsAny(seg, "-_") {
		return true
	}
	return false
}

// maskEscapedPath masks path segments that look like an e-mail address or a token.
func maskEscapedPath(escaped string) string {
	if escaped == "" || escaped == "/" {
		return escaped
	}
	parts := strings.Split(escaped, "/")
	for i, seg := range parts {
		if seg == "" {
			continue
		}
		if sensitivePathSegment(unescapeQueryPart(seg)) {
			parts[i] = "REDACTED"
		}
	}
	return strings.Join(parts, "/")
}

// maskURLString returns a display form of raw with userinfo, sensitive query values,
// sensitive fragments and e-mail/token path segments removed. Use it for every URL that is
// written into a report or redirect file.
func maskURLString(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.User != nil {
		u.User = url.User("REDACTED")
	}
	if masked := maskEscapedPath(u.EscapedPath()); masked != u.EscapedPath() {
		u.Path = masked
		u.RawPath = ""
	}
	u.RawQuery = maskRawQuery(u.RawQuery)
	u.Fragment = maskFragment(u.Fragment)
	u.RawFragment = ""
	return u.String()
}

// maskPathQuery masks sensitive query values in a path+query string such as a redirect's
// old address.
func maskPathQuery(pathQuery string) string {
	u, err := url.Parse("https://example.invalid" + pathQuery)
	if err != nil {
		return pathQuery
	}
	out := maskEscapedPath(u.EscapedPath())
	if u.RawQuery != "" {
		out += "?" + maskRawQuery(u.RawQuery)
	}
	if u.Fragment != "" {
		out += "#" + maskFragment(u.Fragment)
	}
	return out
}

// sanitizeReport replaces raw URLs in every report field with their masked form.
func sanitizeReport(rep *reportDocument) {
	rep.StartURL = maskURLString(rep.StartURL)
	for i := range rep.Pages {
		p := &rep.Pages[i]
		p.URL = maskURLString(p.URL)
		if p.FinalURL != "" {
			p.FinalURL = maskURLString(p.FinalURL)
			if p.FinalURL == p.URL {
				p.FinalURL = ""
			}
		}
	}
	for i := range rep.Files {
		rep.Files[i].URL = maskURLString(rep.Files[i].URL)
	}
	for i := range rep.Failures {
		rep.Failures[i].URL = maskURLString(rep.Failures[i].URL)
	}
	for i := range rep.ExternalDomains {
		for j := range rep.ExternalDomains[i].Examples {
			rep.ExternalDomains[i].Examples[j] = maskURLString(rep.ExternalDomains[i].Examples[j])
		}
	}
	for i := range rep.Forms {
		rep.Forms[i].Page = maskURLString(rep.Forms[i].Page)
		rep.Forms[i].Action = maskURLString(rep.Forms[i].Action)
	}
	for i := range rep.Skipped {
		rep.Skipped[i].URL = maskURLString(rep.Skipped[i].URL)
	}
	for i := range rep.DynamicEndpoints {
		rep.DynamicEndpoints[i] = maskURLString(rep.DynamicEndpoints[i])
	}
	for i := range rep.UnresolvedLinks {
		rep.UnresolvedLinks[i] = maskURLString(rep.UnresolvedLinks[i])
	}
	for i := range rep.Retries {
		rep.Retries[i].URL = maskURLString(rep.Retries[i].URL)
	}
}
