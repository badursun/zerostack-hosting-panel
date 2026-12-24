package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	originserver "github.com/badursun/zerostack-hosting-panel/internal/origin"
)

func TestTrafficIsAddedOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, now := context.Background(), time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	answer := func(run string, n int64) originserver.Traffic {
		return originserver.Traffic{Run: run, Sites: map[string]originserver.SiteTraffic{"s_a": {Requests: n, Bytes: 10 * n, S2xx: n}}}
	}
	for _, step := range []struct {
		run       string
		n, wanted int64
	}{{"one", 5, 5}, {"one", 5, 5}, {"one", 8, 8}, {"two", 3, 11}, {"two", 4, 12}} {
		if err := e.s.addTraffic(ctx, now, answer(step.run, step.n)); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"traffic_hours", "traffic_days"} {
			var n, bytes int64
			if err := e.s.db.R.QueryRow(`SELECT sum(requests), sum(bytes) FROM `+table).Scan(&n, &bytes); err != nil {
				t.Fatal(err)
			}
			if n != step.wanted || bytes != 10*step.wanted {
				t.Errorf("%s after %+v: %d requests, %d bytes", table, step, n, bytes)
			}
		}
	}
}

func TestHostLoad(t *testing.T) {
	t.Parallel()
	a, ok := parseCPU("cpu  100 0 100 700 100 0 0 0 50 0\ncpu0 1 1 1 1 1 1\n")
	b, ok2 := parseCPU("cpu  150 0 150 750 150 0 0 0 90 0\n")
	if !ok || !ok2 || b.percentSince(a) != 50 || a.percentSince(cpuTimes{}) != -1 {
		t.Errorf("%+v %+v %v", a, b, b.percentSince(a))
	}
	// Two readings a moment apart, as when the panel starts, hold a tick or two and say nothing.
	busy := cpuTimes{idle: a.idle, total: a.total + 2}
	if got := busy.percentSince(a); got != -1 {
		t.Errorf("a share of %v from two ticks", got)
	}
	if got := (cpuTimes{idle: a.idle, total: a.total + minCPUTicks}).percentSince(a); got != 100 {
		t.Errorf("one second of work gives %v", got)
	}
	if used, total := parseMem("MemTotal: 1000 kB\nMemFree: 1 kB\nMemAvailable: 400 kB\n"); used != 600<<10 || total != 1000<<10 {
		t.Errorf("%d of %d", used, total)
	}
	if _, ok := parseCPU("intr 1 2 3"); ok {
		t.Error("no processor line")
	}
	if l, _ := readHostLoad(t.TempDir(), cpuTimes{}); l.DiskTotal <= 0 || l.DiskUsed <= 0 || l.DiskUsed > l.DiskTotal {
		t.Errorf("%+v", l)
	}
}

// seedDashboard fills in n sites with 7 days of hours and 400 of days ending at now.
// The dates are derived from now, never from the database clock, so the test also covers
// hour and day boundaries and daylight-saving changes.
func seedDashboard(tb testing.TB, s *Server, n int, now time.Time) {
	tb.Helper()
	loc := time.UTC
	if s.cfg != nil && s.cfg.Location != nil {
		loc = s.cfg.Location
	}
	today := now.In(loc).Format("2006-01-02")
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{fmt.Sprintf(`WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM i WHERE n < %d)
			INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, created_at, updated_at)
			SELECT printf('s_%%020x', n), 'Site ' || n, CASE WHEN n %% 10 = 0 THEN 'suspended' ELSE 'active' END, '2026-01-01',
				date(?, printf('%%+d days', n - 5)), 1, 1, 1 FROM i`, n), []any{today}},
		{`INSERT INTO site_domains (domain, site_id, is_primary) SELECT id || '.example.com', id, 1 FROM sites`, nil},
		{fmt.Sprintf(`WITH RECURSIVE h(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM h WHERE n < 167)
			INSERT INTO traffic_hours SELECT %d - h.n, id, 10, 1000, 8, 1, 1, 0 FROM h, sites`, now.Unix()/3600), nil},
		{`WITH RECURSIVE d(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM d WHERE n < 399)
			INSERT INTO traffic_days SELECT date(?, printf('-%d days', d.n)), id, 240, 24000, 200, 20, 15, 5 FROM d, sites`, []any{today}},
		{fmt.Sprintf(`WITH RECURSIVE l(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM l WHERE n < 287)
			INSERT INTO server_load SELECT %d - l.n * 300000, 12.5, 1, 2, 3, 4 FROM l`, now.UnixMilli()), nil},
		{`INSERT INTO backup_runs (trigger, state, started_at, finished_at) VALUES ('schedule', 'failed', 1, 2)`, nil},
	} {
		if _, err := s.db.W.Exec(q.sql, q.args...); err != nil {
			tb.Fatalf("%v: %s", err, q.sql)
		}
	}
}

