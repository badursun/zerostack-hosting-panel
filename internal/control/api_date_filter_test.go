package control

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

// A date range is made of business days in ZEROSTACK_BUSINESS_TZ, both ends inclusive:
// 23:59:59 belongs to that day, 00:00:01 already belongs to the next one. The panel gets the
// zone from the session so its "today" and "Last 7 days" use the same day as the server.
func TestDateFiltersUseBusinessDayInclusive(t *testing.T) {
	t.Parallel()
	ist, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, func(c *config.Config) {
		c.Location = ist
		c.BusinessTZ = "Europe/Istanbul"
	})
	cookie, csrf := e.login()
	session := decodeBody(t, e.do(req{method: "GET", path: "/api/session", cookie: cookie}))
	if session["business_timezone"] != "Europe/Istanbul" {
		t.Fatalf("session business_timezone = %v", session["business_timezone"])
	}

	// Fixed moments around the business midnight. The year is far from the test runner's
	// clock so the sign-in/site audit rows at "now" cannot fall inside the ranges.
	late := time.Date(2030, 5, 10, 23, 59, 59, 0, ist)
	early := time.Date(2030, 5, 11, 0, 0, 1, 0, ist)
	recordAudit(t, e, late, "admin", "203.0.113.5", "site.create", "s_late", audit.OK, nil)
	recordAudit(t, e, early, "admin", "203.0.113.5", "site.create", "s_early", audit.OK, nil)

	siteID := e.createSite(cookie, csrf, "Clock", "clock.example.com")
	event, err := e.s.db.W.Exec(`INSERT INTO notification_events (site_id, period_expires_on, threshold, key, state, payload, created_at)
		VALUES (?, '2030-05-10', '7', ?, 'pending', '', ?)`, siteID, "renewal:"+siteID+":2030-05-10:7", late.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	eventID, _ := event.LastInsertId()
	message, err := e.s.db.W.Exec(`INSERT INTO mail_messages (event_id, recipient, subject, state, created_at, updated_at)
		VALUES (?, 'admin@example.com', 'Clock', 'sent', ?, ?)`, eventID, late.UnixMilli(), late.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	messageID, _ := message.LastInsertId()
	for no, at := range []time.Time{late, early} {
		if _, err := e.s.db.W.Exec(`INSERT INTO mail_attempts (message_id, provider, attempt_no, started_at, finished_at, outcome)
			VALUES (?, 'smtp', ?, ?, ?, 'accepted')`, messageID, no+1, at.UnixMilli(), at.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}

	auditTargets := func(query string) map[string]int {
		t.Helper()
		rec, body := auditGet(t, e, cookie, "/api/audit?limit=100&"+query)
		if rec.Code != http.StatusOK {
			t.Fatalf("audit %s: %d %s", query, rec.Code, rec.Body.String())
		}
		out := map[string]int{}
		entries, _ := body["entries"].([]any)
		for _, raw := range entries {
			entry := raw.(map[string]any)
			if target, ok := entry["target"].(string); ok {
				out[target]++
			}
		}
		return out
	}
	mailCount := func(query string) int {
		t.Helper()
		rec := e.do(req{method: "GET", path: "/api/mail/log?" + query, cookie: cookie})
		if rec.Code != http.StatusOK {
			t.Fatalf("mail %s: %d %s", query, rec.Code, rec.Body.String())
		}
		var page struct {
			Entries []map[string]any `json:"entries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return len(page.Entries)
	}

	for _, tc := range []struct {
		name, query string
		late, early int
	}{
		{"the day of 23:59:59 includes it", "from=2030-05-10&to=2030-05-10", 1, 0},
		{"the next day starts at 00:00:01", "from=2030-05-11&to=2030-05-11", 0, 1},
		{"both days include both ends", "from=2030-05-10&to=2030-05-11", 1, 1},
		{"to ends after 23:59:59", "to=2030-05-10", 1, 0},
		{"from starts before 00:00:01", "from=2030-05-11", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := auditTargets(tc.query)
			if got["s_late"] != tc.late || got["s_early"] != tc.early {
				t.Fatalf("audit %s: late=%d early=%d, want %d/%d", tc.query, got["s_late"], got["s_early"], tc.late, tc.early)
			}
			if n, want := mailCount(tc.query), tc.late+tc.early; n != want {
				t.Fatalf("mail %s: %d entries, want %d", tc.query, n, want)
			}
		})
	}
}
