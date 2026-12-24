// Package audit records administrative actions. Details never contain secrets or file contents.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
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

// ActionGroup returns the group of an action code: the part before the first dot or colon
// ("site.create" -> "site", the MCP tool call "mcp:read_file" -> "mcp"), or the whole code when
// there is neither.
func ActionGroup(action string) string {
	if i := strings.IndexAny(action, ".:"); i > 0 {
		return action[:i]
	}
	return action
}

// Log writes and reads audit records.
type Log struct{ w, r *sql.DB }

func New(w, r *sql.DB) *Log { return &Log{w: w, r: r} }

// Record stores an entry. Failures to audit are returned so callers can log them; they never
// silently pass.
func (l *Log) Record(ctx context.Context, e Entry) error {
	_, err := l.RecordID(ctx, e)
	return err
}

// RecordID is Record and returns the stored row id, for callers that may aggregate later
// events into the same record.
func (l *Log) RecordID(ctx context.Context, e Entry) (int64, error) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	d, err := json.Marshal(e.Details)
	if err != nil {
		return 0, err
	}
	res, err := l.w.ExecContext(context.WithoutCancel(ctx), `INSERT INTO audit_log (at, actor, ip, action, action_group, target, result, details)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.At.UnixMilli(), e.Actor, e.IP, e.Action, ActionGroup(e.Action), e.Target, e.Result, string(d))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateAggregated updates the time, result and details of an existing record without
// changing its actor, address or action. It is used for rate-limited denial records whose
// repeated events are counted in one row.
func (l *Log) UpdateAggregated(ctx context.Context, id int64, at time.Time, result string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	d, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = l.w.ExecContext(context.WithoutCancel(ctx), `UPDATE audit_log SET at = ?, result = ?, details = ? WHERE id = ?`,
		at.UnixMilli(), result, string(d), id)
	return err
}

// Filter selects audit log rows for List. Zero values mean "no filter"; Cursor is the
// exclusive upper bound on id (newest first). Action matches an exact code; Group matches
// the prefix before the first dot. Query searches actor and ip (case-insensitive substring).
type Filter struct {
	Cursor     int64
	Limit      int
	FromMs     int64
	ToMs       int64
	Action     string
	Group      string
	Result     string
	Site       string
	Query      string
	SearchScan int // max rows scanned for Query (0 = default)
}

const (
	defaultLimit    = 50
	maxLimit        = 100
	defaultScan     = 5000
	searchBatchSize = 1000
)

// where builds the SQL predicate and arguments shared by List and its search loop.
func where(f Filter, includeQuery bool) (string, []any, bool) {
	var parts []string
	var args []any
	if f.FromMs > 0 {
		parts = append(parts, "at >= ?")
		args = append(args, f.FromMs)
	}
	if f.ToMs > 0 {
		parts = append(parts, "at < ?")
		args = append(args, f.ToMs)
	}
	if f.Action != "" {
		parts = append(parts, "action = ?")
		args = append(args, f.Action)
	}
	if f.Group != "" {
		parts = append(parts, "action_group = ?")
		args = append(args, f.Group)
	}
	if f.Result != "" {
		parts = append(parts, "result = ?")
		args = append(args, f.Result)
	}
	if f.Site != "" {
		parts = append(parts, "target = ?")
		args = append(args, f.Site)
	}
	if includeQuery && f.Query != "" {
		parts = append(parts, `(actor LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\')`)
		like := "%" + escapeLike(f.Query) + "%"
		args = append(args, like, like)
	}
	if len(parts) == 0 {
		return "", args, false
	}
	return " AND " + strings.Join(parts, " AND "), args, true
}

const (
	auditColumns = `SELECT id, at, actor, ip, action, target, result, details`
	selectAudit  = auditColumns + ` FROM audit_log`
)

// auditTable picks the table access for a list query. A date range without an equality filter
// would make SQLite read audit_log_at_id and sort the whole range by id; temp_store is
// memory, so a big range could exhaust the container. Walking the primary key backwards
// keeps the same id order and applies the date filter while reading.
func auditTable(f Filter) string {
	if f.FromMs > 0 && f.ToMs > 0 && f.Action == "" && f.Group == "" && f.Result == "" && f.Site == "" {
		return "audit_log NOT INDEXED"
	}
	return "audit_log"
}

func scanEntry(rows *sql.Rows) (Entry, error) {
	var e Entry
	var at int64
	var details string
	err := rows.Scan(&e.ID, &at, &e.Actor, &e.IP, &e.Action, &e.Target, &e.Result, &details)
	if err != nil {
		return e, err
	}
	e.At = time.UnixMilli(at).UTC()
	_ = json.Unmarshal([]byte(details), &e.Details)
	return e, nil
}

// List returns one page of entries, newest first, with an exclusive id cursor. The second
// result is the next cursor ("<id>") or nil when there are no more rows. No total count is
// computed.
func (l *Log) List(ctx context.Context, f Filter) ([]Entry, *string, error) {
	if f.Limit < 0 {
		f.Limit = 0
	}
	if f.Limit == 0 {
		f.Limit = defaultLimit
	}
	if f.Limit > maxLimit {
		f.Limit = maxLimit
	}
	out := []Entry{}
	if f.Query != "" {
		return l.listSearch(ctx, f, out)
	}
	cond, args, _ := where(f, true)
	q := auditColumns + " FROM " + auditTable(f)
	q += " WHERE 1 = 1" + cond
	if f.Cursor > 0 {
		q += " AND id < ?"
		args = append(args, f.Cursor)
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, f.Limit+1)
	rows, err := l.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	entries, next := split(out, f.Limit)
	return entries, next, nil
}