func TestDashboard(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		loc  *time.Location
		now  time.Time
	}{
		{"hour end 17:59:59", time.UTC, time.Date(2026, 12, 31, 17, 59, 59, 0, time.UTC)},
		{"day end 23:59:59", time.UTC, time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)},
		{"Berlin spring forward", berlin, time.Date(2026, 3, 29, 0, 59, 59, 0, time.UTC).In(berlin)},
		{"Berlin fall back", berlin, time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC).In(berlin)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testDashboardAt(t, tc.loc, tc.now)
		})
	}
}

func testDashboardAt(t *testing.T, loc *time.Location, now time.Time) {
	t.Helper()
	e := newEnvWith(t, func(c *config.Config) { c.Location = loc })
	e.s.now = func() time.Time { return now }
	cookie, _ := e.login()
	seedDashboard(t, e.s, 200, now)
	started := time.Now()
	rec := e.do(req{method: "GET", path: "/api/dashboard", cookie: cookie})
	t.Logf("200 sites: %v, %d bytes", time.Since(started), rec.Body.Len())
	var out struct {
		Sites, Renewals map[string]int
		Ending          []endingSite
		Events          []dashboardEvent
		Traffic         map[string]trafficView
		Server          struct{ Points []loadPoint }
		Heat            [][]int64
		Connections     []connection
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if out.Sites["total"] != 200 || out.Sites["suspended"] != 20 || out.Renewals["expired"] == 0 {
		t.Errorf("sites %v, renewals %v", out.Sites, out.Renewals)
	}
	if len(out.Ending) != 5 || out.Ending[0].DaysLeft > out.Ending[4].DaysLeft || out.Ending[0].Domain == "" {
		t.Errorf("ending %+v", out.Ending)
	}
	for period, want := range map[string]struct {
		points   int
		requests int64
	}{"day": {24, 24 * 200 * 10}, "week": {7, 7 * 200 * 240}, "month": {30, 30 * 200 * 240}} {
		v := out.Traffic[period]
		if len(v.Points) != want.points || v.Requests != want.requests || len(v.Busiest) != 5 || v.Busiest[0].Name == "" {
			t.Errorf("%s: %d points, %d requests, busiest %+v", period, len(v.Points), v.Requests, v.Busiest)
		}
	}
	if len(out.Events) != 1 || out.Events[0].Kind != "backup_failed" || len(out.Server.Points) == 0 {
		t.Errorf("events %+v, load %d", out.Events, len(out.Server.Points))
	}
	var hours int64
	for _, day := range out.Heat {
		if len(day) != 24 {
			t.Fatalf("a day of %d hours", len(day))
		}
		for _, n := range day {
			hours += max(n, 0)
		}
	}
	// 168 hours are stored; those before midnight seven days ago are not shown.
	if len(out.Heat) != 7 || hours < 6*24*2000 || hours > 168*2000 || out.Heat[6][0] < 2000 {
		t.Errorf("heat %v", out.Heat)
	}
	if b := out.Traffic["week"].Busiest[0]; len(b.Days) != 7 || b.Days[6] != 240 {
		t.Errorf("days of the busiest site %+v", b)
	}
	if fmt.Sprint(out.Connections) != "[{cloudflare off} {backups off} {mail off}]" {
		t.Errorf("connections %v", out.Connections)
	}
	// A failed update is shown until one works; a wrong password is none.
	for _, step := range []struct {
		result, details string
		events          int
	}{{"failed", `{"reason":"invalid_password"}`, 1}, {"failed", `{"error":"update.download"}`, 2}, {"ok", `{}`, 1}} {
		if _, err := e.s.db.W.Exec(`INSERT INTO audit_log (at, actor, ip, action, result, details) VALUES (?, 'admin', '', 'update.apply', ?, ?)`,
			now.UnixMilli(), step.result, step.details); err != nil {
			t.Fatal(err)
		}
		if events, err := e.s.dashboardEvents(context.Background(), now, map[string]string{}); err != nil || len(events) != step.events {
			t.Errorf("after %+v: %+v %v", step, events, err)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), make([]byte, 1234), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := dirBytes(context.Background(), dir); err != nil || n != 1234 {
		t.Errorf("size %d %v", n, err)
	}
	if rec := e.do(req{method: "GET", path: "/api/dashboard"}); rec.Code != 401 {
		t.Errorf("without signing in: %d", rec.Code)
	}
}

// The numbers of a real Linux machine; elsewhere only the disk can be read.
func TestHostLoadOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	first, ticks := readHostLoad(t.TempDir(), cpuTimes{})
	if first.MemTotal < 64<<20 || first.MemUsed <= 0 || first.MemUsed >= first.MemTotal || ticks.total == 0 {
		t.Fatalf("%+v, ticks %+v", first, ticks)
	}
	// Work until the machine has counted some ticks, so that there is something to compare.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		l, now := readHostLoad(t.TempDir(), ticks)
		if now.total-ticks.total < minCPUTicks {
			continue
		}
		if l.CPU <= 0 || l.CPU > 100 {
			t.Fatalf("processor %v%% from %+v to %+v", l.CPU, ticks, now)
		}
		t.Logf("processor %.1f%%, memory %d of %d MB, disk %d of %d GB", l.CPU, l.MemUsed>>20, l.MemTotal>>20, l.DiskUsed>>30, l.DiskTotal>>30)
		return
	}
	t.Fatal("the processor time did not move")
}

