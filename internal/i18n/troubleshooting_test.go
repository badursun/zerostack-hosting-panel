package i18n

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The troubleshooting pages are found by what the panel says and linked from it, so they quote
// its texts exactly, keep their anchors, and show the same image commands as OPERATIONS.md.
func TestTroubleshootingPagesMatchThePanel(t *testing.T) {
	root := filepath.Join("..", "..")
	params := strings.NewReplacer("{image}", "v0.2.0", "{version}", "v0.2.1", "{retry_after}", "60", "{count}", "3")
	keys := []string{
		"update.imageOutdated", "update.result.rolledBackTitle", "update.result.rolledBackBody", "update.reason.blocked",
		"update.imageHint", "errors.auth.rate_limited", "keyBackup.otherKeyNotice", "domains.title", "domain.detail.tlsPending", "domains.checkNow",
	}
	anchor := regexp.MustCompile(`<a id="([^"]+)"></a>\n## `)
	commands := regexp.MustCompile(`(?s)\nTAG=v[^\n]+\n(.*?)` + "```")
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	want := commands.FindStringSubmatch(string(readText(t, filepath.Join(root, "deploy", "OPERATIONS.md"))))
	if want == nil {
		t.Fatal("OPERATIONS.md: the image commands were not found")
	}
	var anchors [][]string
	for lang, name := range map[string]string{"en": "TROUBLESHOOTING.md", "tr": "TROUBLESHOOTING.tr.md"} {
		page := string(readText(t, filepath.Join(root, "deploy", name)))
		var texts map[string]any
		if err := json.Unmarshal(readText(t, filepath.Join(root, "web", "src", "locales", lang+".json")), &texts); err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			text, ok := texts[key].(string)
			if forms, plural := texts[key].(map[string]any); plural {
				text, ok = forms["other"].(string)
			}
			if key == "update.result.rolledBackBody" { // names the version before
				text = strings.ReplaceAll(text, "{version}", "v0.2.0")
			}
			if text = params.Replace(text); !ok || !strings.Contains(flat(page), `"`+flat(text)+`"`) {
				t.Errorf("%s does not quote %s: %q", name, key, text)
			}
		}
		if got := commands.FindStringSubmatch(page); got == nil || got[1] != want[1] {
			t.Errorf("%s: the image commands differ from OPERATIONS.md", name)
		}
		var ids []string
		for _, m := range anchor.FindAllStringSubmatch(page, -1) {
			ids = append(ids, m[1])
			if !strings.Contains(page, "](#"+m[1]+")") {
				t.Errorf("%s: #%s is missing in the table", name, m[1])
			}
		}
		if len(ids) == 0 || ids[0] != "image-still-old" { // the panel links to it
			t.Errorf("%s: the first entry must be #image-still-old, got %q", name, ids)
		}
		anchors = append(anchors, ids)
	}
	if !slices.Equal(anchors[0], anchors[1]) {
		t.Errorf("the pages have different entries: %q and %q", anchors[0], anchors[1])
	}
}
