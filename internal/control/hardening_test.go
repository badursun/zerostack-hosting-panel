package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
)

func createFastAdmin(t *testing.T, e *env) {
	t.Helper()
	e.s.auth.Params = auth.Params{Memory: 8, Time: 1, Threads: 1}
	if err := e.s.auth.CreateAdmin(context.Background(), "admin", password); err != nil {
		t.Fatal(err)
	}
}

func TestParallelWrongLoginsReserveAtMostFiveSlots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	createFastAdmin(t, e)
	const n = 100
	var ok401, limited atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "198.51.100.7:1000",
				body: fmt.Sprintf(`{"username":"admin","password":"wrong password %d"}`, i)})
			switch rec.Code {
			case 401:
				ok401.Add(1)
			case 429:
				limited.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if ok401.Load() > 5 || ok401.Load()+limited.Load() != n {
		t.Fatalf("parallel attempts: %d checked, %d refused, want at most 5 checks", ok401.Load(), limited.Load())
	}
}

func TestForeignFailuresDoNotLockOutAdministrator(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	createFastAdmin(t, e)
	for i := 0; i < 100; i++ {
		rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: fmt.Sprintf("198.51.%d.7:1", i+1),
			body: `{"username":"admin","password":"wrong password 123"}`})
		if rec.Code != 401 {
			t.Fatalf("foreign failure %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "203.0.113.50:1",
		body: `{"username":"admin","password":"` + password + `"}`})
	if rec.Code != 200 {
		t.Fatalf("administrator after 100 foreign failures: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPasswordResetFromShellClearsLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	createFastAdmin(t, e)
	if _, err := e.s.db.W.Exec(`UPDATE admin SET password_changed_at = ? WHERE id = 1`, time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "203.0.113.50:1",
			body: `{"username":"admin","password":"wrong password 123"}`})
		if rec.Code != 401 {
			t.Fatalf("wrong attempt %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "203.0.113.50:1",
		body: `{"username":"admin","password":"` + password + `"}`}); rec.Code != 429 {
		t.Fatalf("locked address was not refused: %d %s", rec.Code, rec.Body.String())
	}
	// The shell reset-password command uses a separate store, like a separate process.
	cli := auth.NewStore(e.s.db.W, e.s.db.R, nil, time.Hour, time.Hour)
	cli.Params = e.s.auth.Params
	if err := cli.SetPassword(context.Background(), "another long password"); err != nil {
		t.Fatal(err)
	}
	rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "203.0.113.50:1",
		body: `{"username":"admin","password":"another long password"}`})
	if rec.Code != 200 {
		t.Fatalf("login after password reset: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRejectedLoginAuditSharesOneRowWithCounter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	createFastAdmin(t, e)
	for i := 0; i < 300; i++ {
		rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "198.51.100.9:1",
			body: `{"username":"admin","password":"wrong password 123"}`})
		if rec.Code != 401 && rec.Code != 429 {
			t.Fatalf("attempt %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	var rows int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'auth.login' AND ip = '198.51.100.0/24'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 2 {
		t.Fatalf("rejected logins from one address wrote %d audit rows, want failed and denied rows", rows)
	}
	for result, want := range map[string]float64{"failed": 5, "denied": 100} {
		var details string
		if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'auth.login' AND ip = '198.51.100.0/24' AND result = ?`, result).Scan(&details); err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(details), &d); err != nil {
			t.Fatal(err)
		}
		if n, _ := d["count"].(float64); n < want {
			t.Fatalf("%s audit count = %v, want at least %v (%s)", result, d["count"], want, details)
		}
	}
}

func TestAnonymousDenialAuditHasRowCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	createFastAdmin(t, e)
	e.s.limiter.GlobalDelay = 0
	// The cap holds per 10-minute window; on the wall clock the loop could cross a window boundary
	// and start a fresh cap (CI: 130 rows across 12:10:00). A fixed time keeps it in one window.
	now := time.Date(2026, 12, 24, 12, 5, 0, 0, time.UTC)
	e.s.now = func() time.Time { return now }
	for i := 0; i < 130; i++ {
		e.do(req{method: "POST", path: "/api/session", origin: origin, remote: fmt.Sprintf("198.51.%d.7:1", i+1),
			body: `{"username":"admin","password":"wrong password 123"}`})
	}
	var rows int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'auth.login' AND result IN ('failed', 'denied')`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows > auditAnonRowCap+2 {
		t.Fatalf("anonymous denial rows = %d, cap is %d (+ overflow)", rows, auditAnonRowCap)
	}
}

func TestWebhookDenialsShareOneRowPerTarget(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, target := range []string{"s_a", "s_b"} {
		for i := 0; i < 50; i++ {
			if err := e.s.recordThrottledAudit(context.Background(), audit.Entry{At: e.s.nowTime(), Actor: "webhook",
				IP: "203.0.113.9", Action: "site.git_webhook", Target: target, Result: audit.Denied}, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, target := range []string{"s_a", "s_b"} {
		var rows int
		if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'site.git_webhook' AND ip = '203.0.113.9' AND target = ?`, target).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Fatalf("webhook denials for %s wrote %d rows, want 1", target, rows)
		}
		var details string
		if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'site.git_webhook' AND target = ?`, target).Scan(&details); err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(details), &d); err != nil {
			t.Fatal(err)
		}
		if n, _ := d["count"].(float64); n < 30 {
			t.Fatalf("webhook %s aggregated count = %v, details %s", target, d["count"], details)
		}
	}
}

func TestRejectedLoginsDoNotReleaseSpaceReserve(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	createFastAdmin(t, e)
	path := filepath.Join(t.TempDir(), "reserve")
	if err := os.WriteFile(path, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	targetCalls := 0
	r := &spaceReserve{path: path, size: 4096, available: func(string) (int64, error) { return 0, nil }}
	r.target = func() int64 {
		targetCalls++
		if targetCalls == 1 {
			return 4096
		}
		return 0
	}
	e.s.reserve = r
	for i := 0; i < 20; i++ {
		e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "198.51.100.9:1",
			body: `{"username":"admin","password":"wrong password 123"}`})
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 4096 {
		t.Fatalf("rejected logins released the disk reserve: stat=%v targetCalls=%d", err, targetCalls)
	}
}

func TestAnonymousDenialOverflowUsesNeutralTargetAndAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := e.s.nowTime()
	for i := 0; i < auditAnonRowCap+25; i++ {
		if err := e.s.recordThrottledAudit(context.Background(), audit.Entry{At: now, Actor: "webhook",
			IP: fmt.Sprintf("203.0.113.%d", i%250+1), Action: "site.git_webhook", Target: fmt.Sprintf("s_%d", i), Result: audit.Denied}, true); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'site.git_webhook' AND target = '' AND ip = '*'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("overflow rows with neutral target and address = %d, want 1", rows)
	}
	for _, target := range []string{fmt.Sprintf("s_%d", auditAnonRowCap), fmt.Sprintf("s_%d", auditAnonRowCap+10)} {
		var n int
		if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'site.git_webhook' AND target = ?`, target).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("overflow event %s was attached to a target row", target)
		}
	}
	var firstOverflowIP int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'site.git_webhook' AND ip = ?`, fmt.Sprintf("203.0.113.%d", auditAnonRowCap%250+1)).Scan(&firstOverflowIP); err != nil {
		t.Fatal(err)
	}
	if firstOverflowIP != 0 {
		t.Fatalf("first overflow address was attached to %d rows", firstOverflowIP)
	}
}

func TestAuthenticatedRequestsRefuseNonSameOriginFetchSite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, _ := e.login()
	for _, site := range []string{"same-site", "cross-site"} {
		rec := e.do(req{method: "GET", path: "/api/audit", cookie: cookie, headers: map[string]string{"Sec-Fetch-Site": site}})
		if rec.Code != http.StatusForbidden || errCode(t, rec) != "request.origin" {
			t.Errorf("Sec-Fetch-Site %s: %d %s", site, rec.Code, rec.Body.String())
		}
	}
	for _, site := range []string{"", "same-origin", "none"} {
		headers := map[string]string{}
		if site != "" {
			headers["Sec-Fetch-Site"] = site
		}
		rec := e.do(req{method: "GET", path: "/api/audit", cookie: cookie, headers: headers})
		if rec.Code != http.StatusOK {
			t.Errorf("Sec-Fetch-Site %q: %d %s", site, rec.Code, rec.Body.String())
		}
	}

	// Opening the panel from a link elsewhere is a top-level navigation; the panel pages are
	// served outside the API guard and still load, while API requests with the same headers
	// are refused.
	navigate := map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}
	for _, path := range []string{"/", "/sites"} {
		if rec := e.do(req{method: "GET", path: path, cookie: cookie, headers: navigate}); rec.Code != http.StatusOK {
			t.Errorf("cross-site navigation to %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(req{method: "GET", path: "/api/audit", cookie: cookie, headers: navigate}); rec.Code != http.StatusForbidden || errCode(t, rec) != "request.origin" {
		t.Errorf("cross-site navigation to the API: %d %s", rec.Code, rec.Body.String())
	}
	// A fetch or embedded resource from a sibling preview origin is refused even with
	// same-site cookies.
	for _, dest := range []string{"empty", "iframe"} {
		fetch := map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": dest}
		if rec := e.do(req{method: "GET", path: "/api/audit", cookie: cookie, headers: fetch}); rec.Code != http.StatusForbidden || errCode(t, rec) != "request.origin" {
			t.Errorf("same-site fetch (dest %s) with session: %d %s", dest, rec.Code, rec.Body.String())
		}
	}
}
