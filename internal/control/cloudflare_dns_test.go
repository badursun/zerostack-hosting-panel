package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

func cfDNSPreviewReq(t *testing.T, e *env, cookie *http.Cookie, siteID, domain string) (*httptest.ResponseRecorder, cfDNSPreview) {
	t.Helper()
	rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare/dns/preview?domain=" + url.QueryEscape(domain), cookie: cookie})
	var out cfDNSPreview
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("preview decode: %v (%s)", err, rec.Body.String())
		}
	}
	return rec, out
}

func siteWithDomains(t *testing.T, e *env, cookie *http.Cookie, csrf string, domains ...string) string {
	t.Helper()
	siteID := e.createSite(cookie, csrf, "DNS Site", domains[0])
	for _, d := range domains[1:] {
		if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 0)`, d, siteID); err != nil {
			t.Fatal(err)
		}
	}
	return siteID
}

func connectDNSAccount(t *testing.T, e *env, cookie *http.Cookie, csrf, token string) {
	t.Helper()
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"`+token+`"}`); rec.Code != 201 {
		t.Fatalf("connect account: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCloudflareDNSPreviewCreateApplyIsolation(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {
				{ID: "txt1", Type: "TXT", Name: "a.example.com", Content: "v=spf1"},
				{ID: "other1", Type: "A", Name: "other.example.com", Content: "192.0.2.99", TTL: 1},
			},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10, 192.0.2.20, 2001:db8::1"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "a.example.com", "www.example.com")
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")

	if rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare/dns/preview?domain=a.example.com"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated preview: %d", rec.Code)
	}
	rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare/dns/preview?domain=" + url.QueryEscape("A.Example.com."), cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var pv cfDNSPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &pv); err != nil {
		t.Fatal(err)
	}
	if pv.Domain != "a.example.com" || pv.Zone.ID != "z1" || !pv.HasChanges || len(pv.Current) != 0 || len(pv.Changes) != 3 || len(pv.Confirm) != 64 {
		t.Fatalf("preview: %+v", pv)
	}
	if len(pv.Desired) != 3 || pv.Desired[0].Type != "A" || pv.Desired[0].Content != "192.0.2.10" ||
		pv.Desired[1].Type != "A" || pv.Desired[1].Content != "192.0.2.20" || pv.Desired[2].Type != "AAAA" || pv.Desired[2].Content != "2001:db8::1" {
		t.Fatalf("desired: %+v", pv.Desired)
	}
	for _, ch := range pv.Changes {
		if ch.Op != "create" || ch.RecordID != "" || ch.Old != nil || ch.New == nil || ch.New.TTL != 1 || ch.New.Proxied {
			t.Fatalf("change: %+v", ch)
		}
	}
	// Explicit confirmation is required; a wrong token does not write.
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com"}`); r.Code != 422 || errCode(t, r) != cloudflare.CodeConfirmRequired {
		t.Fatalf("missing confirm: %d %s", r.Code, r.Body.String())
	}
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"deadbeef"}`); r.Code != 409 || errCode(t, r) != cloudflare.CodeDNSChanged {
		t.Fatalf("wrong confirm: %d %s", r.Code, r.Body.String())
	}
	if len(fake.dnsWriteLog()) != 0 {
		t.Fatal("rejected apply wrote to Cloudflare")
	}

	if _, err := e.s.db.W.Exec(`DELETE FROM jobs WHERE kind = 'proxy.reconcile'`); err != nil {
		t.Fatal(err)
	}
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 200 {
		t.Fatalf("apply: %d %s", r.Code, r.Body.String())
	}
	var reconcileJobs int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = 'proxy.reconcile' AND state = 'queued'`).Scan(&reconcileJobs)
	if reconcileJobs != 1 {
		t.Fatalf("successful apply did not request reconcile: %d", reconcileJobs)
	}
	var res cfDNSApplyResult
	if err := json.Unmarshal(r.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Changed || len(res.Applied) != 3 {
		t.Fatalf("apply result: %+v", res)
	}
	writes := fake.dnsWriteLog()
	if len(writes) != 3 {
		t.Fatalf("writes: %+v", writes)
	}
	for _, w := range writes {
		if w.Method != http.MethodPost || w.Zone != "z1" {
			t.Fatalf("write: %+v", w)
		}
	}
	fake.mu.Lock()
	recs := append([]fakeCFRecord(nil), fake.accounts["tok-valid"].records["z1"]...)
	fake.mu.Unlock()
	var aCount, aaaaCount int
	for _, rec := range recs {
		switch {
		case rec.Name == "a.example.com" && rec.Type == "A":
			aCount++
		case rec.Name == "a.example.com" && rec.Type == "AAAA":
			aaaaCount++
		}
	}
	if aCount != 2 || aaaaCount != 1 {
		t.Fatalf("created records: %+v", recs)
	}
	// TXT at the same name and A at another name were never touched.
	keep := map[string]bool{}
	for _, rec := range recs {
		if rec.ID == "txt1" || rec.ID == "other1" {
			keep[rec.ID] = true
		}
	}
	if !keep["txt1"] || !keep["other1"] {
		t.Fatalf("foreign/unrelated records changed: %+v", recs)
	}
	// Audit has the applied values and no token.
	var details string
	if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? AND result = 'ok'`, siteID).Scan(&details); err != nil {
		t.Fatalf("audit: %v", err)
	}
	for _, want := range []string{"192.0.2.10", "192.0.2.20", "2001:db8::1", `"op":"create"`} {
		if !strings.Contains(details, want) {
			t.Fatalf("audit details missing %q: %s", want, details)
		}
	}
	if strings.Contains(r.Body.String(), "tok-valid") || strings.Contains(e.logs.String(), "tok-valid") || strings.Contains(details, "tok-valid") {
		t.Fatal("token leaked")
	}

	// A second preview shows no changes; applying it is a silent no-op (no writes, no audit).
	_, pv2 := cfDNSPreviewReq(t, e, cookie, siteID, "a.example.com")
	if pv2.HasChanges || len(pv2.Changes) != 0 || pv2.Confirm == "" {
		t.Fatalf("second preview: %+v", pv2)
	}
	r = cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pv2.Confirm+`"}`)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"changed":false`) || !strings.Contains(r.Body.String(), `"applied":[]`) {
		t.Fatalf("noop apply: %d %s", r.Code, r.Body.String())
	}
	if len(fake.dnsWriteLog()) != 3 {
		t.Fatal("no-op apply wrote")
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = 'proxy.reconcile' AND state = 'queued'`).Scan(&reconcileJobs)
	if reconcileJobs != 1 {
		t.Fatalf("no-op apply requested reconcile: %d", reconcileJobs)
	}
	var audits int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ?`, siteID).Scan(&audits)
	if audits != 3 {
		t.Fatalf("no-op audited: %d", audits)
	}
}

