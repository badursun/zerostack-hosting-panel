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

func panelTexts(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var labels map[string]any
	if err := json.Unmarshal(raw, &labels); err != nil {
		t.Fatal(err)
	}
	return labels
}

// Every action in the audit log needs a readable name in the panel; without one its code is shown.
func TestAuditActionsHaveLabels(t *testing.T) {
	labels := panelTexts(t)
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

// Every tool of the agent needs a word for the chat; without one its code name is shown.
func TestAgentToolsHaveWords(t *testing.T) {
	src, err := os.ReadFile("../siteops/tools.go")
	if err != nil {
		t.Fatal(err)
	}
	labels := panelTexts(t)
	tools := regexp.MustCompile(`(?m)^\t\tname:\s+"([a-z_]+)"`).FindAllSubmatch(src, -1)
	if len(tools) < 10 {
		t.Fatalf("only %d tools found: the pattern no longer fits the code", len(tools))
	}
	for _, m := range tools {
		if _, ok := labels["agent.tool."+string(m[1])]; !ok {
			t.Errorf("agent tool %s has no text in web/src/locales (agent.tool.%s)", m[1], m[1])
		}
	}
}
