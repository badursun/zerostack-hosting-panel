package content

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithoutTracking(t *testing.T) {
	for raw, want := range map[string]string{
		"":                             "",
		"id=7":                         "id=7",
		"id=7&fbclid=x":                "id=7",
		"UTM_source=a&id=7&utm_term=b": "id=7",
		"gclid=1":                      "",
		"utm%5Fsource=a&id=%FC":        "id=%FC",
		"fbclid2=1&utm=2&%zz=3":        "fbclid2=1&utm=2&%zz=3",
	} {
		if got := WithoutTracking(raw); got != want {
			t.Errorf("WithoutTracking(%q) = %q, want %q", raw, got, want)
		}
	}
}

// The export tool is a module of its own and has its own copy: a page it treats as one address
// must be one address here too.
func TestTrackingIsTheSameInTheExportTool(t *testing.T) {
	body := func(file, signature string) string {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(b), signature+"(")
		if !ok {
			t.Fatalf("%s: no %s", file, signature)
		}
		code, _, _ := strings.Cut(rest, "\n}\n")
		return code
	}
	tool := filepath.Join("..", "..", "tools", "siteexport", "urls.go")
	for here, there := range map[string]string{"func isTracking": "func isTracking", "func WithoutTracking": "func withoutTracking"} {
		if body("index.go", here) != body(tool, there) {
			t.Errorf("%s in index.go and %s in tools/siteexport/urls.go differ", here, there)
		}
	}
}
