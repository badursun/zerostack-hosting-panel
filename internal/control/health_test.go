package control

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

func healthPtr(v int64) *int64 { return &v }

func TestEvaluateSiteHealth(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC).UnixMilli()
	ready := func(expires int64) []healthDomain {
		return []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "ready", TLSExpires: healthPtr(expires), CheckedAt: healthPtr(now)}}
	}
	cases := []struct {
		name   string
		fact   healthFact
		status string
		reason string
	}{
		{"fine", healthFact{State: "active", Domains: ready(now + 60*24*3600*1000)}, healthOK, ""},
		{"suspended", healthFact{State: "suspended", Domains: ready(now + 1)}, healthGrey, healthReasonSuspended},
		{"maintenance", healthFact{State: "maintenance", Domains: ready(now + 1)}, healthGrey, healthReasonMaintenance},
		{"not checked", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "pending", TLSState: "unknown", DNSState: "unknown"}}}, healthGrey, healthReasonNotChecked},
		{"tls not checked", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "manual", DNSState: "ok", TLSState: "not_checked", CheckedAt: healthPtr(now)}}}, healthGrey, healthReasonNotChecked},
		{"dns mismatch", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "mismatch", TLSState: "not_checked", CheckedAt: healthPtr(now)}}}, healthRed, healthReasonDomainUnreachable},
		{"dns lookup error alone stays grey as check failed", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "error", TLSState: "not_checked", CheckedAt: healthPtr(now)}}}, healthGrey, healthReasonCheckFailed},
		{"cloudflare edge error is red", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "proxied", EdgeState: "error", TLSState: "error", CheckedAt: healthPtr(now)}}}, healthRed, healthReasonCloudflareEdge},
		{"cloudflare edge ready is fine", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "proxied", EdgeState: "ready", TLSState: "ready", TLSExpires: healthPtr(now + 60*24*3600*1000), CheckedAt: healthPtr(now)}}}, healthOK, ""},
		{"dns propagating is yellow", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "propagating", TLSState: "not_checked", CheckedAt: healthPtr(now)}}}, healthYellow, healthReasonDNSPropagating},
		{"dns propagating stale is yellow", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "propagating_stale", TLSState: "not_checked", CheckedAt: healthPtr(now)}}}, healthYellow, healthReasonDNSPropagating},
		{"proxy error", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "error", DNSState: "ok", TLSState: "ready", CheckedAt: healthPtr(now)}}}, healthRed, healthReasonDomainUnreachable},
		{"routing error", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "ready", LastError: "proxy does not forward this domain to origin yet", CheckedAt: healthPtr(now)}}}, healthRed, healthReasonDomainUnreachable},
		{"cert pending", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "pending", CheckedAt: healthPtr(now)}}}, healthRed, healthReasonCertificateMissing},
		{"cert expired", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "ready", TLSExpires: healthPtr(now - 1000), CheckedAt: healthPtr(now)}}}, healthRed, healthReasonCertificateExpired},
		{"cert error expired", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "error", TLSExpires: healthPtr(now - 1000), CheckedAt: healthPtr(now)}}}, healthRed, healthReasonCertificateExpired},
		{"cert error near", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "error", TLSExpires: healthPtr(now + 5*24*3600*1000), CheckedAt: healthPtr(now)}}}, healthYellow, healthReasonCertificateExpiring},
		{"cert near", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "applied", DNSState: "ok", TLSState: "ready", TLSExpires: healthPtr(now + 3*24*3600*1000), CheckedAt: healthPtr(now)}}}, healthYellow, healthReasonCertificateExpiring},
		{"broken links", healthFact{State: "active", Domains: ready(now + 60*24*3600*1000), BrokenLinks: 2}, healthYellow, healthReasonBrokenLinks},
		{"quarantine", healthFact{State: "active", Domains: ready(now + 60*24*3600*1000), FormsFilling: true}, healthYellow, healthReasonQuarantineFilling},
		{"backup", healthFact{State: "active", Domains: ready(now + 60*24*3600*1000), BackupOld: true}, healthYellow, healthReasonBackupOld},
		{"forms failed", healthFact{State: "active", Domains: ready(now + 60*24*3600*1000), FormsFailed: 2}, healthRed, healthReasonFormsFailed},
		{"red beats yellow", healthFact{State: "active", Domains: ready(now + 60*24*3600*1000), FormsFailed: 1, BrokenLinks: 2}, healthRed, healthReasonFormsFailed},
		{"domain beats cert", healthFact{State: "active", Domains: []healthDomain{{ProxyState: "error", DNSState: "mismatch", TLSState: "pending", CheckedAt: healthPtr(now)}}}, healthRed, healthReasonDomainUnreachable},
		{"second domain problem", healthFact{State: "active", Domains: append(ready(now+60*24*3600*1000), healthDomain{DNSState: "nxdomain", CheckedAt: healthPtr(now)})}, healthRed, healthReasonDomainUnreachable},
	}
	for _, c := range cases {
		status, reason := evaluateSiteHealth(c.fact, now)
		if status != c.status || reason != c.reason {
			t.Errorf("%s: got %s/%s, want %s/%s", c.name, status, reason, c.status, c.reason)
		}
	}
}

