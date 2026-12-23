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

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func TestRestoreSitesOnlyCommand(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s3 := s3fake.New(t, time.Now)
	lostKey, _ := secrets.ParseKey(secrets.GenerateKey())

	old := t.TempDir()
	d, err := db.Open(ctx, control.DBPath(old))
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := publish.New(d, old, "panel.example.com", time.UTC, log)
	zipPath := filepath.Join(t.TempDir(), "s.zip")
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("index.html")
	io.WriteString(w, "hello")
	z.Close()
	os.WriteFile(zipPath, buf.Bytes(), 0o600)
	if _, _, err := pub.Create(ctx, publish.CreateInput{Name: "Acme", Domain: "acme.example.com", ExpiresOn: "2030-01-01", ZipPath: zipPath}); err != nil {
		t.Fatal(err)
	}
	store := &backup.S3{Endpoint: s3.URL, Region: "auto", Bucket: s3fake.Bucket, AccessKey: "a", SecretKey: "s"}
	if err := backup.New(store, "zs", d, pub, filepath.Join(old, "tmp"), lostKey, log).Run(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	d.Close()

	// A fresh installation with a new key; the old one is gone.
	dir := t.TempDir()
	for k, v := range map[string]string{"DATA_DIR": dir, "PANEL_HOST": "panel.example.com", "SECRET_KEY": secrets.GenerateKey(), "S3_ENDPOINT": s3.URL,
		"S3_BUCKET": s3fake.Bucket, "S3_PREFIX": "zs", "S3_ACCESS_KEY": "a", "S3_SECRET_KEY": "s"} {
		t.Setenv("ZEROSTACK_"+k, v)
	}
	call := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := run(append([]string{"restore"}, args...), &out, &errOut)
		return code, out.String() + errOut.String()
	}
	sites := func() int {
		d, err := db.Open(ctx, control.DBPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var n int
		d.R.QueryRow(`SELECT count(*) FROM sites`).Scan(&n)
		return n
	}
	if code, out := call("--dry-run"); code != 2 {
		t.Fatalf("--dry-run without --sites-only: %d %s", code, out)
	}
	code, out := call("--sites-only", "--dry-run")
	if code != 0 || !strings.Contains(out, "cannot be verified") || !strings.Contains(out, "Acme (") || !strings.Contains(out, "nothing was changed") || !strings.Contains(out, "Not brought back") {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if n := sites(); n != 0 {
		t.Fatalf("dry run created %d sites", n)
	}
	if code, out := call("--sites-only"); code != 1 || !strings.Contains(out, "--trust-storage") || sites() != 0 {
		t.Fatalf("unverified without --trust-storage: %d %s", code, out)
	}
	code, out = call("--sites-only", "--trust-storage")
	if code != 0 || !strings.Contains(out, "1 of 1 sites restored") || !strings.Contains(out, "Start control and origin now") {
		t.Fatalf("sites only: %d %s", code, out)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "content", "manifest.json")); err != nil || !strings.Contains(string(b), "acme.example.com") {
		t.Fatalf("manifest after sites-only restore: %v", err)
	}
	// Running it again changes nothing in the number of sites.
	if code, out := call("--sites-only", "--trust-storage"); code != 0 || sites() != 1 {
		t.Fatalf("second run: %d %s", code, out)
	}
}
