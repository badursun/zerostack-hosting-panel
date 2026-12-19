package control

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	originserver "github.com/badursun/zerostack-hosting-panel/internal/origin"
)

func TestTrafficIsAddedOnce(t *testing.T) {
	e := newEnv(t)
	ctx, now := context.Background(), time.Now()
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
	a, ok := parseCPU("cpu  100 0 100 700 100 0 0 0 50 0\ncpu0 1 1 1 1 1 1\n")
	b, ok2 := parseCPU("cpu  150 0 150 750 150 0 0 0 90 0\n")
	if !ok || !ok2 || b.percentSince(a) != 50 || a.percentSince(cpuTimes{}) != -1 {
		t.Errorf("%+v %+v %v", a, b, b.percentSince(a))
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

// seedDashboard fills in n sites with 7 days of hours and 400 of days.
func seedDashboard(tb testing.TB, s *Server, n int) {
	tb.Helper()
	now := time.Now()
	for _, q := range []string{
		fmt.Sprintf(`WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM i WHERE n < %d)
			INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, created_at, updated_at)
			SELECT printf('s_%%020x', n), 'Site ' || n, CASE WHEN n %% 10 = 0 THEN 'suspended' ELSE 'active' END, '2026-01-01',
				date('now', printf('%%+d days', n - 5)), 1, 1, 1 FROM i`, n),
		`INSERT INTO site_domains (domain, site_id, is_primary) SELECT id || '.example.com', id, 1 FROM sites`,
		fmt.Sprintf(`WITH RECURSIVE h(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM h WHERE n < 167)
			INSERT INTO traffic_hours SELECT %d - h.n, id, 10, 1000, 8, 1, 1, 0 FROM h, sites`, now.Unix()/3600),
		`WITH RECURSIVE d(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM d WHERE n < 399)
			INSERT INTO traffic_days SELECT date('now', printf('-%d days', d.n)), id, 240, 24000, 200, 20, 15, 5 FROM d, sites`,
		fmt.Sprintf(`WITH RECURSIVE l(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM l WHERE n < 287)
			INSERT INTO server_load SELECT %d - l.n * 300000, 12.5, 1, 2, 3, 4 FROM l`, now.UnixMilli()),
		`INSERT INTO backup_runs (trigger, state, started_at, finished_at) VALUES ('schedule', 'failed', 1, 2)`,
	} {
		if _, err := s.db.W.Exec(q); err != nil {
			tb.Fatalf("%v: %s", err, q)
		}
	}
}

func TestDashboard(t *testing.T) {
	e := newEnv(t)
	cookie, _ := e.login()
	seedDashboard(t, e.s, 200)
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
			time.Now().UnixMilli(), step.result, step.details); err != nil {
			t.Fatal(err)
		}
		if events, err := e.s.dashboardEvents(context.Background(), map[string]string{}); err != nil || len(events) != step.events {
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
		if now.total-ticks.total < 20 {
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

func TestTrafficHeatAndConnections(t *testing.T) {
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
