// Package audit records administrative actions. Details never contain secrets or file contents.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Results.
const (
	OK     = "ok"
	Failed = "failed"
	Denied = "denied"
)

// Entry is one audit record.
type Entry struct {
	ID      int64          `json:"id"`
	At      time.Time      `json:"at"`
	Actor   string         `json:"actor"`
	IP      string         `json:"ip"`
	Action  string         `json:"action"`
	Target  string         `json:"target"`
	Result  string         `json:"result"`
	Details map[string]any `json:"details"`
}

// Log writes and reads audit records.
type Log struct{ w, r *sql.DB }

func New(w, r *sql.DB) *Log { return &Log{w: w, r: r} }

// Record stores an entry. Failures to audit are returned so callers can log them; they never
// silently pass.
func (l *Log) Record(ctx context.Context, e Entry) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	d, err := json.Marshal(e.Details)
	if err != nil {
		return err
	}
	_, err = l.w.ExecContext(context.WithoutCancel(ctx), `INSERT INTO audit_log (at, actor, ip, action, target, result, details) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.At.UnixMilli(), e.Actor, e.IP, e.Action, e.Target, e.Result, string(d))
	return err
}

// List returns up to limit entries older than beforeID (0 = newest), newest first,
// optionally filtered by action prefix.
func (l *Log) List(ctx context.Context, beforeID int64, limit int, actionPrefix string) ([]Entry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if beforeID <= 0 {
		beforeID = 1<<62 - 1
	}
	rows, err := l.r.QueryContext(ctx, `SELECT id, at, actor, ip, action, target, result, details FROM audit_log
		WHERE id < ? AND action LIKE ? ESCAPE '\' ORDER BY id DESC LIMIT ?`, beforeID, escapeLike(actionPrefix)+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at int64
		var details string
		if err := rows.Scan(&e.ID, &at, &e.Actor, &e.IP, &e.Action, &e.Target, &e.Result, &details); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at).UTC()
		_ = json.Unmarshal([]byte(details), &e.Details)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Prune deletes entries older than the retention period and returns how many were removed.
func (l *Log) Prune(ctx context.Context, retention time.Duration) (int64, error) {
	res, err := l.w.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, time.Now().Add(-retention).UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func escapeLike(s string) string {
	r := make([]rune, 0, len(s))
	for _, c := range s {
		if c == '%' || c == '_' || c == '\\' {
			r = append(r, '\\')
		}
		r = append(r, c)
	}
	return string(r)
}
