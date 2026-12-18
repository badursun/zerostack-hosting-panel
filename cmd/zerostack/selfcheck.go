package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// selfcheck is the pre-flight a new version runs before it is installed: it applies its own
// migrations to a copy of the database and reads the manifest and the published indexes. It
// never touches the live database or the content store.
func selfcheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("selfcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", os.Getenv("ZEROSTACK_DATA_DIR"), "data directory to check")
	dbCopy := fs.Bool("db-copy", false, "migrate and check a VACUUM INTO copy of the database")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dataDir == "" {
		fmt.Fprintln(stderr, "zerostack selfcheck: --data-dir is required")
		return 2
	}
	if !*dbCopy {
		fmt.Fprintln(stderr, "zerostack selfcheck: --db-copy is required so the live database is not migrated")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := runSelfCheck(ctx, *dataDir); err != nil {
		fmt.Fprintf(stderr, "zerostack selfcheck: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "selfcheck ok")
	return 0
}

func runSelfCheck(ctx context.Context, dataDir string) error {
	controlDir := filepath.Join(dataDir, "control")
	src := filepath.Join(controlDir, "zerostack.db")
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	tmp, err := os.MkdirTemp(controlDir, ".selfcheck-*")
	if err != nil {
		return fmt.Errorf("temporary copy: %w", err)
	}
	defer os.RemoveAll(tmp)
	copyPath := filepath.Join(tmp, "zerostack.db")
	if err := db.SnapshotFile(ctx, src, copyPath); err != nil {
		return fmt.Errorf("database copy: %w", err)
	}
	d, err := db.Open(ctx, copyPath)
	if err != nil {
		return fmt.Errorf("database migration: %w", err)
	}
	defer d.Close()
	if err := checkContent(ctx, filepath.Join(dataDir, "content")); err != nil {
		return err
	}
	return nil
}

func checkContent(ctx context.Context, contentDir string) error {
	path := filepath.Join(contentDir, manifest.FileName)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	m, err := manifest.Read(path)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	reader, err := content.OpenReader(contentDir)
	if err != nil {
		return fmt.Errorf("content store: %w", err)
	}
	defer reader.Close()
	// A site that was damaged before is not this version's fault; one that reads none of them is broken.
	readable, broken := 0, error(nil)
	for id, site := range m.Sites {
		if err := ctx.Err(); err != nil {
			return err
		}
		if site.Index <= 0 {
			continue
		}
		if _, err := reader.LoadIndex(id, site.Index); err != nil {
			broken = fmt.Errorf("site %s index %d: %w", id, site.Index, err)
			continue
		}
		readable++
	}
	if readable == 0 {
		return broken
	}
	return nil
}