// A running backup holds the single writer connection for VACUUM INTO. Read-only GET
// endpoints must answer from the reader pool while it is busy.
func TestDashboardQueryPlansDoNotUseTempSort(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	explain := func(query string, args ...any) string {
		t.Helper()
		rows, err := e.s.db.R.Query("EXPLAIN QUERY PLAN "+query, args...)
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
		return fmt.Sprint(lines)
	}
	for name, q := range map[string]struct {
		query string
		args  []any
	}{
		"traffic hours": {"SELECT CAST(hour AS TEXT), sum(requests), sum(bytes), sum(s4xx + s5xx), sum(s5xx) FROM traffic_hours WHERE hour >= ? GROUP BY hour, site_id", []any{int64(0)}},
		"traffic days":  {"SELECT CAST(day AS TEXT), sum(requests), sum(bytes), sum(s4xx + s5xx), sum(s5xx) FROM traffic_days WHERE day >= ? GROUP BY day, site_id", []any{""}},
		"traffic heat":  {"SELECT hour, sum(requests) FROM traffic_hours WHERE hour >= ? GROUP BY hour", []any{int64(0)}},
		"busiest days":  {"SELECT day, requests FROM traffic_days WHERE site_id = ? AND day >= ?", []any{"s_1", "2026-01-01"}},
		"update event":  {"SELECT result, at FROM audit_log INDEXED BY audit_log_at_id WHERE at >= ? AND action = 'update.apply' AND details NOT LIKE '%\"invalid_password\"%' ORDER BY at DESC, id DESC LIMIT 1", []any{int64(0)}},
	} {
		plan := explain(q.query, q.args...)
		if strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("%s uses a temporary sort: %s", name, plan)
		}
	}
}

func TestDashboardAndListsDoNotWaitForWriter(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	e.s.now = func() time.Time { return now }
	cookie, _ := e.login()
	seedDashboard(t, e.s, 5, now)
	ctx := context.Background()
	conn, err := e.s.db.W.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, path := range []string{"/api/dashboard", "/api/sites", "/api/backups", "/api/git/accounts"} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- e.do(req{method: "GET", path: path, cookie: cookie}) }()
		select {
		case rec := <-done:
			if rec.Code != 200 {
				t.Errorf("GET %s: %d %s", path, rec.Code, rec.Body.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("GET %s waited for the writer connection", path)
		}
	}
}

