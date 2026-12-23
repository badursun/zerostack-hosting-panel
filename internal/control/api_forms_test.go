package control

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFormsPanelAPIAndTestMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	authed := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body}
	}
	siteID := createZipSite(t, e, cookie, csrf, "Forms Site", "forms.example.com", map[string]string{
		"index.html": "<!doctype html><html><body><form data-zerostack-form></form></body></html>",
	})
	if rec := e.do(authed("PATCH", "/api/sites/"+siteID, withVersion(`{"owner_email":"owner@example.com"}`, "details_version", e.siteDetailsVersion(t, cookie, siteID)))); rec.Code != 200 {
		t.Fatalf("owner email: %d %s", rec.Code, rec.Body.String())
	}

	// Defaults: forms off, settings defaults, counts zero, empty lists not null.
	// Forms paths do not exist on the panel host.
	if rec := e.do(req{method: "GET", path: "/_zerostack/form/token"}); rec.Code != http.StatusNotFound {
		t.Fatalf("panel host answered a forms path: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.do(authed("GET", "/api/sites/"+siteID+"/forms", ""))
	if rec.Code != 200 {
		t.Fatalf("get forms: %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Enabled  bool            `json:"enabled"`
		State    string          `json:"state"`
		Owner    string          `json:"owner_email"`
		Settings json.RawMessage `json:"settings"`
		Counts   map[string]int  `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Enabled || view.State != "off" || view.Owner != "owner@example.com" {
		t.Fatalf("default forms view: %s", rec.Body.String())
	}
	var defaults struct {
		Recipients    []string `json:"recipients"`
		Subject       string   `json:"subject"`
		RetentionDays int      `json:"retention_days"`
		MailsPerHour  int      `json:"mails_per_hour"`
	}
	_ = json.Unmarshal(view.Settings, &defaults)
	if defaults.Subject != "New message from {site}" || defaults.RetentionDays != 30 || defaults.MailsPerHour != 10 || defaults.Recipients == nil {
		t.Fatalf("default settings: %s", view.Settings)
	}
	for _, k := range []string{"waiting", "failed", "quarantine", "sent_30d", "trapped_30d"} {
		if _, ok := view.Counts[k]; !ok {
			t.Fatalf("missing count %s: %v", k, view.Counts)
		}
	}

	// No mail configured yet: enabled but state no_mail.
	rec = e.do(authed("PUT", "/api/sites/"+siteID+"/forms", withVersion(`{"enabled":true,"settings":{"recipients":["extra@example.com"],"subject":"Contact from {site}","thanks_path":"/thanks","retention_days":7,"mails_per_hour":5}}`, "version", e.formsVersion(t, cookie, siteID))))
	if rec.Code != 200 {
		t.Fatalf("put forms: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Enabled || view.State != "no_mail" {
		t.Fatalf("enabled without mail: %s", rec.Body.String())
	}
	// Flat settings input is accepted too.
	rec = e.do(authed("PUT", "/api/sites/"+siteID+"/forms", withVersion(`{"enabled":true,"recipients":["extra@example.com"],"subject":"Contact from {site}","thanks_path":"/thanks","retention_days":7,"mails_per_hour":5}`, "version", e.formsVersion(t, cookie, siteID))))
	if rec.Code != 200 {
		t.Fatalf("flat put forms: %d %s", rec.Code, rec.Body.String())
	}

	// Validation errors are stable codes.
	for body, code := range map[string]string{
		`{"settings":{"recipients":["bad"]}}`: "forms.invalid_recipient",
		`{"settings":{"recipients":["a@example.com","b@example.com","c@example.com","d@example.com","e@example.com","f@example.com"]}}`: "forms.too_many_recipients",
		`{"settings":{"retention_days":3}}`:               "forms.invalid_retention",
		`{"settings":{"mails_per_hour":61}}`:              "forms.invalid_mails_per_hour",
		`{"settings":{"thanks_path":"//evil.example/x"}}`: "forms.invalid_thanks_path",
		`{"settings":{"subject":"x\r\nBcc: y"}}`:          "forms.invalid_subject",
	} {
		rec = e.do(authed("PUT", "/api/sites/"+siteID+"/forms", withVersion(body, "version", e.formsVersion(t, cookie, siteID))))
		if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != code {
			t.Fatalf("want %s: %d %s", code, rec.Code, rec.Body.String())
		}
	}

	// Configure SMTP; the mail settings API includes the global form limits.
	port, _ := startPlainSMTP(t)
	if rec = e.do(authed("PUT", "/api/mail/settings", withVersion(mailSettingsBody(port, ""), "version", e.mailVersion(t, cookie)))); rec.Code != 200 {
		t.Fatalf("mail settings: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"form_mails_per_hour":60`) || !strings.Contains(rec.Body.String(), `"form_mails_per_day":500`) {
		t.Fatalf("mail limits missing: %s", rec.Body.String())
	}
	rec = e.do(authed("GET", "/api/sites/"+siteID+"/forms", ""))
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.State != "ready" {
		t.Fatalf("state with mail: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"turnstile_secret_set":false`) || !strings.Contains(rec.Body.String(), `"extra@example.com"`) {
		t.Fatalf("settings view: %s", rec.Body.String())
	}

	// Test message goes through storage and the mail engine.
	rec = e.do(authed("POST", "/api/sites/"+siteID+"/forms/test", `{}`))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"sent"`) {
		t.Fatalf("test message: %d %s", rec.Code, rec.Body.String())
	}
	var counts struct {
		Sent30d int `json:"sent_30d"`
	}
	rec = e.do(authed("GET", "/api/sites/"+siteID+"/forms", ""))
	var countsWrap struct {
		Counts struct {
			Sent30d int `json:"sent_30d"`
		} `json:"counts"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &countsWrap)
	counts.Sent30d = countsWrap.Counts.Sent30d
	if counts.Sent30d != 1 {
		t.Fatalf("sent_30d = %d", counts.Sent30d)
	}
	// List has no text; detail has it.
	rec = e.do(authed("GET", "/api/sites/"+siteID+"/forms/messages?state=sent", ""))
	if rec.Code != 200 {
		t.Fatalf("list messages: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "This is a test message") {
		t.Fatalf("list contains message text: %s", rec.Body.String())
	}
	var list struct {
		Messages   []map[string]any `json:"messages"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Messages) != 1 {
		t.Fatalf("messages list: %s (%v)", rec.Body.String(), err)
	}
	mid := int64(list.Messages[0]["id"].(float64))
	rec = e.do(authed("GET", "/api/sites/"+siteID+"/forms/messages/"+strconv.FormatInt(mid, 10), ""))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "This is a test message from the forms panel.") {
		t.Fatalf("message detail: %d %s", rec.Code, rec.Body.String())
	}

	// Test endpoint is limited to 5 a minute.
	for i := 0; i < 4; i++ {
		if rec = e.do(authed("POST", "/api/sites/"+siteID+"/forms/test", `{}`)); rec.Code != 200 {
			t.Fatalf("test call %d: %d %s", i+2, rec.Code, rec.Body.String())
		}
	}
	rec = e.do(authed("POST", "/api/sites/"+siteID+"/forms/test", `{}`))
	if rec.Code != http.StatusTooManyRequests || errCode(t, rec) != "forms.test_rate_limited" {
		t.Fatalf("6th test call: %d %s", rec.Code, rec.Body.String())
	}

	// Delete one and delete by state.
	if rec = e.do(authed("DELETE", "/api/sites/"+siteID+"/forms/messages/"+strconv.FormatInt(mid, 10), "")); rec.Code != 200 {
		t.Fatalf("delete message: %d %s", rec.Code, rec.Body.String())
	}
	if rec = e.do(authed("GET", "/api/sites/"+siteID+"/forms/messages/"+strconv.FormatInt(mid, 10), "")); rec.Code != http.StatusNotFound || errCode(t, rec) != "forms.message_not_found" {
		t.Fatalf("deleted message detail: %d %s", rec.Code, rec.Body.String())
	}
	if rec = e.do(authed("POST", "/api/sites/"+siteID+"/forms/messages/delete", `{"state":"waiting"}`)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deleted"`) {
		t.Fatalf("bulk delete: %d %s", rec.Code, rec.Body.String())
	}

	// Summary lists a site with failed messages, and one whose quarantine fills (20/hour).
	ctx := context.Background()
	now := time.Now().UnixMilli()
	if _, err := e.s.forms.Store().W.ExecContext(ctx, `INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash)
		VALUES (?, ?, 'failed', x'', 1, 'ip')`, siteID, now); err != nil {
		t.Fatal(err)
	}
	rec = e.do(authed("GET", "/api/forms/summary", ""))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"site_id":"`+siteID+`"`) {
		t.Fatalf("summary failed: %d %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < 20; i++ {
		if _, err := e.s.forms.Store().W.ExecContext(ctx, `INSERT INTO form_messages (site_id, received_at, state, reason, fields_enc, size, ip_hash)
			VALUES (?, ?, 'quarantine', 'links', x'', 1, 'ip')`, siteID, now+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	rec = e.do(authed("GET", "/api/forms/summary", ""))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"filling":true`) {
		t.Fatalf("summary filling: %d %s", rec.Code, rec.Body.String())
	}

	// Message text never reaches the audit log; the audit has the actions.
	var auditLeak int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE details LIKE '%This is a test message%'`).Scan(&auditLeak)
	if auditLeak != 0 {
		t.Fatal("message text leaked into the audit log")
	}
	for _, action := range []string{"forms.update", "forms.test", "forms.message.open", "forms.message.delete"} {
		var n int
		_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ?`, action).Scan(&n)
		if n == 0 {
			t.Errorf("audit missing %s", action)
		}
	}

	// State reasons: no_recipient, no_route, no_mail.
	rec = e.do(authed("PUT", "/api/sites/"+siteID+"/forms", withVersion(`{"enabled":true,"settings":{"recipients":[],"subject":"Contact from {site}","thanks_path":"","retention_days":30,"mails_per_hour":5}}`, "version", e.formsVersion(t, cookie, siteID))))
	if rec.Code != 200 {
		t.Fatalf("clear recipients: %d %s", rec.Code, rec.Body.String())
	}
	if rec = e.do(authed("PATCH", "/api/sites/"+siteID, withVersion(`{"owner_email":""}`, "details_version", e.siteDetailsVersion(t, cookie, siteID)))); rec.Code != 200 {
		t.Fatalf("clear owner: %d %s", rec.Code, rec.Body.String())
	}
	if body := e.do(authed("GET", "/api/sites/"+siteID+"/forms", "")).Body.String(); !strings.Contains(body, `"state":"no_recipient"`) {
		t.Fatalf("no_recipient: %s", body)
	}
	if err := e.s.pub.SetState(ctx, siteID, "suspended"); err != nil {
		t.Fatal(err)
	}
	if body := e.do(authed("GET", "/api/sites/"+siteID+"/forms", "")).Body.String(); !strings.Contains(body, `"state":"no_route"`) {
		t.Fatalf("no_route: %s", body)
	}
	if err := e.s.pub.SetState(ctx, siteID, "active"); err != nil {
		t.Fatal(err)
	}
	if rec = e.do(authed("PATCH", "/api/sites/"+siteID, withVersion(`{"owner_email":"owner@example.com"}`, "details_version", e.siteDetailsVersion(t, cookie, siteID)))); rec.Code != 200 {
		t.Fatalf("restore owner: %d %s", rec.Code, rec.Body.String())
	}
	if rec = e.do(authed("DELETE", "/api/mail/services/smtp", withVersion("{}", "version", e.mailVersion(t, cookie)))); rec.Code != 200 {
		t.Fatalf("remove smtp: %d %s", rec.Code, rec.Body.String())
	}
	if body := e.do(authed("GET", "/api/sites/"+siteID+"/forms", "")).Body.String(); !strings.Contains(body, `"state":"no_mail"`) {
		t.Fatalf("no_mail: %s", body)
	}
}