func TestCloudflareDNSUpdateDeletePreservesOthers(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {
				{ID: "rA1", Type: "A", Name: "a.example.com", Content: "198.51.100.1", TTL: 300, Proxied: true},
				{ID: "rA2", Type: "A", Name: "a.example.com", Content: "198.51.100.2", TTL: 1},
				{ID: "txt1", Type: "TXT", Name: "a.example.com", Content: "v=spf1"},
				{ID: "other1", Type: "A", Name: "other.example.com", Content: "203.0.113.5", TTL: 1},
			},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "a.example.com")
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")

	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "a.example.com")
	if !pv.HasChanges || len(pv.Changes) != 2 || len(pv.Current) != 2 || len(pv.Desired) != 1 {
		t.Fatalf("preview: %+v", pv)
	}
	var up, del *cfDNSChange
	for i := range pv.Changes {
		switch pv.Changes[i].Op {
		case "update":
			up = &pv.Changes[i]
		case "delete":
			del = &pv.Changes[i]
		}
	}
	if up == nil || up.RecordID != "rA1" || up.Old.Content != "198.51.100.1" || up.New.Content != "192.0.2.10" ||
		up.Old.TTL != 300 || up.New.TTL != 300 || !up.Old.Proxied || !up.New.Proxied {
		t.Fatalf("update change: %+v", up)
	}
	if del == nil || del.RecordID != "rA2" || del.Old == nil || del.Old.Content != "198.51.100.2" {
		t.Fatalf("delete change: %+v", del)
	}
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 200 {
		t.Fatalf("apply: %d %s", r.Code, r.Body.String())
	}
	writes := fake.dnsWriteLog()
	if len(writes) != 2 || writes[0].Method != http.MethodPatch || writes[0].ID != "rA1" ||
		writes[1].Method != http.MethodDelete || writes[1].ID != "rA2" {
		t.Fatalf("writes: %+v", writes)
	}
	if len(writes[0].Body) != 1 || writes[0].Body["content"] != "192.0.2.10" {
		t.Fatalf("PATCH must send only content: %+v", writes[0].Body)
	}
	fake.mu.Lock()
	recs := append([]fakeCFRecord(nil), fake.accounts["tok-valid"].records["z1"]...)
	fake.mu.Unlock()
	for _, rec := range recs {
		if rec.ID == "rA1" && (rec.Content != "192.0.2.10" || rec.TTL != 300 || !rec.Proxied) {
			t.Fatalf("updated record lost attributes: %+v", rec)
		}
		if rec.ID == "rA2" {
			t.Fatal("stale A record not deleted")
		}
	}
	var details string
	if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? AND result = 'ok'`, siteID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"198.51.100.1", "192.0.2.10", "198.51.100.2", `"op":"update"`, `"op":"delete"`} {
		if !strings.Contains(details, want) {
			t.Fatalf("audit missing %q: %s", want, details)
		}
	}
}

func TestCloudflareDNSReplacesCNAMEWithoutTouchingOthers(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {
				{ID: "c1", Type: "CNAME", Name: "c.example.com", Content: "old.provider.example", TTL: 120},
				{ID: "ct", Type: "TXT", Name: "c.example.com", Content: "keep-me"},
				{ID: "other", Type: "A", Name: "other.example.com", Content: "203.0.113.5", TTL: 1},
			},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10, 192.0.2.20"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "c.example.com")
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")

	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "c.example.com")
	if len(pv.Changes) != 3 {
		t.Fatalf("changes: %+v", pv.Changes)
	}
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 200 {
		t.Fatalf("apply: %d %s", r.Code, r.Body.String())
	}
	// The CNAME must be deleted before the A records are created; the fake rejects
	// coexistence exactly like Cloudflare does.
	writes := fake.dnsWriteLog()
	if len(writes) != 3 || writes[0].Method != http.MethodDelete || writes[0].ID != "c1" ||
		writes[1].Method != http.MethodPost || writes[2].Method != http.MethodPost {
		t.Fatalf("write order: %+v", writes)
	}
	fake.mu.Lock()
	recs := append([]fakeCFRecord(nil), fake.accounts["tok-valid"].records["z1"]...)
	fake.mu.Unlock()
	var a int
	for _, rec := range recs {
		if rec.ID == "c1" {
			t.Fatal("CNAME not deleted")
		}
		if rec.Type == "A" && rec.Name == "c.example.com" {
			a++
		}
	}
	if a != 2 || len(recs) != 4 { // 2 new A + TXT + other
		t.Fatalf("records after apply: %+v", recs)
	}
	var details string
	_ = e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? AND result = 'ok'`, siteID).Scan(&details)
	for _, want := range []string{"old.provider.example", "192.0.2.10", "192.0.2.20"} {
		if !strings.Contains(details, want) {
			t.Fatalf("audit missing %q: %s", want, details)
		}
	}
}