// listSearch bounds how many rows a substring search may inspect per request. It walks the
// id index in batches, applies the substring test in Go, and returns the id of the last
// scanned row as the next cursor when the scan budget ran out before the end.
func (l *Log) listSearch(ctx context.Context, f Filter, out []Entry) ([]Entry, *string, error) {
	scanLimit := f.SearchScan
	if scanLimit <= 0 {
		scanLimit = defaultScan
	}
	needle := strings.ToLower(f.Query)
	cur := f.Cursor
	scanned := 0
	exhausted := false
	cursorAfterScan := int64(0)
	for scanned < scanLimit && len(out) < f.Limit+1 {
		batch := searchBatchSize
		if left := scanLimit - scanned; left < batch {
			batch = left
		}
		cond, args, _ := where(f, false)
		q := auditColumns + " FROM " + auditTable(f)
		q += " WHERE 1 = 1" + cond
		if cur > 0 {
			q += " AND id < ?"
			args = append(args, cur)
		}
		q += " ORDER BY id DESC LIMIT ?"
		args = append(args, batch)
		rows, err := l.r.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, nil, err
		}
		n := 0
		for rows.Next() {
			e, err := scanEntry(rows)
			if err != nil {
				rows.Close()
				return nil, nil, err
			}
			n++
			scanned++
			cur = e.ID
			if strings.Contains(strings.ToLower(e.Actor), needle) || strings.Contains(strings.ToLower(e.IP), needle) {
				out = append(out, e)
				if len(out) == f.Limit+1 {
					break
				}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, nil, err
		}
		rows.Close()
		if n < batch {
			exhausted = true
			break
		}
		cursorAfterScan = cur
	}
	if len(out) > f.Limit {
		page, cursor := split(out, f.Limit)
		return page, cursor, nil
	}
	// Fewer than limit matches: either the scan reached the end, or the budget ran out and
	// the caller can continue from the last scanned id.
	if exhausted || cursorAfterScan == 0 || scanned < scanLimit {
		return out, nil, nil
	}
	next := formatCursor(cursorAfterScan)
	return out, next, nil
}

func split(out []Entry, limit int) ([]Entry, *string) {
	if len(out) <= limit {
		return out, nil
	}
	trimmed := out[:limit]
	next := formatCursor(trimmed[len(trimmed)-1].ID)
	return trimmed, next
}

func formatCursor(id int64) *string {
	s := strconv.FormatInt(id, 10)
	return &s
}

// CountOlderThan returns how many entries are older than cutoff (Unix milliseconds).
func (l *Log) CountOlderThan(ctx context.Context, cutoffMs int64) (int64, error) {
	var n int64
	err := l.r.QueryRowContext(ctx, `SELECT count(*) FROM audit_log WHERE at < ?`, cutoffMs).Scan(&n)
	return n, err
}

// ExpiredMonths lists the distinct UTC months ("YYYY-MM") that have entries older than cutoff.
// It walks the at index in order and collapses months in Go; DISTINCT would build a temp B-tree.
func (l *Log) ExpiredMonths(ctx context.Context, cutoffMs int64) ([]string, error) {
	rows, err := l.r.QueryContext(ctx, `SELECT at FROM audit_log WHERE at < ? ORDER BY at`, cutoffMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	last := ""
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		m := time.UnixMilli(at).UTC().Format("2006-01")
		if m != last {
			out = append(out, m)
			last = m
		}
	}
	return out, rows.Err()
}

// StreamRange calls fn for every entry with fromMs <= at < toMs in time order (at, then id).
// It is used to build an archive before deleting the same range. Ordering by (at, id) is
// satisfied by audit_log_at_id without a temporary sort; the indexes are checked in tests.
func (l *Log) StreamRange(ctx context.Context, fromMs, toMs int64, fn func(Entry) error) error {
	rows, err := l.r.QueryContext(ctx, selectAudit+` WHERE at >= ? AND at < ? ORDER BY at ASC, id ASC`, fromMs, toMs)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return err
		}
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// DeleteRange deletes entries with fromMs <= at < toMs in small statements so the single
// writer connection is released between batches and other writers are not stalled.
func (l *Log) DeleteRange(ctx context.Context, fromMs, toMs int64, batch int) (int64, error) {
	return l.DeleteRangeUpTo(ctx, fromMs, toMs, 1<<62, batch)
}

// DeleteRangeUpTo deletes entries with fromMs <= at < toMs and id <= maxID in small
// statements. Archives pass the highest id they streamed so a row inserted with an old
// timestamp after the archive was built is never deleted unarchived.
func (l *Log) DeleteRangeUpTo(ctx context.Context, fromMs, toMs, maxID int64, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	var total int64
	for {
		res, err := l.w.ExecContext(ctx, `DELETE FROM audit_log WHERE id IN
			(SELECT id FROM audit_log WHERE at >= ? AND at < ? AND id <= ? ORDER BY at, id LIMIT ?)`,
			fromMs, toMs, maxID, batch)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < int64(batch) {
			return total, nil
		}
	}
}

// DeleteBefore deletes entries older than cutoff in batches (used when no backup storage is
// configured and the administrator chose to delete without an archive).
func (l *Log) DeleteBefore(ctx context.Context, cutoffMs int64, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	var total int64
	for {
		res, err := l.w.ExecContext(ctx, `DELETE FROM audit_log WHERE id IN
			(SELECT id FROM audit_log WHERE at < ? ORDER BY id LIMIT ?)`, cutoffMs, batch)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < int64(batch) {
			return total, nil
		}
	}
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