func insertHealthSite(t *testing.T, e *env, id, name, state string) {
	t.Helper()
	now := time.Now().UnixMilli()
	if _, err := e.s.db.W.Exec(`INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, created_at, updated_at) VALUES (?, ?, ?, '2026-12-01', '2027-12-01', 1, ?, ?)`,
		id, name, state, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 1)`, id+".example.com", id); err != nil {
		t.Fatal(err)
	}
}

func setDomainHealth(t *testing.T, e *env, siteID, proxyState, dnsState, tlsState string, expires, checked int64, lastErr string) {
	t.Helper()
	var exp any
	if expires > 0 {
		exp = expires
	}
	var chk any
	if checked > 0 {
		chk = checked
	}
	if _, err := e.s.db.W.Exec(`UPDATE site_domains SET proxy_state = ?, dns_state = ?, tls_state = ?, tls_expires_at = ?, checked_at = ?, last_error = ? WHERE site_id = ?`,
		proxyState, dnsState, tlsState, exp, chk, lastErr, siteID); err != nil {
		t.Fatal(err)
	}
}

func TestHealthAPISummaryFiltersPagingAndAuth(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Now().UnixMilli()
	insertHealthSite(t, e, "s_fine", "Fine", "active")
	insertHealthSite(t, e, "s_red", "Red", "active")
	insertHealthSite(t, e, "s_yellow", "Yellow", "active")
	insertHealthSite(t, e, "s_susp", "Suspended", "suspended")
	insertHealthSite(t, e, "s_maint", "Maintenance", "active")
	insertHealthSite(t, e, "s_new", "New", "active")
	setDomainHealth(t, e, "s_fine", "applied", "ok", "ready", now+60*24*3600*1000, now, "")
	setDomainHealth(t, e, "s_red", "applied", "ok", "pending", 0, now, "")
	setDomainHealth(t, e, "s_yellow", "applied", "ok", "ready", now+3*24*3600*1000, now, "")
	setDomainHealth(t, e, "s_susp", "error", "nxdomain", "pending", 0, now, "route missing")
	setDomainHealth(t, e, "s_maint", "error", "nxdomain", "error", now-1000, now, "route missing")
	if _, err := e.s.db.W.Exec(`UPDATE sites SET maintenance = 1, maintenance_until = ? WHERE id = 's_maint'`, now+3600_000); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.db.W.Exec(`INSERT INTO site_analysis (site_id, analyzed_at, result) VALUES ('s_fine', ?, '{"generation":1,"missing_references":[]}'), ('s_yellow', ?, '{"generation":1,"missing_references":[{"from":"/","target":"x"}]}')`, now, now); err != nil {
		t.Fatal(err)
	}

	if rec := e.do(req{method: "GET", path: "/api/health/sites"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous health: %d", rec.Code)
	}
	cookie, csrf := e.login()
	rec := e.do(req{method: "GET", path: "/api/health/sites", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("health: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Summary  healthSummary `json:"summary"`
		Sites    []siteHealth  `json:"sites"`
		Checking bool          `json:"checking"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Summary.Total != 6 || body.Summary.Fine != 1 || body.Summary.Attention != 2 || body.Summary.Red != 1 || body.Summary.Yellow != 1 || body.Summary.Neutral != 3 || body.Summary.Paused != 2 || body.Summary.Unchecked != 1 {
		t.Fatalf("summary: %+v (%s)", body.Summary, rec.Body.String())
	}
	if body.Summary.Fine+body.Summary.Attention+body.Summary.Neutral != body.Summary.Total ||
		body.Summary.Paused+body.Summary.Unchecked != body.Summary.Neutral {
		t.Fatalf("summary totals inconsistent: %+v", body.Summary)
	}
	got := map[string]siteHealth{}
	for _, h := range body.Sites {
		got[h.SiteID] = h
	}
	if got["s_fine"].Status != "ok" || got["s_red"].Status != "red" || got["s_red"].Reason != "certificate_missing" ||
		got["s_yellow"].Status != "yellow" || got["s_yellow"].Reason != "certificate_expiring" ||
		got["s_susp"].Status != "grey" || got["s_susp"].Reason != "suspended" ||
		got["s_maint"].Status != "grey" || got["s_maint"].Reason != "maintenance" ||
		got["s_new"].Status != "grey" || got["s_new"].Reason != "not_checked" {
		t.Fatalf("sites: %+v", got)
	}
	// Filter and page: attention includes red and yellow; names are ordered.
	for _, tc := range []struct {
		query string
		n     int
	}{{"status=attention", 2}, {"status=red", 1}, {"status=ok", 1}, {"reason=certificate_missing", 1}, {"status=grey", 3}, {"status=paused", 2}, {"status=unchecked", 1}} {
		rec := e.do(req{method: "GET", path: "/api/health/sites?" + tc.query, cookie: cookie})
		var v struct {
			Sites []siteHealth `json:"sites"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || len(v.Sites) != tc.n {
			t.Errorf("%s: %d %s", tc.query, rec.Code, rec.Body.String())
		}
	}
	rec = e.do(req{method: "GET", path: "/api/health/sites?limit=2&cursor=2", cookie: cookie})
	var page struct {
		Sites      []siteHealth `json:"sites"`
		NextCursor string       `json:"next_cursor"`
	}
	json.Unmarshal(rec.Body.Bytes(), &page)
	if rec.Code != 200 || len(page.Sites) != 2 || page.Sites[0].Name != "New" || page.NextCursor != "4" {
		t.Fatalf("cursor page: %d %s", rec.Code, rec.Body.String())
	}
	for _, q := range []string{"status=sideways", "limit=-1", "cursor=x", "page=0"} {
		rec := e.do(req{method: "GET", path: "/api/health/sites?" + q, cookie: cookie})
		if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "health.invalid_filter" {
			t.Errorf("%s: %d %s", q, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(req{method: "POST", path: "/api/health/check", cookie: cookie, csrf: csrf, origin: origin, body: `{}`}); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "queued") {
		t.Fatalf("check now: %d %s", rec.Code, rec.Body.String())
	}
	var queued int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued'`, JobHealthCheck).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("health check job not queued: %d %v", queued, err)
	}
	// The queued job is visible as checking.
	var chk struct {
		Checking bool `json:"checking"`
	}
	rec = e.do(req{method: "GET", path: "/api/health/sites", cookie: cookie})
	json.Unmarshal(rec.Body.Bytes(), &chk)
	if !chk.Checking {
		t.Fatalf("checking flag: %s", rec.Body.String())
	}
}