func TestCloudflareDNSStalePreviewAndPartialFailure(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Content: "192.0.2.1", TTL: 1}},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "a.example.com")
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")

	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "a.example.com")
	if len(pv.Changes) != 1 || pv.Changes[0].Op != "update" {
		t.Fatalf("preview: %+v", pv.Changes)
	}
	// Someone changes the record between preview and apply.
	fake.mu.Lock()
	fake.accounts["tok-valid"].records["z1"][0].Content = "192.0.2.2"
	fake.mu.Unlock()
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 409 || errCode(t, r) != cloudflare.CodeDNSChanged {
		t.Fatalf("stale apply: %d %s", r.Code, r.Body.String())
	}
	if len(fake.dnsWriteLog()) != 0 {
		t.Fatal("stale apply wrote")
	}
	var auditDetails string
	var result string
	if err := e.s.db.R.QueryRow(`SELECT result, details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? ORDER BY id DESC LIMIT 1`, siteID).Scan(&result, &auditDetails); err != nil {
		t.Fatal(err)
	}
	if result != "failed" || !strings.Contains(auditDetails, cloudflare.CodeDNSChanged) {
		t.Fatalf("failed audit: %s %s", result, auditDetails)
	}
	// New preview reflects the new old value and applies.
	_, pv2 := cfDNSPreviewReq(t, e, cookie, siteID, "a.example.com")
	if len(pv2.Changes) != 1 || pv2.Changes[0].Old.Content != "192.0.2.2" || pv2.Changes[0].New.Content != "192.0.2.10" {
		t.Fatalf("new preview: %+v", pv2.Changes)
	}
	r = cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pv2.Confirm+`"}`)
	if r.Code != 200 {
		t.Fatalf("reapply: %d %s", r.Code, r.Body.String())
	}

	// Mid-apply failure: CNAME delete succeeds, first A create succeeds, second A create fails.
	fake.mu.Lock()
	acct := fake.accounts["tok-valid"]
	acct.records["z1"] = []fakeCFRecord{{ID: "c1", Type: "CNAME", Name: "c.example.com", Content: "old.example.net", TTL: 1}}
	fake.mu.Unlock()
	e.s.cfg.PublicIPs = "192.0.2.10, 192.0.2.20"
	siteC := siteWithDomains(t, e, cookie, csrf, "c.example.com")
	_, pv3 := cfDNSPreviewReq(t, e, cookie, siteC, "c.example.com")
	fake.mu.Lock()
	acct.dnsWriteFailAt = fake.dnsWriteCount + 3
	fake.mu.Unlock()
	r = cfPost(e, cookie, csrf, "/api/sites/"+siteC+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pv3.Confirm+`"}`)
	if r.Code != 502 || errCode(t, r) != cloudflare.CodeAPI {
		t.Fatalf("partial apply: %d %s", r.Code, r.Body.String())
	}
	fake.mu.Lock()
	acct.dnsWriteFailAt = 0
	recs := append([]fakeCFRecord(nil), acct.records["z1"]...)
	fake.mu.Unlock()
	var aCount int
	for _, rec := range recs {
		if rec.Type == "A" && rec.Name == "c.example.com" {
			aCount++
		}
		if rec.ID == "c1" {
			t.Fatal("CNAME should have been deleted before the failure")
		}
	}
	if aCount != 1 {
		t.Fatalf("partial state records: %+v", recs)
	}
	_ = e.s.db.R.QueryRow(`SELECT result, details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? ORDER BY id DESC LIMIT 1`, siteC).Scan(&result, &auditDetails)
	if result != "failed" || !strings.Contains(auditDetails, `"completed":2`) || !strings.Contains(auditDetails, cloudflare.CodeAPI) {
		t.Fatalf("partial audit: %s %s", result, auditDetails)
	}
	// Re-preview and retry completes the missing record.
	_, pv4 := cfDNSPreviewReq(t, e, cookie, siteC, "c.example.com")
	if len(pv4.Changes) != 1 || pv4.Changes[0].Op != "create" {
		t.Fatalf("retry preview: %+v", pv4.Changes)
	}
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteC+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pv4.Confirm+`"}`); r.Code != 200 {
		t.Fatalf("retry apply: %d %s", r.Code, r.Body.String())
	}
}

