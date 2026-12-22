package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// RecordUpdateRollback records an administrator's manual rollback in an existing database
// without applying migrations: a pre-update snapshot still holds the update job as running,
// which a control start would otherwise mark as an interrupted (failed) update. It finishes
// any such job so the panel does not report a failure, and writes an audit entry naming the
// version that was rolled back and the version restored. A real failed trial is not changed
// here; it was already recorded as failed by the launcher and remains blocked.
func RecordUpdateRollback(ctx context.Context, path, fromVersion, toVersion string, restoredDatabase bool) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	s, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=rw&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetMaxOpenConns(1)
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state = 'done', lease_until = NULL, last_error = '', finished_at = ?
		WHERE kind = 'update' AND state IN ('queued', 'running')`, now); err != nil {
		return fmt.Errorf("finish update job: %w", err)
	}
	details, err := json.Marshal(map[string]any{
		"from": fromVersion, "to": toVersion, "database_restored": restoredDatabase,
	})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_log (at, actor, ip, action, action_group, target, result, details)
		VALUES (?, 'cli', '', 'update.rollback', 'update', '', 'ok', ?)`, now, string(details)); err != nil {
		return fmt.Errorf("audit update rollback: %w", err)
	}
	return tx.Commit()
}
