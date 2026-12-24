package audit

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

func testLog(t *testing.T) *Log {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d.W, d.R)
}

func rec(t *testing.T, l *Log, at time.Time, actor, ip, action, target, result string) int64 {
	t.Helper()
	if err := l.Record(context.Background(), Entry{At: at, Actor: actor, IP: ip, Action: action, Target: target, Result: result,
		Details: map[string]any{"path": "/index.html"}}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := l.r.QueryRow(`SELECT max(id) FROM audit_log`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestActionGroup(t *testing.T) {
	for in, want := range map[string]string{"auth.login": "auth", "site.create": "site", "backup.run": "backup", "plain": "plain", ".x": ".x", "mcp:read_file": "mcp", "mcp.token_created": "mcp"} {
		if got := ActionGroup(in); got != want {
			t.Errorf("ActionGroup(%q)=%q want %q", in, got, want)
		}
	}
}

func TestListPaginationAndFilters(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	t1 := time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 2, 20, 10, 0, 0, 0, time.UTC)
	ids := []int64{
		rec(t, l, t1, "admin", "203.0.113.5", "auth.login", "", OK),
		rec(t, l, t1.Add(time.Minute), "admin", "203.0.113.5", "site.create", "s_1", OK),
		rec(t, l, t2, "webhook", "198.51.100.7", "site.create", "s_2", Failed),
		rec(t, l, t2.Add(time.Minute), "admin", "198.51.100.7", "site.delete", "s_1", OK),
		rec(t, l, t2.Add(2*time.Minute), "admin", "203.0.113.5", "file.write", "s_1", Denied),
		rec(t, l, t2.Add(3*time.Minute), "anonymous", "203.0.113.9", "auth.login", "", Failed),
	}

	// Default newest first; cursor pagination walks every row once.
	var seen []int64
	cursor := int64(0)
	for pages := 0; pages < 10; pages++ {
		entries, next, err := l.List(ctx, Filter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			seen = append(seen, e.ID)
		}
		if next == nil {
			break
		}
		fmt.Sscanf(*next, "%d", &cursor)
	}
	if len(seen) != len(ids) {
		t.Fatalf("paged %d entries, want %d: %v", len(seen), len(ids), seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] >= seen[i-1] {
			t.Fatalf("not newest-first: %v", seen)
		}
	}

	check := func(name string, f Filter, want int) {
		t.Helper()
		got, _, err := l.List(ctx, f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != want {
			t.Fatalf("%s: got %d entries, want %d", name, len(got), want)
		}
	}
	check("exact action", Filter{Action: "site.create"}, 2)
	check("group", Filter{Group: "site"}, 3)
	check("result failed", Filter{Result: Failed}, 2)
	check("site", Filter{Site: "s_1"}, 3)
	check("date feb", Filter{FromMs: t2.UnixMilli(), ToMs: t2.Add(2 * time.Minute).UnixMilli()}, 2)
	check("from only", Filter{FromMs: t2.UnixMilli()}, 4)
	check("to only", Filter{ToMs: t1.Add(time.Minute).UnixMilli()}, 1)
	check("q actor", Filter{Query: "WEBHOOK"}, 1)
	check("q ip", Filter{Query: "198.51"}, 2)
	check("q no match", Filter{Query: "nobody"}, 0)
	check("combined", Filter{Group: "site", Site: "s_2", Result: Failed}, 1)
	check("combined none", Filter{Group: "site", Site: "s_2", Result: OK}, 0)
	check("limit cap", Filter{Limit: 500}, 6)
}

func TestListQueryEscapesLikeWildcards(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	rec(t, l, time.Now(), "a%b_user", "127.0.0.1", "auth.login", "", OK)
	rec(t, l, time.Now(), "plainuser", "127.0.0.1", "auth.login", "", OK)
	got, _, err := l.List(ctx, Filter{Query: "%"})
	if err != nil || len(got) != 1 || got[0].Actor != "a%b_user" {
		t.Fatalf("literal %% search: %+v %v", got, err)
	}
	got, _, err = l.List(ctx, Filter{Query: "_"})
	if err != nil || len(got) != 1 {
		t.Fatalf("literal _ search: %+v %v", got, err)
	}
}

func TestListQueryScanBudgetContinuesWithCursor(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	now := time.Now().UTC()
	var target int64
	for i := 0; i < 10; i++ {
		actor := fmt.Sprintf("user-%d", i)
		id := rec(t, l, now.Add(time.Duration(i)*time.Second), actor, "127.0.0.1", "auth.login", "", OK)
		if i == 2 {
			target = id // newer entries come first: insert order is id order, so id 3rd is 3rd newest
		}
	}
	// With a scan budget of 2 rows, the matching row is found after several pages.
	cursor := int64(0)
	found := false
	for pages := 0; pages < 10 && !found; pages++ {
		entries, next, err := l.List(ctx, Filter{Query: "user-2", SearchScan: 2, Limit: 5, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.ID == target {
				found = true
			}
		}
		if next == nil {
			break
		}
		if _, err := fmt.Sscanf(*next, "%d", &cursor); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("scan budget search never reached the matching row")
	}
}

func TestListLimitCapsAt100(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i := 0; i < 105; i++ {
		rec(t, l, now.Add(time.Duration(i)*time.Millisecond), "admin", "127.0.0.1", "auth.login", "", OK)
	}
	got, next, err := l.List(ctx, Filter{Limit: 500})
	if err != nil || len(got) != 100 || next == nil {
		t.Fatalf("limit cap: got=%d next=%v err=%v", len(got), next, err)
	}
}

func TestExpiredMonthsStreamCountAndChunkedDeletes(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	jan := time.Date(2020, 1, 15, 0, 0, 0, 0, time.UTC)
	feb := time.Date(2020, 2, 5, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		rec(t, l, jan.Add(time.Duration(i)*time.Hour), "a", "192.0.2.1", "auth.login", "", OK)
	}
	for i := 0; i < 3; i++ {
		rec(t, l, feb.Add(time.Duration(i)*time.Hour), "a", "192.0.2.1", "auth.login", "", OK)
	}
	recent := time.Now().UTC()
	rec(t, l, recent, "a", "192.0.2.1", "auth.login", "", OK)

	cutoff := time.Date(2020, 3, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	n, err := l.CountOlderThan(ctx, cutoff)
	if err != nil || n != 8 {
		t.Fatalf("count older = %d %v", n, err)
	}
	months, err := l.ExpiredMonths(ctx, cutoff)
	if err != nil || len(months) != 2 || months[0] != "2020-01" || months[1] != "2020-02" {
		t.Fatalf("months = %v %v", months, err)
	}
	var streamed []int64
	from := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	to := time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	if err := l.StreamRange(ctx, from, to, func(e Entry) error {
		streamed = append(streamed, e.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(streamed) != 5 {
		t.Fatalf("streamed %d jan entries", len(streamed))
	}
	for i := 1; i < len(streamed); i++ {
		if streamed[i] <= streamed[i-1] {
			t.Fatalf("not in id order: %v", streamed)
		}
	}
	// Chunked delete with a tiny batch size removes exactly the range.
	deleted, err := l.DeleteRange(ctx, from, to, 2)
	if err != nil || deleted != 5 {
		t.Fatalf("DeleteRange = %d %v", deleted, err)
	}
	left, _ := l.CountOlderThan(ctx, cutoff)
	if left != 3 {
		t.Fatalf("left after range delete = %d", left)
	}
	deleted, err = l.DeleteBefore(ctx, cutoff, 2)
	if err != nil || deleted != 3 {
		t.Fatalf("DeleteBefore = %d %v", deleted, err)
	}
	left, _ = l.CountOlderThan(ctx, cutoff)
	if left != 0 {
		t.Fatalf("left after delete before = %d", left)
	}
	var total int
	_ = l.r.QueryRow(`SELECT count(*) FROM audit_log`).Scan(&total)
	if total != 1 {
		t.Fatalf("recent row lost: %d", total)
	}
}

func explain(t *testing.T, l *Log, query string, args ...any) string {
	t.Helper()
	rows, err := l.r.Query(`EXPLAIN QUERY PLAN `+query, args...)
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
	return strings.Join(lines, "\n")
}

func TestQueryPlansUseIndexes(t *testing.T) {
	l := testLog(t)
	sel := `SELECT id, at, actor, ip, action, target, result, details FROM audit_log`
	cases := []struct {
		name  string
		query string
		args  []any
		want  string
	}{
		{"cursor only", sel + ` WHERE 1=1 AND id < ? ORDER BY id DESC LIMIT ?`, []any{1000, 50}, "INTEGER PRIMARY KEY"},
		{"result", sel + ` WHERE 1=1 AND result = ? AND id < ? ORDER BY id DESC LIMIT ?`, []any{"ok", 1000, 50}, "audit_log_result_id"},
		{"exact action", sel + ` WHERE 1=1 AND action = ? AND id < ? ORDER BY id DESC LIMIT ?`, []any{"site.create", 1000, 50}, "audit_log_action_id"},
		{"group", sel + ` WHERE 1=1 AND action_group = ? AND id < ? ORDER BY id DESC LIMIT ?`, []any{"site", 1000, 50}, "audit_log_group_id"},
		{"site", sel + ` WHERE 1=1 AND target = ? AND id < ? ORDER BY id DESC LIMIT ?`, []any{"s_1", 1000, 50}, "audit_log_target_id"},
		{"date range", sel + ` NOT INDEXED WHERE 1=1 AND at >= ? AND at < ? AND id < ? ORDER BY id DESC LIMIT ?`, []any{int64(1), int64(2), 1000, 50}, "INTEGER PRIMARY KEY"},
		{"date range with filter", sel + ` WHERE 1=1 AND action = ? AND at >= ? AND at < ? AND id < ? ORDER BY id DESC LIMIT ?`, []any{"site.create", int64(1), int64(2), 1000, 50}, "audit_log_action_id"},
		{"stream range", sel + ` WHERE at >= ? AND at < ? ORDER BY at ASC, id ASC`, []any{int64(1), int64(2)}, "audit_log_at_id"},
		{"expired months", `SELECT at FROM audit_log WHERE at < ? ORDER BY at`, []any{int64(2)}, "audit_log_at_id"},
		{"delete range", `SELECT id FROM audit_log WHERE at >= ? AND at < ? AND id <= ? ORDER BY at, id LIMIT ?`, []any{int64(1), int64(2), int64(100), 50}, "audit_log_at_id"},
		{"delete before", `SELECT id FROM audit_log WHERE at < ? ORDER BY id LIMIT ?`, []any{int64(2), 50}, "audit_log"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explain(t, l, tc.query, tc.args...)
			if !strings.Contains(plan, tc.want) {
				t.Errorf("plan does not use %q:\n%s", tc.want, plan)
			}
			if strings.Contains(plan, "TEMP B-TREE") {
				t.Errorf("plan uses a temporary sort:\n%s", plan)
			}
		})
	}
}

func TestStreamRangeFollowsTimeOrder(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	t1 := time.Date(2020, 1, 20, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2020, 1, 10, 10, 0, 0, 0, time.UTC)
	first := rec(t, l, t1, "admin", "192.0.2.1", "auth.login", "", OK)
	second := rec(t, l, t2, "admin", "192.0.2.1", "auth.login", "", OK)
	rec(t, l, time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "auth.login", "", OK)
	var streamed []int64
	err := l.StreamRange(ctx, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC).UnixMilli(), func(e Entry) error {
			streamed = append(streamed, e.ID)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(streamed) != 2 || streamed[0] != second || streamed[1] != first {
		t.Fatalf("streamed ids %v, want [%d %d] in time order", streamed, second, first)
	}
}

func TestAuditDateRangeListReadsWithoutTempSort(t *testing.T) {
	l := testLog(t)
	ctx := context.Background()
	base := time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		rec(t, l, base.Add(time.Duration(i)*time.Hour), "admin", "192.0.2.1", "auth.login", "", OK)
	}
	entries, _, err := l.List(ctx, Filter{FromMs: base.Add(time.Hour).UnixMilli(), ToMs: base.Add(4 * time.Hour).UnixMilli(), Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].ID <= entries[1].ID {
		t.Fatalf("date range page: %+v", entries)
	}
	cond, args, _ := where(Filter{FromMs: 1, ToMs: 2}, true)
	cond = strings.TrimPrefix(cond, " AND ")
	plan := explain(t, l, auditColumns+" FROM "+auditTable(Filter{FromMs: 1, ToMs: 2})+" WHERE 1=1 AND "+cond+" ORDER BY id DESC LIMIT ?", append(args, 50)...)
	if strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("date range list built a temp sort:\n%s", plan)
	}
}
