package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGeneratedDocsAreUpToDate(t *testing.T) {
	cases := []struct {
		path, want, regen string
	}{
		{filepath.Join("..", "..", "deploy", "CONFIGURATION.md"), Markdown(), "go run ./tools/configdoc -out deploy/CONFIGURATION.md"},
		{filepath.Join("..", "..", ".env.example"), EnvExample(), "go run ./tools/configdoc -env-out .env.example"},
	}
	for _, c := range cases {
		got, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatalf("%s: %v (run: %s)", c.path, err, c.regen)
		}
		if string(got) != c.want {
			t.Errorf("%s is stale; regenerate with:\n  %s", c.path, c.regen)
		}
	}
}

func TestEnvExamplesListEveryVariable(t *testing.T) {
	files := []string{
		filepath.Join("..", "..", ".env.example"),
		filepath.Join("..", "..", "deploy", "compose", "caddy", ".env.example"),
		filepath.Join("..", "..", "deploy", "compose", "traefik", ".env.example"),
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		text := string(b)
		for _, f := range Fields() {
			re := regexp.MustCompile(`(?m)^#?\s*` + regexp.QuoteMeta(f.Env) + `=`)
			if !re.MatchString(text) {
				t.Errorf("%s is missing %s", path, f.Env)
			}
		}
	}
}

func TestConfigurationMarkdownContainsEveryField(t *testing.T) {
	md := Markdown()
	for _, f := range Fields() {
		if !strings.Contains(md, "`"+f.Env+"`") || !strings.Contains(md, f.Help) {
			t.Errorf("Markdown missing %s or its help text", f.Env)
		}
	}
}
