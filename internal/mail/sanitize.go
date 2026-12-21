package mail

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	authHeaderRe = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization)\s*:\s*[^\r\n]+`)
	authCmdRe    = regexp.MustCompile(`(?i)\b(AUTH\s+(?:PLAIN|LOGIN))\s+[^\s]+`)
	bearerRe     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
	secretKVRe   = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|apikey)\b\s*[:=]\s*"?[^\s"&;,]+`)
	controlRe    = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]+`)
	tcpAddrRe    = regexp.MustCompile(`(?i)\b(tcp|udp)\s+(?:\[[0-9a-f:.]+\]|[0-9a-f:.]+)(?::\d+)?(?:->(?:\[[0-9a-f:.]+\]|[0-9a-f:.]+)(?::\d+)?)?`)
	bracketIPRe  = regexp.MustCompile(`\[[0-9a-f:.]+\](?::\d+)?`)
	ipv4Re       = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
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
	msg = authCmdRe.ReplaceAllString(msg, "$1 [redacted]")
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

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// redactToken removes every whole-token occurrence of secret, case-insensitively, including
// short hosts and usernames that SanitizeError leaves alone for other callers. Scanning is
// rune-based so case changes that alter UTF-8 byte length (e.g. Turkish İ → i) stay aligned.
func redactToken(msg, secret string) string {
	secretRunes := []rune(secret)
	if len(secretRunes) == 0 {
		return msg
	}
	lowerSecret := make([]rune, len(secretRunes))
	for i, r := range secretRunes {
		lowerSecret[i] = unicode.ToLower(r)
	}
	msgRunes := []rune(msg)
	lowerMsg := make([]rune, len(msgRunes))
	for i, r := range msgRunes {
		lowerMsg[i] = unicode.ToLower(r)
	}
	var b strings.Builder
	pos := 0
	for pos < len(msgRunes) {
		start := -1
		for i := pos; i+len(lowerSecret) <= len(lowerMsg); i++ {
			ok := true
			for j := range lowerSecret {
				if lowerMsg[i+j] != lowerSecret[j] {
					ok = false
					break
				}
			}
			if ok {
				start = i
				break
			}
		}
		if start < 0 {
			b.WriteString(string(msgRunes[pos:]))
			break
		}
		end := start + len(lowerSecret)
		if start > 0 && isWordRune(msgRunes[start-1]) {
			b.WriteString(string(msgRunes[pos : start+1]))
			pos = start + 1
			continue
		}
		if end < len(msgRunes) && isWordRune(msgRunes[end]) {
			b.WriteString(string(msgRunes[pos : start+1]))
			pos = start + 1
			continue
		}
		b.WriteString(string(msgRunes[pos:start]))
		b.WriteString("[redacted]")
		pos = end
	}
	return b.String()
}

// SanitizeDetail keeps a technical error readable as optional detail without exposing
// credentials, internal network addresses or host names. The raw text stays available after
// secrets and addresses are removed.
func SanitizeDetail(msg string, secrets ...string) string {
	msg = tcpAddrRe.ReplaceAllString(msg, "$1")
	msg = bracketIPRe.ReplaceAllString(msg, "[address]")
	msg = ipv4Re.ReplaceAllString(msg, "[address]")
	for _, s := range secrets {
		msg = redactToken(msg, strings.TrimSpace(s))
	}
	return SanitizeError(msg, secrets...)
}
