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

// ReadSetting reads one key from the settings table without opening the database through Open,
// so no migration runs and any newer schema is fine (used by the rollback command while the
// panel is down). A missing database, table or key is reported as not found.
func ReadSetting(ctx context.Context, path, key string) (string, bool, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	s, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return "", false, err
	}
	defer s.Close()
	s.SetMaxOpenConns(1)
	var v string
	err = s.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read setting %s: %w", key, err)
	}
	return v, true, nil
}

// ReadSettingWithTime reads one key and its updated_at timestamp without opening the database
// through Open, so no migration runs. A missing database, table or key is reported as not found.
func ReadSettingWithTime(ctx context.Context, path, key string) (string, int64, bool, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", 0, false, nil
	}
	s, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return "", 0, false, err
	}
	defer s.Close()
	s.SetMaxOpenConns(1)
	var v string
	var updatedAt int64
	err = s.QueryRowContext(ctx, `SELECT value, updated_at FROM settings WHERE key = ?`, key).Scan(&v, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, fmt.Errorf("read setting %s: %w", key, err)
	}
	return v, updatedAt, true, nil
}

// DeleteSetting removes one key from the settings table without opening the database through
// Open, so it works with any schema version.
func DeleteSetting(ctx context.Context, path, key string) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	s, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetMaxOpenConns(1)
	if _, err := s.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete setting %s: %w", key, err)
	}
	return nil
}