func TestCloudflareDNSErrorsAndPermissions(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}})
	fake.add("tok-noread", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}, missing: map[string]bool{"dns_read": true}})
	fake.add("tok-nowrite", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}, missing: map[string]bool{"dns_write": true}})
	fake.add("tok-nozone", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}, missing: map[string]bool{"zone_read": true}})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "a.example.com")

	previewCode := func(domain string) (int, string) {
		rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare/dns/preview?domain=" + url.QueryEscape(domain), cookie: cookie})
		return rec.Code, errCode(t, rec)
	}
	if code, ec := previewCode("a.example.com"); code != 422 || ec != cloudflare.CodeNotConfigured {
		t.Fatalf("not configured: %d %s", code, ec)
	}
	// Domain not owned by the site.
	if code, ec := previewCode("other.example.com"); code != 404 || ec != cloudflare.CodeDomainNotFound {
		t.Fatalf("foreign domain: %d %s", code, ec)
	}
	if code, ec := previewCode(""); code != 404 || ec != cloudflare.CodeDomainNotFound {
		t.Fatalf("empty domain: %d %s", code, ec)
	}
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	// No public IPs configured.
	e.s.cfg.PublicIPs = ""
	if code, ec := previewCode("a.example.com"); code != 422 || ec != cloudflare.CodeNoPublicIPs {
		t.Fatalf("no public IPs: %d %s", code, ec)
	}
	e.s.cfg.PublicIPs = "192.0.2.10"
	// Domain in no zone.
	siteNoZone := siteWithDomains(t, e, cookie, csrf, "unmatched.example.net")
	rec := e.do(req{method: "GET", path: "/api/sites/" + siteNoZone + "/cloudflare/dns/preview?domain=unmatched.example.net", cookie: cookie})
	if rec.Code != 422 || errCode(t, rec) != cloudflare.CodeNoZone {
		t.Fatalf("no zone: %d %s", rec.Code, rec.Body.String())
	}

	// Missing DNS:Read on preview; missing DNS:Write on apply.
	fake.mu.Lock()
	fake.accounts["tok-valid"].missing["dns_read"] = true
	fake.mu.Unlock()
	if code, ec := previewCode("a.example.com"); code != 422 || ec != cloudflare.CodeMissingPermission {
		t.Fatalf("missing dns_read: %d %s", code, ec)
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].missing["dns_read"] = false
	fake.mu.Unlock()
	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "a.example.com")
	fake.mu.Lock()
	fake.accounts["tok-valid"].missing["dns_write"] = true
	fake.mu.Unlock()
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 422 || errCode(t, r) != cloudflare.CodeMissingPermission || !strings.Contains(r.Body.String(), `"permission":"dns_write"`) {
		t.Fatalf("missing dns_write: %d %s", r.Code, r.Body.String())
	}
	if len(fake.dnsWriteLog()) != 0 {
		t.Fatal("write happened without permission")
	}
	// Rate limits are reported with the stable code and Retry-After on both endpoints.
	fake.mu.Lock()
	fake.accounts["tok-valid"].missing["dns_write"] = false
	fake.accounts["tok-valid"].dnsFail["z1"] = http.StatusTooManyRequests
	fake.mu.Unlock()
	rec = e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare/dns/preview?domain=a.example.com", cookie: cookie})
	if rec.Code != 429 || errCode(t, rec) != cloudflare.CodeRateLimited || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limited preview: %d %s", rec.Code, rec.Body.String())
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].dnsFail["z1"] = 0
	fake.mu.Unlock()
	_, pvRL := cfDNSPreviewReq(t, e, cookie, siteID, "a.example.com")
	fake.mu.Lock()
	fake.accounts["tok-valid"].dnsWriteStatus = http.StatusTooManyRequests
	fake.mu.Unlock()
	r = cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"a.example.com","confirm":"`+pvRL.Confirm+`"}`)
	if r.Code != 429 || errCode(t, r) != cloudflare.CodeRateLimited || r.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limited apply: %d %s", r.Code, r.Body.String())
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].dnsWriteStatus = 0
	fake.mu.Unlock()

	// Separate env for tokens with missing zone read / dns read.
	e2 := newCFEnv(t, fake)
	e2.s.cfg.PublicIPs = "192.0.2.10"
	cookie2, csrf2 := e2.login()
	site2 := siteWithDomains(t, e2, cookie2, csrf2, "a.example.com")
	connectDNSAccount(t, e2, cookie2, csrf2, "tok-nozone")
	rec = e2.do(req{method: "GET", path: "/api/sites/" + site2 + "/cloudflare/dns/preview?domain=a.example.com", cookie: cookie2})
	if rec.Code != 422 || errCode(t, rec) != cloudflare.CodeMissingPermission || !strings.Contains(rec.Body.String(), `"permission":"zone_read"`) {
		t.Fatalf("missing zone_read: %d %s", rec.Code, rec.Body.String())
	}
	e3 := newCFEnv(t, fake)
	e3.s.cfg.PublicIPs = "192.0.2.10"
	cookie3, csrf3 := e3.login()
	site3 := siteWithDomains(t, e3, cookie3, csrf3, "a.example.com")
	connectDNSAccount(t, e3, cookie3, csrf3, "tok-noread")
	rec = e3.do(req{method: "GET", path: "/api/sites/" + site3 + "/cloudflare/dns/preview?domain=a.example.com", cookie: cookie3})
	if rec.Code != 422 || errCode(t, rec) != cloudflare.CodeMissingPermission || !strings.Contains(rec.Body.String(), `"permission":"dns_read"`) {
		t.Fatalf("missing dns_read permission param: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCloudflareDNSRestoresCNAMEOnCreateFailure(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {{ID: "c1", Type: "CNAME", Name: "c.example.com", Content: "old.provider.example", TTL: 120, Proxied: true}},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "c.example.com")
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")

	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "c.example.com")
	if len(pv.Changes) != 2 {
		t.Fatalf("changes: %+v", pv.Changes)
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].dnsWriteFailAt = fake.dnsWriteCount + 2 // delete OK, first create fails
	fake.mu.Unlock()
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 502 || errCode(t, r) != cloudflare.CodeAPI {
		t.Fatalf("apply with failed create: %d %s", r.Code, r.Body.String())
	}
	writes := fake.dnsWriteLog()
	if len(writes) != 3 || writes[0].Method != http.MethodDelete || writes[0].ID != "c1" ||
		writes[1].Method != http.MethodPost || writes[1].Body["type"] != "A" ||
		writes[2].Method != http.MethodPost || writes[2].Body["type"] != "CNAME" ||
		writes[2].Body["content"] != "old.provider.example" || writes[2].Body["ttl"] != float64(120) || writes[2].Body["proxied"] != true {
		t.Fatalf("writes (delete, failed create, restore): %+v", writes)
	}
	fake.mu.Lock()
	acct := fake.accounts["tok-valid"]
	acct.dnsWriteFailAt = 0
	recs := append([]fakeCFRecord(nil), acct.records["z1"]...)
	fake.mu.Unlock()
	if len(recs) != 1 || recs[0].Type != "CNAME" || recs[0].Content != "old.provider.example" ||
		recs[0].TTL != 120 || !recs[0].Proxied {
		t.Fatalf("CNAME not restored: %+v", recs)
	}
	var result, details string
	if err := e.s.db.R.QueryRow(`SELECT result, details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? ORDER BY id DESC LIMIT 1`, siteID).Scan(&result, &details); err != nil {
		t.Fatal(err)
	}
	if result != "failed" || !strings.Contains(details, cloudflare.CodeAPI) || !strings.Contains(details, "old.provider.example") || !strings.Contains(details, `"completed":0`) {
		t.Fatalf("audit after restore: %s %s", result, details)
	}
	// The restored record has a new id, so the old preview token is stale; a new preview
	// creates the A record with proxying inherited from the CNAME.
	_, pv2 := cfDNSPreviewReq(t, e, cookie, siteID, "c.example.com")
	if len(pv2.Changes) != 2 || pv2.Desired[0].Proxied != true {
		t.Fatalf("preview after restore: %+v", pv2)
	}
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pv2.Confirm+`"}`); r.Code != 200 {
		t.Fatalf("retry apply: %d %s", r.Code, r.Body.String())
	}
}