func TestTrafficHeatZonesAndDST(t *testing.T) {
	t.Parallel()
	insert := func(t *testing.T, e *env, at time.Time, n int64) {
		t.Helper()
		if _, err := e.s.db.W.Exec(`INSERT INTO traffic_hours VALUES (?, 's_a', ?, 0, 0, 0, 0, 0)`, at.Unix()/3600, n); err != nil {
			t.Fatal(err)
		}
	}
	load := func(t *testing.T, name string) *time.Location {
		t.Helper()
		zone, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return zone
	}
	t.Run("Asia/Kolkata first half hour stays in first day", func(t *testing.T) {
		e := newEnv(t)
		zone := load(t, "Asia/Kolkata")
		e.s.cfg.Location = zone
		now := time.Date(2026, 3, 10, 12, 0, 0, 0, zone)
		firstDay := time.Date(2026, 3, 4, 0, 0, 0, 0, zone)
		insert(t, e, firstDay, 11)
		insert(t, e, firstDay.Add(time.Hour), 12)
		insert(t, e, time.Date(2026, 3, 9, 23, 0, 0, 0, zone), 14)
		insert(t, e, time.Date(2026, 3, 10, 0, 0, 0, 0, zone), 13)
		heat, err := e.s.trafficHeat(context.Background(), now)
		if err != nil {
			t.Fatal(err)
		}
		if heat[0][0] != 11 || heat[0][1] != 12 || heat[5][23] != 14 || heat[6][0] != 13 {
			t.Errorf("Kolkata heat %v", heat)
		}
	})
	t.Run("Europe/Istanbul whole-hour zone", func(t *testing.T) {
		e := newEnv(t)
		zone := load(t, "Europe/Istanbul")
		e.s.cfg.Location = zone
		now := time.Date(2026, 3, 10, 12, 0, 0, 0, zone)
		firstDay := time.Date(2026, 3, 4, 0, 0, 0, 0, zone)
		insert(t, e, firstDay, 21)
		insert(t, e, time.Date(2026, 3, 10, 0, 0, 0, 0, zone), 22)
		heat, err := e.s.trafficHeat(context.Background(), now)
		if err != nil {
			t.Fatal(err)
		}
		if heat[0][0] != 21 || heat[6][0] != 22 {
			t.Errorf("Istanbul heat %v", heat)
		}
	})
	t.Run("Europe/Berlin fall back adds the repeated hour", func(t *testing.T) {
		e := newEnv(t)
		zone := load(t, "Europe/Berlin")
		e.s.cfg.Location = zone
		now := time.Date(2026, 10, 25, 12, 0, 0, 0, zone)
		start := time.Date(2026, 10, 25, 0, 0, 0, 0, zone).UTC().Unix() / 3600
		for i, n := range map[int64]int64{0: 1, 1: 2, 2: 4, 3: 5} {
			insert(t, e, time.Unix((start+i)*3600, 0), n)
		}
		heat, err := e.s.trafficHeat(context.Background(), now)
		if err != nil {
			t.Fatal(err)
		}
		if heat[6][0] != 1 || heat[6][1] != 2 || heat[6][2] != 9 {
			t.Errorf("Berlin fall-back heat %v", heat)
		}
	})
	t.Run("Europe/Berlin spring forward skips an hour", func(t *testing.T) {
		e := newEnv(t)
		zone := load(t, "Europe/Berlin")
		e.s.cfg.Location = zone
		now := time.Date(2026, 3, 29, 12, 0, 0, 0, zone)
		start := time.Date(2026, 3, 29, 0, 0, 0, 0, zone).UTC().Unix() / 3600
		for i, n := range map[int64]int64{0: 1, 1: 2, 2: 3} {
			insert(t, e, time.Unix((start+i)*3600, 0), n)
		}
		heat, err := e.s.trafficHeat(context.Background(), now)
		if err != nil {
			t.Fatal(err)
		}
		if heat[6][0] != 1 || heat[6][1] != 2 || heat[6][2] != 0 || heat[6][3] != 3 {
			t.Errorf("Berlin spring-forward heat %v", heat)
		}
	})
}

func TestTrafficHeatAndConnections(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	zone, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatal(err)
	}
	e.s.cfg.Location = zone
	now := time.Date(2026, 3, 10, 1, 30, 0, 0, zone)
	for at, n := range map[time.Time]int{
		time.Date(2026, 3, 10, 1, 0, 0, 0, zone): 5, time.Date(2026, 3, 4, 0, 0, 0, 0, zone): 7, time.Date(2026, 3, 3, 23, 0, 0, 0, zone): 9,
	} {
		if _, err := e.s.db.W.Exec(`INSERT INTO traffic_hours VALUES (?, 's_a', ?, 0, 0, 0, 0, 0)`, at.Unix()/3600, n); err != nil {
			t.Fatal(err)
		}
	}
	heat, err := e.s.trafficHeat(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if heat[0][0] != 7 || heat[6][1] != 5 || heat[6][0] != 0 || heat[6][2] != -1 || heat[5][23] != 0 {
		t.Errorf("heat %v", heat)
	}

	// A token that has run out is a problem.
	if _, err := e.s.db.W.Exec(`INSERT INTO cloudflare_accounts (id, token_id, token_expires_on, created_at) VALUES ('cf_a', 'x', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	list, err := e.s.connections(ctx, now)
	if err != nil || list[0] != (connection{"cloudflare", "problem"}) {
		t.Errorf("%v %v", list, err)
	}
}
