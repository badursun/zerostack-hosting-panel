package launcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSelectRunsCurrentBinary(t *testing.T) {
	cases := map[string]func(t *testing.T) string{
		"no data dir":    func(*testing.T) string { return "" },
		"empty data dir": func(t *testing.T) string { return t.TempDir() },
		"release present": func(t *testing.T) string {
			dir := t.TempDir()
			rel := filepath.Join(dir, "releases")
			if err := os.MkdirAll(filepath.Join(rel, "v9.9.9"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("v9.9.9", filepath.Join(rel, "current")); err != nil {
				t.Fatal(err)
			}
			return dir
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			d := Select(setup(t))
			if d.Exec != "" {
				t.Fatalf("expected to keep running this binary, got exec %q", d.Exec)
			}
			if d.Reason == "" {
				t.Fatal("decision must carry a reason")
			}
		})
	}
}