func TestCloudflareDNSRestoreFailureReported(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {{ID: "c1", Type: "CNAME", Name: "c.example.com", Content: "old.provider.example", TTL: 1}},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	siteID := siteWithDomains(t, e, cookie, csrf, "c.example.com")
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "c.example.com")
	fake.mu.Lock()
	fake.accounts["tok-valid"].dnsWriteFailFrom = fake.dnsWriteCount + 2 // delete OK, create and restore fail
	fake.mu.Unlock()
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 502 || errCode(t, r) != cloudflare.CodeDNSRestoreFailed || !strings.Contains(r.Body.String(), `"cause":"cloudflare.api"`) {
		t.Fatalf("restore failure: %d %s", r.Code, r.Body.String())
	}
	var result, details string
	if err := e.s.db.R.QueryRow(`SELECT result, details FROM audit_log WHERE action = 'cloudflare.dns_apply' AND target = ? ORDER BY id DESC LIMIT 1`, siteID).Scan(&result, &details); err != nil {
		t.Fatal(err)
	}
	if result != "failed" || !strings.Contains(details, cloudflare.CodeDNSRestoreFailed) || !strings.Contains(details, "old.provider.example") {
		t.Fatalf("restore failure audit: %s %s", result, details)
	}
}

func TestCloudflareDNSNewRecordsFollowProxyAndParameter(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {
				{ID: "c1", Type: "CNAME", Name: "c.example.com", Content: "old.provider.example", TTL: 1, Proxied: true},
				{ID: "e1", Type: "A", Name: "e.example.com", Content: "192.0.2.10", TTL: 1, Proxied: false},
			},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10, 192.0.2.20"
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")
	siteC := siteWithDomains(t, e, cookie, csrf, "c.example.com")
	siteD := siteWithDomains(t, e, cookie, csrf, "d.example.com")
	siteE := siteWithDomains(t, e, cookie, csrf, "e.example.com")

	// A proxied CNAME at the name makes the replacement A records proxied too.
	_, pvC := cfDNSPreviewReq(t, e, cookie, siteC, "c.example.com")
	if len(pvC.Desired) != 2 || !pvC.Desired[0].Proxied || !pvC.Desired[1].Proxied {
		t.Fatalf("proxied inheritance desired: %+v", pvC.Desired)
	}
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteC+"/cloudflare/dns/apply", `{"domain":"c.example.com","confirm":"`+pvC.Confirm+`"}`); r.Code != 200 {
		t.Fatalf("apply c: %d %s", r.Code, r.Body.String())
	}
	fake.mu.Lock()
	for _, rec := range fake.accounts["tok-valid"].records["z1"] {
		if rec.Name == "c.example.com" && rec.Type == "A" && !rec.Proxied {
			fake.mu.Unlock()
			t.Fatalf("replacement record not proxied: %+v", rec)
		}
	}
	fake.mu.Unlock()

	// No records at all: the optional proxied parameter (preview and apply) is used.
	rec := e.do(req{method: "GET", path: "/api/sites/" + siteD + "/cloudflare/dns/preview?domain=d.example.com&proxied=maybe", cookie: cookie})
	if rec.Code != 422 || errCode(t, rec) != cloudflare.CodeDNSInvalidProxied {
		t.Fatalf("invalid proxied: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/sites/" + siteD + "/cloudflare/dns/preview?domain=d.example.com&proxied=true", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("preview d proxied: %d %s", rec.Code, rec.Body.String())
	}
	var pvD cfDNSPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &pvD); err != nil {
		t.Fatal(err)
	}
	if len(pvD.Desired) != 2 || !pvD.Desired[0].Proxied || !pvD.Desired[1].Proxied {
		t.Fatalf("requested proxied desired: %+v", pvD.Desired)
	}
	// The proxied choice is part of the confirmation token: apply must send the same value.
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteD+"/cloudflare/dns/apply", `{"domain":"d.example.com","confirm":"`+pvD.Confirm+`"}`); r.Code != 409 || errCode(t, r) != cloudflare.CodeDNSChanged {
		t.Fatalf("apply without matching proxied: %d %s", r.Code, r.Body.String())
	}
	if r := cfPost(e, cookie, csrf, "/api/sites/"+siteD+"/cloudflare/dns/apply", `{"domain":"d.example.com","proxied":true,"confirm":"`+pvD.Confirm+`"}`); r.Code != 200 {
		t.Fatalf("apply d: %d %s", r.Code, r.Body.String())
	}
	fake.mu.Lock()
	for _, rec := range fake.accounts["tok-valid"].records["z1"] {
		if rec.Name == "d.example.com" && rec.Type == "A" && !rec.Proxied {
			fake.mu.Unlock()
			t.Fatalf("requested proxied record not proxied: %+v", rec)
		}
	}
	fake.mu.Unlock()

	// Existing unproxied records win over a requested proxied=true for newly added IPs.
	rec = e.do(req{method: "GET", path: "/api/sites/" + siteE + "/cloudflare/dns/preview?domain=e.example.com&proxied=true", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("preview e: %d %s", rec.Code, rec.Body.String())
	}
	var pvE cfDNSPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &pvE); err != nil {
		t.Fatal(err)
	}
	if len(pvE.Desired) != 2 || pvE.Desired[0].Proxied || pvE.Desired[1].Proxied {
		t.Fatalf("existing unproxied should win: %+v", pvE.Desired)
	}
	if len(pvE.Changes) != 1 || pvE.Changes[0].Op != "create" || pvE.Changes[0].New.Proxied {
		t.Fatalf("existing unproxied change: %+v", pvE.Changes)
	}
}

