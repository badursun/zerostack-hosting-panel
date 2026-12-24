package i18n

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// auditCall finds the action name where the panel and the shared operation layer write to the audit log.
var auditCall = regexp.MustCompile(`(?:\.audited\(r|\bl\.audit\(ctx, p), "([a-z0-9_.]+)"`)

// Every action in the audit log needs a readable name in the panel; without one its code is shown.
func TestAuditActionsHaveLabels(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var labels map[string]any
	if err := json.Unmarshal(raw, &labels); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, dir := range []string{"../control", "../siteops"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			for _, m := range auditCall.FindAllSubmatch(src, -1) {
				found[string(m[1])] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) < 40 {
		t.Fatalf("only %d audit actions found: the pattern no longer fits the code", len(found))
	}
	for action := range found {
		if _, ok := labels["audit.action."+action]; !ok {
			t.Errorf("audit action %q has no label in web/src/locales (audit.action.%s)", action, action)
		}
	}
}
