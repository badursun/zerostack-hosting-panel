package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMigrateIdempotentAndSnapshot(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control", "zerostack.db")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('k', 'v', 1)`); err != nil {
		t.Fatal(err)
	}
	var mode string
	d.W.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode)
	if mode != "wal" {
		t.Fatalf("journal mode %q", mode)
	}
	d.Close()

	d, err = Open(ctx, path) // second open: nothing to apply
	if err != nil {
		t.Fatal(err)
	}
	var n int
	d.R.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n)
	if n != SchemaVersion() {
		t.Fatalf("applied %d migrations, want %d", n, SchemaVersion())
	}
	if _, err := d.R.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('x', 'y', 1)`); err == nil {
		t.Fatal("reader pool must be read-only")
	}

	snap := filepath.Join(t.TempDir(), "snap.db")
	if err := d.Snapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	d.Close()
	s, err := Open(ctx, snap)
	if err != nil {
		t.Fatal(err)
	}
	var v string
	s.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'k'`).Scan(&v)
	if v != "v" {
		t.Fatalf("snapshot lost data: %q", v)
	}
	s.Close()
}

func TestRefusesTamperedAndNewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "z.db")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	d.W.ExecContext(ctx, `UPDATE schema_migrations SET checksum = 'x' WHERE version = 1`)
	d.Close()
	if _, err := Open(ctx, path); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("tampered checksum: %v", err)
	}

	path2 := filepath.Join(t.TempDir(), "z.db")
	d, _ = Open(ctx, path2)
	d.W.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (999, 'future', 'x', 0)`)
	d.Close()
	if _, err := Open(ctx, path2); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("newer schema: %v", err)
	}
}
