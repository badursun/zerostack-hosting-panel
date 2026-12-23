package control

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

func startPlainSMTP(t *testing.T) (int, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var messages atomic.Int32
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
						for {
							l, err := br.ReadString('\n')
							if err != nil {
								return
							}
							if l == ".\r\n" || l == ".\n" {
								break
							}
						}
						messages.Add(1)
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
	return ln.Addr().(*net.TCPAddr).Port, &messages
}

func mailSettingsBody(port int, password string) string {
	b, _ := json.Marshal(map[string]any{
		"primary": "smtp", "fallback_enabled": false, "digest_enabled": true,
		"recipients": []string{"admin@example.com"}, "retention_days": 180, "language": "en",
		"smtp": map[string]any{
			"host": "127.0.0.1", "port": port, "username": "", "tls": "none",
			"from": "ZeroStack <no-reply@example.com>", "password": password,
		},
		"resend": map[string]any{"from": "", "api_key": ""},
	})
	return string(b)
}

func TestMailSettingsAPIMasksSecretsAndValidates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	authed := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body}
	}

	rec := e.do(req{method: "GET", path: "/api/mail/settings", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("get defaults: %d %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["primary"] != "" || got["retention_days"].(float64) != 180 || got["language"] != "auto" || got["digest_enabled"] != true {
		t.Fatalf("defaults: %v", got)
	}
	smtp := got["smtp"].(map[string]any)
	if smtp["password_set"] != false || smtp["tls"] != "starttls" {
		t.Fatalf("smtp defaults: %v", smtp)
	}
	if langs, _ := got["available_languages"].([]any); len(langs) < 2 {
		t.Fatalf("languages: %v", got["available_languages"])
	}

	// Unauthenticated requests are refused.
	if rec := e.do(req{method: "GET", path: "/api/mail/settings"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}

	// Validation errors come back as stable codes.
	for body, code := range map[string]string{
		`{"primary":"smtp","recipients":[],"retention_days":180,"language":"auto","smtp":{"host":"","port":587,"username":"","tls":"starttls","from":"","password":""},"resend":{"from":"","api_key":""}}`:                                "mail.provider_incomplete",
		`{"primary":"smtp","recipients":["bad"],"retention_days":180,"language":"auto","smtp":{"host":"127.0.0.1","port":2525,"username":"","tls":"none","from":"no-reply@example.com","password":""},"resend":{"from":"","api_key":""}}`: "mail.invalid_recipient",
		`{"primary":"smtp","recipients":[],"retention_days":180,"language":"auto","smtp":{"host":"smtp.example.com","port":25,"username":"","tls":"none","from":"no-reply@example.com","password":""},"resend":{"from":"","api_key":""}}`: "mail.smtp_none_not_localhost",
	} {
		rec := e.do(authed("PUT", "/api/mail/settings", withVersion(body, "version", e.mailVersion(t, cookie))))
		if rec.Code != 422 || errCode(t, rec) != code {
			t.Fatalf("want %s: %d %s", code, rec.Code, rec.Body.String())
		}
	}

	const secret = "super-secret-pass-9876"
	body := `{"primary":"smtp","fallback_enabled":false,"digest_enabled":false,"recipients":["ops@example.com","admin@example.com"],"retention_days":90,"language":"tr",` +
		`"smtp":{"host":"10.0.0.5","port":587,"username":"user","tls":"starttls","from":"ZeroStack <no-reply@example.com>","password":"` + secret + `"},` +
		`"resend":{"from":"","api_key":""}}`
	rec = e.do(authed("PUT", "/api/mail/settings", withVersion(body, "version", e.mailVersion(t, cookie))))
	if rec.Code != 200 {
		t.Fatalf("put settings: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("secret returned by the API")
	}
	if !strings.Contains(rec.Body.String(), `"password_set":true`) || !strings.Contains(rec.Body.String(), "••••9876") {
		t.Fatalf("masked secret view: %s", rec.Body.String())
	}
	var settingsCount int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM settings WHERE value LIKE ?`, "%"+secret+"%").Scan(&settingsCount)
	if settingsCount != 0 {
		t.Fatal("secret stored in the settings table")
	}
	var auditCount int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE details LIKE ?`, "%"+secret+"%").Scan(&auditCount)
	if auditCount != 0 {
		t.Fatal("secret leaked into the audit log")
	}

	// Updating without a password keeps the stored secret.
	body2 := `{"primary":"smtp","fallback_enabled":false,"digest_enabled":true,"recipients":["ops@example.com"],"retention_days":90,"language":"tr",` +
		`"smtp":{"host":"10.0.0.5","port":587,"username":"user","tls":"starttls","from":"ZeroStack <no-reply@example.com>","password":""},` +
		`"resend":{"from":"","api_key":""}}`
	rec = e.do(authed("PUT", "/api/mail/settings", withVersion(body2, "version", e.mailVersion(t, cookie))))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"password_set":true`) || !strings.Contains(rec.Body.String(), `"digest_enabled":true`) {
		t.Fatalf("keep secret: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMailTestEndpointAndRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	port, messages := startPlainSMTP(t)
	rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(mailSettingsBody(port, ""), "version", e.mailVersion(t, cookie))})
	if rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < 5; i++ {
		rec = e.do(req{method: "POST", path: "/api/mail/test", cookie: cookie, csrf: csrf, origin: origin, body: `{}`})
		if rec.Code != 200 {
			t.Fatalf("test mail %d: %d %s", i, rec.Code, rec.Body.String())
		}
		m := decodeBody(t, rec)
		if m["outcome"] != "accepted" || m["provider"] != "smtp" {
			t.Fatalf("test result: %v", m)
		}
	}
	if messages.Load() != 5 {
		t.Fatalf("sent %d test messages", messages.Load())
	}
	rec = e.do(req{method: "POST", path: "/api/mail/test", cookie: cookie, csrf: csrf, origin: origin, body: `{}`})
	if rec.Code != http.StatusTooManyRequests || errCode(t, rec) != "mail.test_rate_limited" {
		t.Fatalf("rate limit: %d %s", rec.Code, rec.Body.String())
	}
	var audits int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'mail.test'`).Scan(&audits)
	if audits != 5 {
		t.Fatalf("mail.test audit rows: %d", audits)
	}

	// No provider configured: clear settings and send a test.
	clear := `{"primary":"","fallback_enabled":false,"digest_enabled":true,"recipients":["admin@example.com"],"retention_days":180,"language":"auto",` +
		`"smtp":{"host":"","port":587,"username":"","tls":"starttls","from":"","password":""},"resend":{"from":"","api_key":""}}`
	clear = withVersion(clear, "version", e.mailVersion(t, cookie))
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: clear}); rec.Code != 200 {
		t.Fatalf("clear settings: %d %s", rec.Code, rec.Body.String())
	}
	// Reset the rate limiter window for a deterministic result.
	e.s.mailTest.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	rec = e.do(req{method: "POST", path: "/api/mail/test", cookie: cookie, csrf: csrf, origin: origin, body: `{"recipient":"admin@example.com"}`})
	if rec.Code != 422 || errCode(t, rec) != "mail.not_configured" {
		t.Fatalf("not configured: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMailLogAndSiteNotificationsEndpoints(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	e.s.now = func() time.Time { return now }
	cookie, csrf := e.login()
	port, messages := startPlainSMTP(t)
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(mailSettingsBody(port, ""), "version", e.mailVersion(t, cookie))}); rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
	}
	siteID := e.createSite(cookie, csrf, "Mail Site", "mail.example.com")
	expires := now.AddDate(0, 0, 5).Format("2006-01-02")
	if _, err := e.s.db.W.Exec(`UPDATE sites SET expires_on = ? WHERE id = ?`, expires, siteID); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := e.s.mailer.PlanReminders(ctx)
	if err != nil || res.Events != 1 || res.Messages != 1 {
		t.Fatalf("plan: %+v %v", res, err)
	}
	var msgID int64
	if err := e.s.db.R.QueryRow(`SELECT id FROM mail_messages`).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.mailer.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if messages.Load() != 1 {
		t.Fatalf("smtp messages: %d", messages.Load())
	}

	rec := e.do(req{method: "GET", path: "/api/mail/log", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("log: %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Entries       []map[string]any `json:"entries"`
		RetentionDays int              `json:"retention_days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 1 || page.RetentionDays != 180 {
		t.Fatalf("log page: %+v", page)
	}
	entry := page.Entries[0]
	if entry["provider"] != "smtp" || entry["outcome"] != "accepted" || entry["message_state"] != "sent" ||
		entry["recipient"] != "admin@example.com" || entry["site_id"] != siteID || entry["site_name"] != "Mail Site" ||
		entry["threshold"] != "7" || entry["subject"] == "" {
		t.Fatalf("log entry: %+v", entry)
	}
	if _, ok := entry["started_at"]; !ok {
		t.Fatal("started_at missing")
	}

	for path, wantEntries := range map[string]int{
		"/api/mail/log?outcome=accepted":              1,
		"/api/mail/log?outcome=rejected":              0,
		"/api/mail/log?provider=smtp":                 1,
		"/api/mail/log?provider=resend":               0,
		"/api/mail/log?site=" + siteID:                1,
		"/api/mail/log?site=s_other":                  0,
		"/api/mail/log?limit=1&before=999":            1,
		"/api/mail/log?outcome=sending":               0,
		"/api/mail/log?q=ADMIN@":                      1,
		"/api/mail/log?q=%25nobody":                   0,
		"/api/mail/log?from=2000-01-01&to=2000-01-02": 0,
		"/api/mail/log?from=2000-01-01":               1,
	} {
		rec := e.do(req{method: "GET", path: path, cookie: cookie})
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		var p struct {
			Entries []map[string]any `json:"entries"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		if len(p.Entries) != wantEntries {
			t.Errorf("%s: entries=%d want %d", path, len(p.Entries), wantEntries)
		}
	}
	for _, path := range []string{"/api/mail/log?outcome=nope", "/api/mail/log?provider=nope", "/api/mail/log?cursor=x", "/api/mail/log?from=x"} {
		rec := e.do(req{method: "GET", path: path, cookie: cookie})
		if rec.Code != 422 || errCode(t, rec) != "mail.invalid_filter" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}

	// More attempts than a page: the cursor walks through all of them once.
	for i := 2; i <= 5; i++ {
		if _, err := e.s.db.W.Exec(`INSERT INTO mail_attempts (message_id, provider, attempt_no, started_at, outcome) VALUES (?, 'resend', ?, ?, 'accepted')`,
			msgID, i, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	var sizes []int
	for cursor := ""; ; {
		rec := e.do(req{method: "GET", path: "/api/mail/log?limit=2&cursor=" + cursor, cookie: cookie})
		var p struct {
			Entries    []map[string]any `json:"entries"`
			NextCursor string           `json:"next_cursor"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		sizes = append(sizes, len(p.Entries))
		if cursor = p.NextCursor; cursor == "" || len(sizes) > 5 {
			break
		}
	}
	if !slices.Equal(sizes, []int{2, 2, 1}) {
		t.Fatalf("pages: %v", sizes)
	}
	if _, err := e.s.db.W.Exec(`DELETE FROM mail_attempts WHERE attempt_no > 1`); err != nil {
		t.Fatal(err)
	}

	rec = e.do(req{method: "GET", path: "/api/sites/" + siteID + "/notifications", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("notifications: %d %s", rec.Code, rec.Body.String())
	}
	var notif struct {
		SiteID    string `json:"site_id"`
		ExpiresOn string `json:"expires_on"`
		DaysLeft  int    `json:"days_left"`
		Events    []struct {
			Threshold string `json:"threshold"`
			State     string `json:"state"`
			Messages  []struct {
				State    string `json:"state"`
				Attempts []struct {
					Outcome  string `json:"outcome"`
					Provider string `json:"provider"`
				} `json:"attempts"`
			} `json:"messages"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &notif); err != nil {
		t.Fatal(err)
	}
	if notif.SiteID != siteID || notif.ExpiresOn != expires || notif.DaysLeft != 5 || len(notif.Events) != 2 {
		t.Fatalf("notifications: %+v", notif)
	}
	var found bool
	for _, ev := range notif.Events {
		if ev.Threshold == "7" && ev.State == "pending" && len(ev.Messages) == 1 && ev.Messages[0].State == "sent" &&
			len(ev.Messages[0].Attempts) == 1 && ev.Messages[0].Attempts[0].Outcome == "accepted" {
			found = true
		}
	}
	if !found {
		t.Fatalf("7-day notification missing: %+v", notif)
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/s_missing/notifications", cookie: cookie}); rec.Code != 404 || errCode(t, rec) != "site.not_found" {
		t.Fatalf("missing site: %d %s", rec.Code, rec.Body.String())
	}
	_ = fmt.Sprint()
}

func TestSiteNotificationDaysAtClockBoundaries(t *testing.T) {
	t.Parallel()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		loc  *time.Location
		now  time.Time
	}{
		{"UTC day end 23:59:59", time.UTC, time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)},
		{"Berlin spring forward", berlin, time.Date(2026, 3, 29, 23, 59, 59, 0, berlin)},
		{"Berlin fall back", berlin, time.Date(2026, 10, 25, 23, 59, 59, 0, berlin)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnvWith(t, func(c *config.Config) { c.Location = tc.loc })
			now := tc.now
			e.s.now = func() time.Time { return now }
			cookie, csrf := e.login()
			siteID := e.createSite(cookie, csrf, "Clock", "clock.example.com")
			local := now.In(tc.loc)
			expires := time.Date(local.Year(), local.Month(), local.Day()+5, 0, 0, 0, 0, tc.loc).Format("2006-01-02")
			if _, err := e.s.db.W.Exec(`UPDATE sites SET expires_on = ? WHERE id = ?`, expires, siteID); err != nil {
				t.Fatal(err)
			}
			rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/notifications", cookie: cookie})
			var notif struct {
				ExpiresOn string `json:"expires_on"`
				DaysLeft  int    `json:"days_left"`
			}
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &notif) != nil {
				t.Fatalf("notifications: %d %s", rec.Code, rec.Body.String())
			}
			if notif.ExpiresOn != expires || notif.DaysLeft != 5 {
				t.Fatalf("notifications at %s: %+v, want expires %s and 5 days left", now, notif, expires)
			}
		})
	}
}
