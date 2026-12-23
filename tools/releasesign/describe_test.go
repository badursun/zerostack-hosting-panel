package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

const log = "# Changelog\n\n## [Unreleased]\n\n### Added\n- Next\n\n## [0.2.0] - 2027-01-01\n\n### Fixed\n- This\n\n## [0.1.0]\n- Old\n"

func TestDescribe(t *testing.T) {
	dir := t.TempDir()
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(dir, "zerostack_linux_"+arch), []byte("binary "+arch), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"zerostack-mcp_darwin_arm64", "zerostack-mcp_windows_amd64.exe", "zerostack-mcp_linux_amd64"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("bridge "+name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"compose-standalone.yml", "compose-caddy.yml", "compose-traefik.yml", "Caddyfile", "test-site.zip"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("installer file "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const url = "https://example.com/v0.2.0"
	if err := describe("v0.2.0", url, dir, log, time.Unix(1_800_000_000, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	var r update.Release
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	wantLog := "## [0.2.0] - 2027-01-01\n\n### Fixed\n- This\n\n## [0.1.0]\n\n- Old"
	if r.Changelog != wantLog || r.SchemaVersion != db.SchemaVersion() || len(r.Assets) != 2 {
		t.Fatalf("%+v", r)
	}
	a, err := r.For("v0.1.0", "linux/arm64", false)
	if err != nil || a.URL != url+"/zerostack_linux_arm64" {
		t.Fatalf("%+v %v", a, err)
	}
	if err := update.Check(filepath.Join(dir, "zerostack_linux_arm64"), a); err != nil {
		t.Fatal(err)
	}
	sums, _ := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if !strings.Contains(string(sums), a.SHA256+"  zerostack_linux_arm64\n") {
		t.Fatalf("sums: %s", sums)
	}
	for _, name := range []string{"compose-standalone.yml", "compose-caddy.yml", "compose-traefik.yml", "Caddyfile", "test-site.zip"} {
		sum, _, err := hashFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(sums), sum+"  "+name+"\n") {
			t.Fatalf("SHA256SUMS does not cover installer file %s: %s", name, sums)
		}
	}
	if len(r.Assets) != 2 {
		t.Fatalf("installer files must not become update assets: %+v", r.Assets)
	}
	// The MCP bridge is listed apart: the updater never takes it for the server.
	if len(r.Clients) != 3 || r.Clients["windows/amd64"].URL != url+"/zerostack-mcp_windows_amd64.exe" {
		t.Fatalf("clients: %+v", r.Clients)
	}
	if !strings.Contains(string(sums), r.Clients["darwin/arm64"].SHA256+"  zerostack-mcp_darwin_arm64\n") {
		t.Fatalf("SHA256SUMS does not cover the bridge: %s", sums)
	}
	if _, err := r.For("v0.1.0", "darwin/arm64", false); err == nil {
		t.Fatal("a client binary was offered as a server update")
	}
	if err := describe("v0.3.0", url, dir, log, time.Now()); err == nil {
		t.Fatal("a version without a changelog section was described")
	}
	wantRC := "## [0.3.0-rc.1]\n\n### Added\n- Next\n\n## [0.2.0] - 2027-01-01\n\n### Fixed\n- This\n\n## [0.1.0]\n\n- Old"
	if got, err := changes(log, "v0.3.0-rc.1"); err != nil || got != wantRC {
		t.Fatalf("release candidate: %q %v", got, err)
	}
	// Only sections newer than the oldest direct-update version are kept for the update panel.
	wantSince := "## [0.2.0] - 2027-01-01\n\n### Fixed\n- This"
	if got, err := changesSince(log, "v0.2.0", "v0.1.0"); err != nil || got != wantSince {
		t.Fatalf("sections after minimum: %q %v", got, err)
	}
	// Release candidates without their own section use Unreleased under the target version.
	rcLog := "# Changelog\n\n## [Unreleased]\n\n### Fixed\n- New\n\n## [0.1.0-rc.2]\n\n### Added\n- Earlier\n\n## [0.1.0-rc.1]\n\n### Added\n- First\n"
	wantRC2 := "## [0.1.0-rc.3]\n\n### Fixed\n- New\n\n## [0.1.0-rc.2]\n\n### Added\n- Earlier"
	if got, err := changesSince(rcLog, "v0.1.0-rc.3", "v0.1.0-rc.1"); err != nil || got != wantRC2 {
		t.Fatalf("rc after minimum: %q %v", got, err)
	}
	if err := describe("v0.2.0", url, t.TempDir(), log, time.Now()); err == nil {
		t.Fatal("described a release without binaries")
	}
}