func TestCloudflareDNSApplyIgnoresRequestCancellation(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}})
	e := newCFEnv(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	desired := cloudflare.DNSRecord{Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1}
	changes := []cfDNSChange{{Op: "create", Type: "A", Name: "a.example.com", New: &desired}}
	z := cfZoneRef{Zone: cloudflare.Zone{ID: "z1", Name: "example.com"}, AccountID: "cf_test", Token: "tok-valid"}
	applied, err := e.s.applyCFDNSChanges(ctx, z, changes)
	if err != nil || len(applied) != 1 {
		t.Fatalf("apply with cancelled request context: applied=%d err=%v", len(applied), err)
	}
	fake.mu.Lock()
	n := len(fake.accounts["tok-valid"].records["z1"])
	fake.mu.Unlock()
	if n != 1 {
		t.Fatalf("record not created after request cancellation: %d", n)
	}
}

func TestCloudflareDNSApprovedBeforeTheSiteExists(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %s", rec.Body.String())
	}
	preview := func(query string) *httptest.ResponseRecorder {
		return e.do(req{method: "GET", path: "/api/cloudflare/dns/preview?domain=" + query, cookie: cookie})
	}
	if rec := e.do(req{method: "GET", path: "/api/cloudflare/dns/preview?domain=new.example.com"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
	rec := preview("New.Example.com&proxied=true")
	var p cfDNSPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != http.StatusOK || p.Domain != "new.example.com" || len(p.Changes) != 1 || !p.Changes[0].New.Proxied {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	if rec := preview("new.example.org"); errCode(t, rec) != cloudflare.CodeNoZone {
		t.Fatalf("other zone: %s", rec.Body.String())
	}
	if rec := preview("not%20a%20domain"); rec.Code < 400 {
		t.Fatalf("invalid domain: %d", rec.Code)
	}
	// What was approved for the domain applies once its site exists.
	site := e.createSite(cookie, csrf, "New", "new.example.com")
	body := `{"domain":"new.example.com","proxied":true,"confirm":"` + p.Confirm + `"}`
	if rec := cfPost(e, cookie, csrf, "/api/sites/"+site+"/cloudflare/dns/apply", body); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"changed":true`) {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	if rec := preview("new.example.com"); errCode(t, rec) != "domain.taken" {
		t.Fatalf("taken domain: %s", rec.Body.String())
	}
}

// An apex site also answers www (a forwarding address): one confirmed change fixes both names,
// replacing a www CNAME that still points to the old server.
func TestCloudflareDNSFixesTheWWWTwinToo(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{
			"z1": {
				{ID: "old-apex", Type: "A", Name: "example.com", Content: "203.0.113.7", TTL: 1},
				{ID: "old-www", Type: "CNAME", Name: "www.example.com", Content: "old-server.example.net", TTL: 1},
				{ID: "mx", Type: "MX", Name: "example.com", Content: "mail.example.com"},
			},
		},
	})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	connectDNSAccount(t, e, cookie, csrf, "tok-valid")

	// Before the site exists, the preview already shows the www it will get.
	rec := e.do(req{method: "GET", path: "/api/cloudflare/dns/preview?domain=example.com&www=1", cookie: cookie})
	var before cfDNSPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &before); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("new-site preview: %d %s", rec.Code, rec.Body.String())
	}
	created := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "Apex", "domain": "example.com", "expires_on": "2030-01-01", "www": "1"},
		zipBytes(t, map[string]string{"index.html": "<h1>apex</h1>"}))
	var out struct {
		Site struct{ ID string } `json:"site"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &out); err != nil || out.Site.ID == "" {
		t.Fatalf("create: %s", created.Body.String())
	}
	siteID := out.Site.ID
	// The forwarding www is routed (and so gets its certificate) like every address.
	routes, err := e.s.desiredRoutes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) == 0 || routes[0].Site != siteID || strings.Join(routes[0].Domains, ",") != "example.com,www.example.com" {
		t.Fatalf("routes: %+v", routes)
	}
	_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "example.com")
	if pv.Confirm != before.Confirm {
		t.Fatal("the change approved before the site existed differs from the site's")
	}
	byName := map[string][]string{}
	for _, ch := range pv.Changes {
		byName[ch.Name] = append(byName[ch.Name], ch.Op+" "+ch.Type)
	}
	if strings.Join(byName["example.com"], ",") != "update A" || strings.Join(byName["www.example.com"], ",") != "create A,delete CNAME" {
		t.Fatalf("changes: %+v", byName)
	}
	// The plan is the same from the www address.
	if _, fromWWW := cfDNSPreviewReq(t, e, cookie, siteID, "www.example.com"); len(fromWWW.Changes) != 3 {
		t.Fatalf("www preview: %+v", fromWWW.Changes)
	}
	r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"example.com","confirm":"`+pv.Confirm+`"}`)
	if r.Code != 200 {
		t.Fatalf("apply: %d %s", r.Code, r.Body.String())
	}
	fake.mu.Lock()
	recs := append([]fakeCFRecord(nil), fake.accounts["tok-valid"].records["z1"]...)
	fake.mu.Unlock()
	got := map[string]string{}
	for _, rec := range recs {
		got[rec.Type+" "+rec.Name] = rec.Content
	}
	if len(recs) != 3 || got["A example.com"] != "192.0.2.10" || got["A www.example.com"] != "192.0.2.10" || got["MX example.com"] != "mail.example.com" {
		t.Fatalf("records after apply: %+v", recs)
	}
}

func TestDomainTwin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	e.createSite(cookie, csrf, "Taken", "www.example.org")
	twin := func(domain string) map[string]any {
		rec := e.do(req{method: "GET", path: "/api/domains/twin?domain=" + url.QueryEscape(domain), cookie: cookie})
		var out map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("twin %s: %d %s", domain, rec.Code, rec.Body.String())
		}
		return out
	}
	if got := twin("Example.com"); got["domain"] != "example.com" || got["twin"] != "www.example.com" || got["twin_free"] != true {
		t.Fatalf("apex: %v", got)
	}
	if got := twin("www.example.net"); got["twin"] != "example.net" || got["twin_free"] != true {
		t.Fatalf("www: %v", got)
	}
	if got := twin("example.org"); got["twin"] != "www.example.org" || got["twin_free"] != false {
		t.Fatalf("taken twin: %v", got)
	}
	if got := twin("shop.example.com"); got["twin"] != "" {
		t.Fatalf("subdomain: %v", got)
	}
	if got := twin("not a domain"); got["twin"] != "" || got["domain"] != "" {
		t.Fatalf("invalid: %v", got)
	}
	if rec := e.do(req{method: "GET", path: "/api/domains/twin?domain=example.com"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
}

// A site moved from another server: its apex already points here through Cloudflare's proxy,
// while www is still a CNAME to the old host. The plan keeps the apex record untouched and
// replaces only the www CNAME with this server's record, each name keeping its own proxy
// setting: a proxied CNAME becomes a proxied A, a DNS-only one stays DNS-only.
func TestCloudflareDNSMigratedSiteKeepsApexAndReplacesWWW(t *testing.T) {
	t.Parallel()
	for _, wwwProxied := range []bool{true, false} {
		fake := newFakeCloudflare(t)
		fake.add("tok-valid", &fakeCFAccount{
			zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
			records: map[string][]fakeCFRecord{
				"z1": {
					{ID: "apex", Type: "A", Name: "example.com", Content: "192.0.2.10", TTL: 1, Proxied: true},
					{ID: "www", Type: "CNAME", Name: "www.example.com", Content: "old-host.example.net", TTL: 1, Proxied: wwwProxied},
				},
			},
		})
		e := newCFEnv(t, fake)
		e.s.cfg.PublicIPs = "192.0.2.10"
		cookie, csrf := e.login()
		connectDNSAccount(t, e, cookie, csrf, "tok-valid")
		siteID := siteWithDomains(t, e, cookie, csrf, "example.com", "www.example.com")

		_, pv := cfDNSPreviewReq(t, e, cookie, siteID, "example.com")
		if len(pv.Changes) != 2 {
			t.Fatalf("www proxied=%v: changes: %+v", wwwProxied, pv.Changes)
		}
		del, add := pv.Changes[0], pv.Changes[1]
		if add.Op == "delete" {
			del, add = add, del
		}
		if del.Op != "delete" || del.RecordID != "www" || del.Type != "CNAME" ||
			add.Op != "create" || add.New == nil || add.New.Type != "A" || add.New.Name != "www.example.com" ||
			add.New.Content != "192.0.2.10" || add.New.Proxied != wwwProxied {
			t.Fatalf("www proxied=%v: changes: %+v / %+v", wwwProxied, del, add.New)
		}
		r := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/dns/apply", `{"domain":"example.com","confirm":"`+pv.Confirm+`"}`)
		if r.Code != 200 {
			t.Fatalf("apply: %d %s", r.Code, r.Body.String())
		}
		for _, w := range fake.dnsWriteLog() {
			if w.ID == "apex" {
				t.Fatalf("the apex record was written: %+v", w)
			}
		}
		fake.mu.Lock()
		recs := append([]fakeCFRecord(nil), fake.accounts["tok-valid"].records["z1"]...)
		fake.mu.Unlock()
		got := map[string]fakeCFRecord{}
		for _, rec := range recs {
			got[rec.Type+" "+rec.Name] = rec
		}
		apex, www := got["A example.com"], got["A www.example.com"]
		if len(recs) != 2 || apex.ID != "apex" || !apex.Proxied || www.Content != "192.0.2.10" || www.Proxied != wwwProxied {
			t.Fatalf("www proxied=%v: records after apply: %+v", wwwProxied, recs)
		}
	}
}
