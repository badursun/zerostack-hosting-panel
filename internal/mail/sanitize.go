package mail

import (
	"regexp"
	"strings"
)

var (
	authHeaderRe = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization)\s*:\s*[^\r\n]+`)
	bearerRe     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
	secretKVRe   = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|apikey)\b\s*[:=]\s*"?[^\s"&;,]+`)
	controlRe    = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]+`)
)

// SanitizeError strips credentials, auth headers and secrets from an error string, collapses
// control characters and caps the result at 500 characters (P6 security rules).
func SanitizeError(msg string, secrets ...string) string {
	for _, s := range secrets {
		if len(s) >= 4 {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	msg = authHeaderRe.ReplaceAllString(msg, "$1: [redacted]")
	msg = bearerRe.ReplaceAllString(msg, "$1 [redacted]")
	msg = secretKVRe.ReplaceAllString(msg, "$1=[redacted]")
	msg = controlRe.ReplaceAllString(msg, " ")
	msg = strings.ReplaceAll(msg, "\r", " ")
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}

// cleanHeader removes line breaks and control characters from a value that goes into a
// mail header (defense in depth against header injection via site names or domains).
func cleanHeader(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = controlRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