func TestHealthCheckIsSequentialSpacedAndTimed(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	insertHealthSite(t, e, "s_one", "One", "active")
	insertHealthSite(t, e, "s_two", "Two", "active")
	for _, id := range []string{"s_one", "s_two"} {
		if _, err := e.s.db.W.Exec(`INSERT INTO site_analysis (site_id, analyzed_at, result) VALUES (?, ?, '{"generation":1,"missing_references":[]}')`, id, now); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var starts []time.Time
	e.s.checker = &proxy.Checker{
		Timeout: 5 * time.Second,
		LookupIP: func(ctx context.Context, host string) ([]netip.Addr, error) {
			mu.Lock()
			starts = append(starts, time.Now())
			mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(15 * time.Millisecond):
			}
			return nil, nil
		},
	}
	e.s.healthCheckSpacing = 40 * time.Millisecond
	e.s.healthCheckTimeout = time.Second
	if err := e.s.healthCheckJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]time.Time(nil), starts...)
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("lookups: %d", len(got))
	}
	// Sequential and spaced: the second check starts after the first finished plus the pause.
	if delta := got[1].Sub(got[0]); delta < 15*time.Millisecond+40*time.Millisecond-5*time.Millisecond {
		t.Fatalf("checks overlap or run unspaced: %v", delta)
	}
	// A site whose lookup hangs is bounded by the per-site timeout; the check moves on.
	insertHealthSite(t, e, "s_slow", "Slow", "active")
	e.s.checker = &proxy.Checker{
		Timeout: 5 * time.Second,
		LookupIP: func(ctx context.Context, host string) ([]netip.Addr, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	e.s.healthCheckSpacing = 0
	e.s.healthCheckTimeout = 30 * time.Millisecond
	start := time.Now()
	if err := e.s.healthCheckJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("hanging lookup not bounded by timeout: %v", elapsed)
	}
}

