// Package cloudflare talks to the Cloudflare v4 API for the optional Cloudflare integration
// (ADR-0017): token verification, zone/SSL/DNS status and hostname-scoped cache purge.
// Tokens are only ever sent to api.cloudflare.com (or the test base URL); redirects are not
// followed and errors never contain a token.
package cloudflare

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// DefaultBaseURL is the only API host used in production.
const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

// Stable API error codes (the panel translates them).
const (
	CodeTokenInvalid      = "cloudflare.token_invalid"
	CodeTokenInactive     = "cloudflare.token_inactive"
	CodeMissingPermission = "cloudflare.missing_permission"
	CodeRateLimited       = "cloudflare.rate_limited"
	CodeZoneMissing       = "cloudflare.zone_missing"
	CodePlanUnsupported   = "cloudflare.plan_unsupported"
	CodeTimeout           = "cloudflare.timeout"
	CodeInvalidHost       = "cloudflare.invalid_host"
	CodeAPI               = "cloudflare.api"
	CodeNotConfigured     = "cloudflare.not_configured"
	CodeNoZone            = "cloudflare.no_zone"
	CodeDNSChanged        = "cloudflare.dns_changed"
	CodeConfirmRequired   = "cloudflare.confirm_required"
	CodeDomainNotFound    = "cloudflare.domain_not_found"
	CodeNoPublicIPs       = "cloudflare.dns_no_public_ips"
	CodeDNSRecordMissing  = "cloudflare.dns_record_missing"
	CodeDNSRestoreFailed  = "cloudflare.dns_restore_failed"
	CodeDNSInvalidProxied = "cloudflare.dns_invalid_proxied"
	CodeProtectionChanged = "cloudflare.protection_changed"
	CodeBotNotManaged     = "cloudflare.bot_not_managed"
	CodeBotUnsupported    = "cloudflare.bot_unsupported"
)

// Error is a refusal with a stable code, optional parameters and a sanitized detail string
// for logs only (never sent to the panel or logs raw).
type Error struct {
	Code   string
	Params map[string]any
	Detail string
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return e.Code + ": " + e.Detail
	}
	return e.Code
}

// CodeOf returns the Cloudflare error code of err, or "" when it is not a Cloudflare error.
func CodeOf(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// TokenInfo is what /user/tokens/verify reports.
type TokenInfo struct {
	ID        string  `json:"id"`
	Status    string  `json:"status"`
	NotBefore *string `json:"not_before"`
	ExpiresOn *string `json:"expires_on"`
}

// Zone is a zone the token can read.
type Zone struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	NameServers []string `json:"name_servers,omitempty"`
	Account     struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

// MatchZone finds the zone that owns domain by the longest suffix: the domain equals the
// zone name or ends with "." + zone name. Zone names are compared case-insensitively.
func MatchZone(domain string, zones []Zone) (Zone, bool) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	var best Zone
	bestLen := -1
	for _, z := range zones {
		n := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(z.Name), "."))
		if n == "" {
			continue
		}
		if d == n || strings.HasSuffix(d, "."+n) {
			if len(n) > bestLen {
				best, bestLen = z, len(n)
			}
		}
	}
	return best, bestLen >= 0
}

// NormalizeHost validates and lowercases a hostname for a cache purge list. Only bare
// hostnames are accepted (no scheme, path, port or whitespace).
func NormalizeHost(host string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(h, ".")
	if h == "" || len(h) > 253 || strings.ContainsAny(h, "/:@?#\\ \t\r\n") || strings.HasPrefix(h, ".") || strings.Contains(h, "..") {
		return "", false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return "", false
		}
	}
	// No leading/trailing hyphen in any label.
	for _, label := range strings.Split(h, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", false
		}
	}
	return h, true
}

var (
	bearerRe    = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
	secretKeyRe = regexp.MustCompile(`(?i)\b(token|api[_-]?key|authorization)\b\s*[:=]\s*"?[^\s"&;,]+`)
	controlRe   = regexp.MustCompile(`[\x00-\x1f\x7f]+`)
)

// SanitizeError removes the token, auth headers and token-looking values from a provider
// message and caps it at 300 characters.
func SanitizeError(msg, token string) string {
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[redacted]")
	}
	msg = bearerRe.ReplaceAllString(msg, "$1 [redacted]")
	msg = secretKeyRe.ReplaceAllString(msg, "$1=[redacted]")
	msg = controlRe.ReplaceAllString(msg, " ")
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// RetryAfter extracts a whole-second wait from an HTTP Retry-After header (or a sane default).
func retryAfterSeconds(v string) int {
	if v == "" {
		return 60
	}
	if d, err := time.ParseDuration(strings.TrimSpace(v) + "s"); err == nil && d > 0 {
		s := int(d / time.Second)
		if s > 3600 {
			s = 3600
		}
		return s
	}
	return 60
}
