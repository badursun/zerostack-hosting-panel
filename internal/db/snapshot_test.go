package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSnapshotFileCopiesLiveDatabaseWithoutTouchingIt(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	live, err := Open(ctx, filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err := live.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('marker', 'live', 1)`); err != nil {
		t.Fatal(err)
	}
	before := SchemaVersion()
	copyPath := filepath.Join(dir, "copy.db")
	if err := SnapshotFile(ctx, live.Path, copyPath); err != nil {
		t.Fatalf("snapshot while the database is open: %v", err)
	}
	copyDB, err := Open(ctx, copyPath)
	if err != nil {
		t.Fatalf("open copy: %v", err)
	}
	defer copyDB.Close()
	var marker string
	if err := copyDB.R.QueryRow(`SELECT value FROM settings WHERE key = 'marker'`).Scan(&marker); err != nil || marker != "live" {
		t.Fatalf("copy marker: %q %v", marker, err)
	}
	if got, err := SchemaVersionOf(ctx, live.Path); err != nil || got != before {
		t.Fatalf("live schema: %d %v, want %d", got, err, before)
	}
	// The source database was not migrated or replaced: it is still open and writable.
	if _, err := live.W.Exec(`UPDATE settings SET value = 'still live' WHERE key = 'marker'`); err != nil {
		t.Fatalf("live database no longer writable: %v", err)
	}
	if err := SnapshotFile(ctx, live.Path, copyPath); err == nil {
		t.Fatal("overwrote an existing snapshot target")
	}
}
