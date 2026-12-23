package main

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func siteZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := z.Create(name)
		io.WriteString(w, body)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAdminImportSites(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := publish.New(d, dir, "panel.example.com", time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))
	existing := filepath.Join(t.TempDir(), "e.zip")
	os.WriteFile(existing, siteZip(t, map[string]string{"index.html": "old"}), 0o600)
	if _, _, err := pub.Create(ctx, publish.CreateInput{Name: "Taken", Domain: "taken.example.com", ExpiresOn: "2030-01-01", ZipPath: existing}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for k, v := range map[string]string{"DATA_DIR": dir, "PANEL_HOST": "panel.example.com", "SECRET_KEY": secrets.GenerateKey()} {
		t.Setenv("ZEROSTACK_"+k, v)
	}

	exports := t.TempDir()
	write := func(name string, b []byte) { os.WriteFile(filepath.Join(exports, name), b, 0o600) }
	// An export with its manifest, a ZIP named after its domain, a taken domain and one without a domain.
	write("legacy.zip", siteZip(t, map[string]string{"index.html": "<h1>Legacy</h1>", "haber-id-7.html": "news"}))
	write("legacy.site.json", []byte(`{"format":"zerostack-site-1","name":"Legacy Ltd","domain":"legacy.example.com",
		"redirects":[{"from":"/haber.asp?id=7","to":"/haber-id-7.html","code":301},{"from":"/default.asp","to":"/","code":301}]}`))
	write("www.plain.example.com.zip", siteZip(t, map[string]string{"index.html": "plain"}))
	write("taken.example.com.zip", siteZip(t, map[string]string{"index.html": "again"}))
	write("nodomain.zip", siteZip(t, map[string]string{"index.html": "x"}))
	write("notes.txt", []byte("not a site"))

	call := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := run(append([]string{"admin", "import-sites"}, args...), &out, &errOut)
		return code, out.String() + errOut.String()
	}
	count := func() int {
		d, err := db.Open(ctx, control.DBPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var n int
		d.R.QueryRow(`SELECT count(*) FROM sites WHERE deleted_at IS NULL`).Scan(&n)
		return n
	}
	code, out := call("--dry-run", exports)
	if code != 0 || !strings.Contains(out, `would add legacy.zip: "Legacy Ltd" on legacy.example.com, 2 redirects`) ||
		!strings.Contains(out, "skipped   taken.example.com.zip") || !strings.Contains(out, "FAILED    nodomain.zip: no domain") || count() != 1 {
		t.Fatalf("dry run: %d %s", code, out)
	}
	code, out = call(exports)
	if code != 1 || !strings.Contains(out, "2 added, 1 skipped, 1 failed") {
		t.Fatalf("import: %d %s", code, out)
	}
	if n := count(); n != 3 {
		t.Fatalf("sites after import: %d", n)
	}
	d, _ = db.Open(ctx, control.DBPath(dir))
	pub, _ = publish.New(d, dir, "panel.example.com", time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))
	list, _ := pub.List(ctx)
	var legacy publish.Site
	for _, s := range list {
		if s.Name == "Legacy Ltd" {
			legacy = s
		}
	}
	rules, err := pub.Redirects(ctx, legacy.ID)
	if err != nil || len(rules) != 2 || rules[0].From != "/haber.asp?id=7" || legacy.PrimaryDomain() != "legacy.example.com" {
		t.Fatalf("legacy site %+v rules %+v %v", legacy, rules, err)
	}
	if !strings.Contains(out, `"plain.example.com" on plain.example.com`) {
		t.Fatalf("name from the file name: %s", out)
	}
	d.Close()
	// Again: everything is there already.
	if code, out := call(exports); !strings.Contains(out, "0 added, 3 skipped, 1 failed") {
		t.Fatalf("second run: %d %s", code, out)
	}

	// A ZIP of ZIPs works the same; only its top level is read.
	bundle := filepath.Join(t.TempDir(), "bundle.zip")
	os.WriteFile(bundle, siteZip(t, map[string]string{
		"bundle.example.com.zip":      string(siteZip(t, map[string]string{"index.html": "bundled"})),
		"nested/evil.example.com.zip": string(siteZip(t, map[string]string{"index.html": "no"})),
	}), 0o600)
	if code, out := call(bundle); code != 0 || !strings.Contains(out, "1 added, 0 skipped, 0 failed") {
		t.Fatalf("bundle: %d %s", code, out)
	}
}
