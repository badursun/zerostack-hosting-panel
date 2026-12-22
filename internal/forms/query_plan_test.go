package forms

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func formsExplain(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.R.Query("EXPLAIN QUERY PLAN "+query, args...)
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

// Queries over form_messages must get their order from an index. temp_store is memory, so a
// temporary sort over a big table would allocate proportionally to its rows in the container.
func TestQueryPlansDoNotUseTempSort(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "forms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cases := []struct {
		name  string
		query string
		args  []any
	}{
		{"list messages", `SELECT id, state, reason, page, size, received_at, attempts, next_at, sent_at, last_error
			FROM form_messages WHERE site_id = ? ORDER BY id DESC LIMIT ?`, []any{"s", 50}},
		{"list messages by state", `SELECT id, state, reason, page, size, received_at, attempts, next_at, sent_at, last_error
			FROM form_messages WHERE site_id = ? AND state = ? ORDER BY id DESC LIMIT ?`, []any{"s", "sent", 50}},
		{"prune sent ids", `SELECT id FROM form_messages WHERE site_id = ? AND state = 'sent'
			AND coalesce(sent_at, received_at) <= ?
			AND (size > 0 OR length(fields_enc) > 0 OR text_hash <> '' OR page <> '')
			ORDER BY id LIMIT ?`, []any{"s", int64(1), 500}},
		{"prune old ids", `SELECT id FROM form_messages WHERE site_id = ?
			AND state IN ('waiting', 'failed', 'quarantine') AND received_at <= ? LIMIT ?`, []any{"s", int64(1), 500}},
		{"due batch", `SELECT id, site_id, received_at, state, reason, page, fields_enc, size, ip_hash,
			attempts, next_at, sent_at, last_error, text_hash
			FROM form_messages INDEXED BY form_messages_site_state_received
			WHERE site_id = ? AND state = 'waiting' AND next_at <= ?
			ORDER BY received_at, id LIMIT 200`, []any{"s", int64(1)}},
		{"delete oldest for site", `DELETE FROM form_messages WHERE id =
			(SELECT id FROM form_messages WHERE state = ? AND site_id = ? ORDER BY received_at, id LIMIT 1)`,
			[]any{"quarantine", "s"}},
		{"delete oldest globally", `DELETE FROM form_messages WHERE id =
			(SELECT id FROM form_messages WHERE state = ? AND received_at < ? ORDER BY received_at, id LIMIT 1)`,
			[]any{"sent", int64(1)}},
		{"due sites", `SELECT site_id, received_at FROM form_messages
			WHERE state = 'waiting' AND next_at <= ?`, []any{int64(1)}},
		{"quarantine report", `SELECT site_id, received_at FROM form_messages
			WHERE state = 'quarantine' AND received_at >= ? ORDER BY received_at`, []any{int64(1)}},
		{"summary", `SELECT site_id,
			coalesce(sum(CASE WHEN state = 'failed' THEN 1 ELSE 0 END), 0),
			coalesce(sum(CASE WHEN state = 'waiting' THEN 1 ELSE 0 END), 0),
			coalesce(sum(CASE WHEN state = 'quarantine' THEN 1 ELSE 0 END), 0),
			coalesce(sum(CASE WHEN state = 'quarantine' AND received_at >= ? THEN 1 ELSE 0 END), 0)
			FROM form_messages GROUP BY site_id
			HAVING sum(CASE WHEN state = 'failed' THEN 1 ELSE 0 END) > 0
				OR sum(CASE WHEN state = 'quarantine' AND received_at >= ? THEN 1 ELSE 0 END) >= ?
			ORDER BY site_id`, []any{int64(1), int64(1), 20}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := formsExplain(t, s, tc.query, tc.args...)
			if strings.Contains(plan, "TEMP B-TREE") {
				t.Errorf("plan uses a temporary sort:\n%s", plan)
			}
		})
	}
}
