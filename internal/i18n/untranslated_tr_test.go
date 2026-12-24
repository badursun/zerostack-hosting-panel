package i18n

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

// sameInBothLanguages are the Turkish texts that may equal the English ones: names of products,
// services and their fields as the user meets them there (Cloudflare permission names, the S3 and
// GitHub field labels), technical units, words that are the same in Turkish, and sample names. Any
// other Turkish text equal to its English one was left untranslated (a "Rollback" on the Turkish
// update screen, for example) and fails the test; translate it, or add it here with its reason.
var sameInBothLanguages = map[string]string{
	"ZeroStack": "product", "English": "language names", "Türkçe": "language names",
	"GitHub": "service", "GitLab": "service", "Git": "tool", "Cloudflare": "service",
	"Turnstile": "Cloudflare product", "Bot Fight Mode": "Cloudflare product",
	"Pro": "Cloudflare plan", "Business": "Cloudflare plan",
	"Flexible": "Cloudflare SSL mode", "Full": "Cloudflare SSL mode", "Full (strict)": "Cloudflare SSL mode",
	"Zone: Read": "Cloudflare permission", "Zone Settings: Read": "Cloudflare permission",
	"DNS: Read": "Cloudflare permission", "DNS: Edit": "Cloudflare permission",
	"Cache Purge: Purge": "Cloudflare permission", "Config Rules: Edit": "Cloudflare permission",
	"Bot Management: Edit": "Cloudflare permission", "SSL and Certificates: Edit": "Cloudflare permission",
	"Turnstile: Edit": "Cloudflare permission",
	"SSL: ":           "SSL mode line", "TTL: ": "DNS record TTL",
	"Deploy key": "GitHub's name", "Push webhook": "GitHub's name", "Payload URL": "GitHub field",
	"Secret": "GitHub webhook field",
	"Bucket": "S3 term", "Access Key ID": "S3 field", "Secret Access Key": "S3 field",
	"p50": "unit", "p95": "unit", "p99": "unit", "br": "encoding", "gzip": "encoding",
	"Site": "Turkish word", "Model": "Turkish word", "Port": "Turkish word", "Plan": "Turkish word", "Plan: ": "Turkish word",
	"Logo": "Turkish word", "Disk": "Turkish word", " model": "Turkish word (after a count)", "Test": "Turkish word", "Widget": "Turkish usage",
	"Claude Code": "product", "Claude Desktop": "product", "Cursor": "product",
	"Claude, ":  "product name in the default MCP token name",
	"Anthropic": "AI vendor", "OpenAI": "AI vendor", "OpenCode Go": "AI vendor's service",
	"Anthropic Messages": "API format name", "OpenAI Responses": "API format name", "Chat Completions": "API format name",
}

// Placeholders, addresses and signs carry no language.
var noLanguage = regexp.MustCompile(`\{[^}]*\}|https?://\S+`)

var letter = regexp.MustCompile(`\pL`)

func TestTurkishTextsAreTranslated(t *testing.T) {
	root := filepath.Join("..", "..")
	// The panel and the mails and public pages of the server. The project page (site/) has its own
	// review: code, file names and sample chats there are not wording.
	for _, dir := range []string{"web/src/locales", "internal/i18n/catalogs"} {
		en := flatTexts(t, filepath.Join(root, filepath.FromSlash(dir), "en.json"))
		tr := flatTexts(t, filepath.Join(root, filepath.FromSlash(dir), "tr.json"))
		keys := make([]string, 0, len(en))
		for k := range en {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if untranslated(en[k], tr[k]) {
				t.Errorf("%s/tr.json %s = %q is the English text", dir, k, tr[k])
			}
		}
	}
}

func TestUntranslatedTextsAreFound(t *testing.T) {
	for _, c := range []struct {
		en, tr string
		want   bool
	}{
		{"Rollback", "Rollback", true},
		{"Rollback", "Önceki sürüme dön", false},
		{"{what}: {from} → {to}", "{what}: {from} → {to}", false},
		{"Cloudflare", "Cloudflare", false},
		{"SSL: {mode}", "SSL: {mode}", false},
		{"Private", "Private", true},
		{"Open {url}", "Open {url}", true},
	} {
		if got := untranslated(c.en, c.tr); got != c.want {
			t.Errorf("untranslated(%q, %q) = %v, want %v", c.en, c.tr, got, c.want)
		}
	}
}

// untranslated tells a Turkish text that is the English one and has words of its own.
func untranslated(en, tr string) bool {
	if en != tr {
		return false
	}
	words := noLanguage.ReplaceAllString(tr, "")
	if !letter.MatchString(words) {
		return false
	}
	_, same := sameInBothLanguages[words]
	return !same
}

// flatTexts reads a locale file as key path → text; plural forms and lists get their own paths.
func flatTexts(t *testing.T, path string) map[string]string {
	t.Helper()
	var v any
	if err := json.Unmarshal(readText(t, path), &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string]string{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch v := v.(type) {
		case string:
			out[prefix] = v
		case []any:
			for i, x := range v {
				walk(fmt.Sprintf("%s[%d]", prefix, i), x)
			}
		case map[string]any:
			for k, x := range v {
				if prefix != "" {
					k = prefix + "." + k
				}
				walk(k, x)
			}
		}
	}
	walk("", v)
	return out
}
