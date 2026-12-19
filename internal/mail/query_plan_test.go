package mail

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

func mailExplain(t *testing.T, d *db.DB, query string, args ...any) string {
	t.Helper()
	rows, err := d.R.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func TestMailQueryPlansDoNotUseTempSort(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cases := []struct {
		name  string
		query string
		args  []any
	}{
		{"latest finished message", `SELECT state FROM mail_messages INDEXED BY mail_messages_updated
			WHERE state IN ('sent', 'failed', 'uncertain') ORDER BY updated_at DESC, id DESC LIMIT 1`, nil},
		{"event messages", `SELECT id, recipient, subject, state, last_error, created_at, updated_at
			FROM mail_messages WHERE event_id = ? ORDER BY id`, []any{int64(1)}},
		{"queued messages", `SELECT id FROM mail_messages WHERE state = ? ORDER BY id`, []any{"queued"}},
		{"sending messages", `SELECT id FROM mail_messages WHERE state = ? ORDER BY id`, []any{"sending"}},
		{"log by site", `SELECT a.id FROM mail_attempts a NOT INDEXED
			JOIN mail_messages m ON m.id = a.message_id
			JOIN notification_events e ON e.id = m.event_id
			LEFT JOIN sites s ON s.id = e.site_id
			WHERE a.id < ? AND e.site_id = ? ORDER BY a.id DESC LIMIT ?`, []any{int64(1000), "s_1", 50}},
		{"log by date", `SELECT a.id FROM mail_attempts a NOT INDEXED
			JOIN mail_messages m ON m.id = a.message_id
			JOIN notification_events e ON e.id = m.event_id
			LEFT JOIN sites s ON s.id = e.site_id
			WHERE a.id < ? AND a.started_at >= ? AND a.started_at < ? ORDER BY a.id DESC LIMIT ?`,
			[]any{int64(1000), int64(1), int64(2), 50}},
		{"planner sites", `SELECT s.id, s.name, s.expires_on, s.owner_email, s.owner_notice,
			coalesce((SELECT d.domain FROM site_domains d WHERE d.site_id = s.id
				ORDER BY d.is_primary DESC, d.domain LIMIT 1), '')
			FROM sites s WHERE s.deleted_at IS NULL ORDER BY s.created_at, s.id`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := mailExplain(t, d, tc.query, tc.args...)
			if strings.Contains(plan, "TEMP B-TREE") {
				t.Errorf("plan uses a temporary sort:\n%s", plan)
			}
		})
	}
}
