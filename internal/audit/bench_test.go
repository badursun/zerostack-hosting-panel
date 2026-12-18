package audit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

var (
	benchOnce sync.Once
	benchLog  *Log
	benchDir  string
	benchErr  error
	benchNow  time.Time
	benchSink int
)

func TestMain(m *testing.M) {
	code := m.Run()
	if benchDir != "" {
		os.RemoveAll(benchDir)
	}
	os.Exit(code)
}

// setupMillion inserts 1,000,000 audit rows once for the benchmark run (not for normal
// tests). The dates increase with the id so the newest rows are the most recent.
func setupMillion() {
	benchOnce.Do(func() {
		ctx := context.Background()
		benchNow = time.Now().UTC().Truncate(time.Second)
		dir, err := os.MkdirTemp("", "audit-bench-*")
		if err != nil {
			benchErr = err
			return
		}
		benchDir = dir
		d, err := db.Open(ctx, filepath.Join(dir, "bench.db"))
		if err != nil {
			benchErr = err
			return
		}
		benchLog = New(d.W, d.R)
		const rows = 1_000_000
		base := benchNow.Add(-365 * 24 * time.Hour).UnixMilli()
		step := (benchNow.UnixMilli() - base) / rows
		tx, err := d.W.BeginTx(ctx, nil)
		if err != nil {
			benchErr = err
			return
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO audit_log (at, actor, ip, action, action_group, target, result, details)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			benchErr = err
			return
		}
		actions := []string{"site.create", "site.update", "site.delete", "file.write", "auth.login",
			"backup.run", "settings.update", "domain.certificate"}
		actors := []string{"admin", "webhook", "cli"}
		for i := 0; i < rows; i++ {
			action := actions[i%len(actions)]
			result := "ok"
			if i%17 == 0 {
				result = "failed"
			} else if i%53 == 0 {
				result = "denied"
			}
			target := ""
			switch ActionGroup(action) {
			case "site", "file", "domain":
				target = fmt.Sprintf("s_%d", i%100+1)
			}
			ip := fmt.Sprintf("203.0.113.%d", i%250+1)
			if _, err := stmt.ExecContext(ctx, base+int64(i)*step, actors[i%len(actors)], ip, action, ActionGroup(action), target, result, `{"path":"/index.html"}`); err != nil {
				benchErr = err
				return
			}
		}
		if err := stmt.Close(); err != nil {
			benchErr = err
			return
		}
		if err := tx.Commit(); err != nil {
			benchErr = err
			return
		}
	})
}

func BenchmarkAuditListMillion(b *testing.B) {
	benchmarks := []struct {
		name string
		f    Filter
	}{
		{"cursor_page", Filter{Limit: 50}},
		{"deep_cursor", Filter{Cursor: 500_000, Limit: 50}},
		{"result_filter", Filter{Cursor: 900_000, Result: "ok", Limit: 50}},
		{"group_filter", Filter{Cursor: 900_000, Group: "site", Limit: 50}},
		{"exact_action", Filter{Cursor: 900_000, Action: "site.create", Limit: 50}},
		{"site_filter", Filter{Cursor: 900_000, Site: "s_7", Limit: 50}},
		{"date_range_30d", Filter{Limit: 50}},
		{"search_q_scan_budget", Filter{Query: "203.0.113.42", Limit: 50}},
	}
	setupMillion()
	if benchErr != nil {
		b.Fatal(benchErr)
	}
	benchmarks[6].f.FromMs = benchNow.Add(-30 * 24 * time.Hour).UnixMilli()
	benchmarks[6].f.ToMs = benchNow.Add(time.Second).UnixMilli()
	ctx := context.Background()
	for _, bc := range benchmarks {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f := bc.f
				entries, _, err := benchLog.List(ctx, f)
				if err != nil {
					b.Fatal(err)
				}
				benchSink += len(entries)
			}
		})
	}
}
