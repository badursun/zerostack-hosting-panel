package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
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

func TestRestoreCommand(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s3 := s3fake.New(t, time.Now)
	keyText := secrets.GenerateKey()
	key, _ := secrets.ParseKey(keyText)

	old := t.TempDir()
	d, err := db.Open(ctx, control.DBPath(old))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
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
	if err := backup.New(store, "zs", d, pub, filepath.Join(old, "tmp"), key, log).Run(ctx, "manual"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	for k, v := range map[string]string{"DATA_DIR": dir, "PANEL_HOST": "panel.example.com", "SECRET_KEY": keyText, "S3_ENDPOINT": s3.URL,
		"S3_BUCKET": s3fake.Bucket, "S3_PREFIX": "zs", "S3_ACCESS_KEY": "a", "S3_SECRET_KEY": "s"} {
		t.Setenv("ZEROSTACK_"+k, v)
	}
	call := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := run(append([]string{"restore"}, args...), &out, &errOut)
		return code, out.String() + errOut.String()
	}
	if code, out := call("--list"); code != 0 || !strings.HasSuffix(strings.TrimSpace(out), "Z") {
		t.Fatalf("list: %d %s", code, out)
	}
	if code, out := call("--snapshot", "latest"); code != 0 || !strings.Contains(out, "1 of 1 sites restored") {
		t.Fatalf("restore: %d %s", code, out)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "content", "manifest.json")); err != nil || !strings.Contains(string(b), "acme.example.com") {
		t.Fatalf("manifest: %v", err)
	}
	if code, out := call("--snapshot", "latest"); code != 1 || !strings.Contains(out, "empty data directory") {
		t.Fatalf("second restore: %d %s", code, out)
	}

	// A wrong key is named clearly, writes nothing, and the same empty directory can be
	// restored with the right key afterwards.
	wrongDir := t.TempDir()
	t.Setenv("ZEROSTACK_DATA_DIR", wrongDir)
	t.Setenv("ZEROSTACK_SECRET_KEY", secrets.GenerateKey())
	if code, out := call("--snapshot", "latest"); code != 1 || !strings.Contains(out, "ZEROSTACK_SECRET_KEY") || strings.Contains(out, "panic") {
		t.Fatalf("wrong key: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(wrongDir, "control", "zerostack.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrong key left a database: %v", err)
	}
	t.Setenv("ZEROSTACK_SECRET_KEY", keyText)
	if code, out := call("--snapshot", "latest"); code != 0 || !strings.Contains(out, "1 of 1 sites restored") {
		t.Fatalf("restore after wrong key: %d %s", code, out)
	}
}
