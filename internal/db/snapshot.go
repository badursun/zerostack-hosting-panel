package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// SnapshotFile writes a consistent copy of the SQLite database at src to dst (VACUUM INTO)
// without opening the source through Open, so no migration runs on it. It is used by the
// self-check of a new version and by tests; control takes its own snapshots through Snapshot.
func SnapshotFile(ctx context.Context, src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("snapshot target %s already exists", dst)
	}
	s, err := sql.Open("sqlite", "file:"+filepath.ToSlash(src)+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetMaxOpenConns(1)
	if err := s.PingContext(ctx); err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	if _, err := s.ExecContext(ctx, `VACUUM INTO ?`, dst); err != nil {
		return err
	}
	return os.Chmod(dst, 0o600)
}

// SchemaVersionOf returns the newest applied migration of the database at path, or 0 when the
// file does not exist. It opens the database read-only, so it works with any binary version.
func SchemaVersionOf(ctx context.Context, path string) (int, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	s, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return 0, err
	}
	defer s.Close()
	s.SetMaxOpenConns(1)
	var v sql.NullInt64
	if err := s.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&v); err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}
