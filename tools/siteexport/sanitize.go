package main

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	emailLikeRe    = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
	sensitiveKeyRe = regexp.MustCompile(`(?i)(^|[_-])(token|secret|password|passwd|pwd|api[_-]?key|access[_-]?key|auth|authorization|session|sid|signature|sig|email|e[_-]?mail|mail|key|code)($|[_-])`)
	hexTokenRe     = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)
	tokenCharsRe   = regexp.MustCompile(`^[A-Za-z0-9_\-+/=.]+$`)
)

// sensitiveQuery reports whether a query value must not appear in a report, redirect
// output, or output file name: e-mail addresses, token-like values (hex or long mixed
// alphanumeric strings), and values of clearly sensitive parameter names.
func sensitiveQuery(key, value string) bool {
	if sensitiveKeyRe.MatchString(strings.ToLower(key)) {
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

// maskURLString returns a display form of raw with userinfo and sensitive query values
// removed. Use it for every URL that is written into a report or redirect file.
func maskURLString(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.User != nil {
		u.User = url.User("REDACTED")
	}
	u.RawQuery = maskRawQuery(u.RawQuery)
	return u.String()
}

// maskPathQuery masks sensitive query values in a path+query string such as a redirect's
// old address.
func maskPathQuery(pathQuery string) string {
	u, err := url.Parse("https://example.invalid" + pathQuery)
	if err != nil {
		return pathQuery
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + maskRawQuery(u.RawQuery)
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