func startCaptureSMTP(t *testing.T) (int, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var messages []string
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				wr := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
				wr("220 fake")
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					u := strings.ToUpper(strings.TrimRight(line, "\r\n"))
					switch {
					case strings.HasPrefix(u, "EHLO"):
						wr("250 fake")
					case strings.HasPrefix(u, "MAIL FROM"), strings.HasPrefix(u, "RCPT TO"):
						wr("250 ok")
					case u == "DATA":
						wr("354 go ahead")
						var body strings.Builder
						for {
							l, err := br.ReadString('\n')
							if err != nil {
								return
							}
							if l == ".\r\n" || l == ".\n" {
								break
							}
							body.WriteString(l)
						}
						mu.Lock()
						messages = append(messages, body.String())
						mu.Unlock()
						wr("250 queued")
					case u == "QUIT":
						wr("221 bye")
						return
					default:
						wr("500 unknown")
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), messages...)
	}
}

func TestHealthDailyMailOnlyWhenWorseAndOffByDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	e.s.healthNow = func() time.Time { return now }
	nowMs := now.UnixMilli()
	insertHealthSite(t, e, "s_daily", "Daily Gallery", "active")
	setDomainHealth(t, e, "s_daily", "applied", "ok", "ready", nowMs+60*24*3600*1000, nowMs, "")
	if _, err := e.s.db.W.Exec(`INSERT INTO site_analysis (site_id, analyzed_at, result) VALUES ('s_daily', ?, '{"generation":1,"missing_references":[]}')`, nowMs); err != nil {
		t.Fatal(err)
	}
	cookie, csrf := e.login()
	rec := e.do(req{method: "GET", path: "/api/mail/settings", cookie: cookie})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"health_daily_enabled":false`) {
		t.Fatalf("health mail must be off by default: %s", rec.Body.String())
	}
	port, messages := startCaptureSMTP(t)
	setMail := func(enabled bool) {
		var body map[string]any
		if err := json.Unmarshal([]byte(mailSettingsBody(port, "")), &body); err != nil {
			t.Fatal(err)
		}
		body["health_daily_enabled"] = enabled
		b, _ := json.Marshal(body)
		raw := withVersion(string(b), "version", e.mailVersion(t, cookie))
		if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: raw}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"health_daily_enabled":`+strconvBool(enabled)) {
			t.Fatalf("mail settings: %d %s", rec.Code, rec.Body.String())
		}
	}
	setMail(false)
	// First run establishes the baseline and sends nothing even after the switch is on.
	if err := e.s.healthDailyJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(messages()) != 0 {
		t.Fatal("health mail sent while off")
	}
	// Broken links make the site yellow; with the setting on, the next run sends one mail.
	if _, err := e.s.db.W.Exec(`UPDATE site_analysis SET result = '{"generation":1,"missing_references":[{"from":"/","target":"missing.png"}]}' WHERE site_id = 's_daily'`); err != nil {
		t.Fatal(err)
	}
	setMail(true)
	if err := e.s.healthDailyJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	msgs := messages()
	if len(msgs) != 1 {
		t.Fatalf("health mails after worsening: %d", len(msgs))
	}
	all := strings.ToLower(mailText(t, msgs[0]))
	if !strings.Contains(all, "daily gallery") || !strings.Contains(all, "s_daily.example.com") || !strings.Contains(all, "broken links") {
		t.Fatalf("health mail body: %s", all)
	}
	// Same day again does not send twice; the next day with the same state is not worse.
	if err := e.s.healthDailyJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	if err := e.s.healthDailyJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(messages()) != 1 {
		t.Fatalf("health mail repeated without worsening: %d", len(messages()))
	}
	// Improving and then getting worse again sends on the day of the new worse state.
	if _, err := e.s.db.W.Exec(`UPDATE site_analysis SET result = '{"generation":1,"missing_references":[]}' WHERE site_id = 's_daily'`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	if err := e.s.healthDailyJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(messages()) != 1 {
		t.Fatalf("health mail sent on improvement: %d", len(messages()))
	}
	now = now.Add(24 * time.Hour)
	nowMs = now.UnixMilli()
	setDomainHealth(t, e, "s_daily", "applied", "ok", "pending", 0, nowMs, "")
	if err := e.s.healthDailyJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	msgs = messages()
	if len(msgs) != 2 {
		t.Fatalf("health mail after new worsening: %d", len(msgs))
	}
	if !strings.Contains(strings.ToLower(mailText(t, msgs[1])), "certificate is missing") {
		t.Fatalf("second health mail body: %s", mailText(t, msgs[1]))
	}
}

func strconvBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func mailText(t *testing.T, raw string) string {
	t.Helper()
	marker := "Content-Type: text/plain; charset=utf-8"
	i := strings.Index(raw, marker)
	if i < 0 {
		t.Fatalf("no text part in mail: %s", raw)
	}
	rest := raw[i+len(marker):]
	i = strings.Index(rest, "Content-Transfer-Encoding: base64")
	if i < 0 {
		t.Fatalf("no base64 text part: %s", raw)
	}
	rest = rest[i+len("Content-Transfer-Encoding: base64"):]
	rest = strings.TrimLeft(rest, "\r\n")
	if j := strings.Index(rest, "\n--"); j >= 0 {
		rest = rest[:j]
	}
	rest = strings.ReplaceAll(strings.ReplaceAll(rest, "\r", ""), "\n", "")
	b, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		t.Fatalf("mail text base64: %v", err)
	}
	return string(b)
}

func TestHealth200SitesResponseTime(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	if err := e.s.db.Tx(ctx, func(tx *sql.Tx) error {
		for i := 0; i < 200; i++ {
			id := "s_p" + strconv.Itoa(i)
			if _, err := tx.Exec(`INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, created_at, updated_at) VALUES (?, ?, 'active', '2026-12-01', '2027-12-01', 0, ?, ?)`, id, "Perf "+strconv.Itoa(i), now, now); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO site_domains (domain, site_id, is_primary, proxy_state, dns_state, tls_state, tls_expires_at, checked_at) VALUES (?, ?, 1, 'applied', 'ok', 'ready', ?, ?)`,
				id+".example.com", id, now+60*24*3600*1000, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cookie, _ := e.login()
	start := time.Now()
	rec := e.do(req{method: "GET", path: "/api/health/sites", cookie: cookie})
	elapsed := time.Since(start)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total":200`) {
		t.Fatalf("200 sites: %d %s", rec.Code, rec.Body.String()[:min(len(rec.Body.String()), 200)])
	}
	t.Logf("GET /api/health/sites with 200 sites took %s", elapsed)
}

func TestHealthProxiedEdgeReadyOriginMismatchIsFine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Now().UnixMilli()
	insertHealthSite(t, e, "s_cf", "Cloudflare site", "active")
	if _, err := e.s.db.W.Exec(`UPDATE site_domains SET proxy_state = 'applied', dns_state = 'proxied',
		tls_state = 'ready', tls_edge_state = 'ready', tls_edge_zone = 'example.com', tls_origin_state = 'mismatch',
		tls_expires_at = ?, last_error = '', checked_at = ? WHERE site_id = 's_cf'`, now+60*24*3600*1000, now); err != nil {
		t.Fatal(err)
	}
	var origin string
	if err := e.s.db.R.QueryRow(`SELECT tls_origin_state FROM site_domains WHERE site_id = 's_cf'`).Scan(&origin); err != nil || origin != "mismatch" {
		t.Fatalf("origin state: %q %v", origin, err)
	}
	cookie, _ := e.login()
	rec := e.do(req{method: "GET", path: "/api/health/sites", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("health: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Summary healthSummary `json:"summary"`
		Sites   []siteHealth  `json:"sites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Summary.Total != 1 || body.Summary.Fine != 1 || body.Summary.Attention != 0 || body.Summary.Red != 0 || body.Summary.Neutral != 0 {
		t.Fatalf("summary: %+v", body.Summary)
	}
	if len(body.Sites) != 1 || body.Sites[0].Status != healthOK || body.Sites[0].Reason != "" {
		t.Fatalf("sites: %+v", body.Sites)
	}
}

func TestHealthBackupReasons(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	nowMs := now.UnixMilli()
	cases := []struct {
		name       string
		storageAge time.Duration
		backupAge  time.Duration // negative: no successful backup
		wantStatus string
		wantReason string
	}{
		{"storage just connected", time.Hour, -1, healthOK, ""},
		{"storage connected for 48 hours without a backup", healthBackupMaxAge + time.Second, -1, healthYellow, healthReasonNoBackup},
		{"old backup", 10 * 24 * time.Hour, healthBackupMaxAge + time.Second, healthYellow, healthReasonBackupOld},
		{"recent backup", 10 * 24 * time.Hour, healthBackupMaxAge - time.Hour, healthOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.s.healthNow = func() time.Time { return now }
			e.s.backups.Store(&backup.Manager{})
			insertHealthSite(t, e, "s_backup", "Backup", "active")
			setDomainHealth(t, e, "s_backup", "applied", "ok", "ready", nowMs+60*24*3600*1000, nowMs, "")
			since := nowMs - tc.storageAge.Milliseconds()
			if _, err := e.s.db.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)`, storageSetting, `{}`, since); err != nil {
				t.Fatal(err)
			}
			if tc.backupAge >= 0 {
				finished := nowMs - tc.backupAge.Milliseconds()
				if _, err := e.s.db.W.Exec(`INSERT INTO backup_runs (trigger, state, started_at, finished_at) VALUES ('schedule', 'done', ?, ?)`, finished, finished); err != nil {
					t.Fatal(err)
				}
			}
			rows, err := e.s.computeHealth(context.Background(), now, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].Status != tc.wantStatus || rows[0].Reason != tc.wantReason {
				t.Fatalf("health = %+v, want %s/%s", rows, tc.wantStatus, tc.wantReason)
			}
		})
	}
}
