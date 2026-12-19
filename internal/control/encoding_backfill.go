package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// JobEncodingBackfill gives existing sites the right Content-Type and charset once after an
// update; a marker in settings keeps it from running again.
const (
	JobEncodingBackfill      = "encoding.backfill"
	encodingBackfillSetting  = "encoding_backfill"
	encodingBackfillFinished = "done"
)

func (s *Server) encodingBackfillDone(ctx context.Context) (bool, error) {
	var v string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, encodingBackfillSetting).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == encodingBackfillFinished, err
}

func (s *Server) encodingBackfillJob(ctx context.Context, _ json.RawMessage) error {
	done, err := s.encodingBackfillDone(ctx)
	if err != nil || done {
		return err
	}
	updated, err := s.pub.MigrateEncodings(ctx)
	if err != nil {
		return err
	}
	if updated > 0 {
		s.log.Info("text encodings updated for existing sites", "sites", updated)
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		encodingBackfillSetting, encodingBackfillFinished, time.Now().UnixMilli())
	return err
}
