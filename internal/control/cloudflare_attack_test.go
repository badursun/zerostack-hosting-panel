package control

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

func getProtection(t *testing.T, e *env, cookie *http.Cookie, siteID string) cfProtectionView {
	t.Helper()
	rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare/protection", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("protection: %d %s", rec.Code, rec.Body.String())
	}
	var v cfProtectionView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func setAttack(t *testing.T, e *env, cookie *http.Cookie, csrf, siteID string, enabled bool) *cfAttackStatus {
	t.Helper()
	body := `{"enabled":false}`
	if enabled {
		body = `{"enabled":true}`
	}
	rec := e.do(req{method: "PUT", path: "/api/sites/" + siteID + "/cloudflare/attack", cookie: cookie, csrf: csrf, origin: origin, body: body})
	if rec.Code != 200 {
		t.Fatalf("attack enabled=%v: %d %s", enabled, rec.Code, rec.Body.String())
	}
	var v cfAttackStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func fakeRuleExpressions(acct *fakeCFAccount, zone string) []string {
	out := []string{}
	for _, rs := range acct.rulesets[zone] {
		if rs["phase"] != "http_config_settings" {
			continue
		}
		rules, _ := rs["rules"].([]map[string]any)
		for _, r := range rules {
			if s, ok := r["expression"].(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func TestCloudflareAttackEnableDisableLifecycle(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones:          []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		securityLevels: map[string]string{"z1": "high"},
		records: map[string][]fakeCFRecord{
			"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Proxied: true}, {ID: "r2", Type: "A", Name: "www.example.com", Proxied: true}},
		},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Attack", "a.example.com")
	if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('www.example.com', ?, 0)`, siteID); err != nil {
		t.Fatal(err)
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}

	v := getProtection(t, e, cookie, siteID)
	if !v.Configured || !v.Attack.Available || v.Attack.Enabled || v.Attack.Effective || len(v.Attack.Zones) != 1 {
		t.Fatalf("initial protection: %+v", v)
	}
	z := v.Attack.Zones[0]
	if z.ZoneID != "z1" || z.Enabled || z.Effective || z.ZoneSecurityLevel != "high" || len(z.Domains) != 2 {
		t.Fatalf("initial attack zone: %+v", z)
	}
	for _, d := range z.Domains {
		if d.Proxied == nil || !*d.Proxied {
			t.Fatalf("domain proxied missing: %+v", d)
		}
	}

	enabled := setAttack(t, e, cookie, csrf, siteID, true)
	if !enabled.Available || !enabled.Enabled || !enabled.Effective || len(enabled.Zones) != 1 {
		t.Fatalf("enabled status: %+v", enabled)
	}
	ez := enabled.Zones[0]
	if !ez.Enabled || !ez.Effective || ez.OldSecurityLevel != "high" || ez.ZoneSecurityLevel != "high" || ez.EnabledAt == 0 {
		t.Fatalf("enabled zone: %+v", ez)
	}
	if _, err := e.s.db.R.Exec(`SELECT 1`); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	rulesets := acct.rulesets["z1"]
	if len(rulesets) != 1 || rulesets[0]["phase"] != "http_config_settings" {
		fake.mu.Unlock()
		t.Fatalf("rulesets: %+v", rulesets)
	}
	rules, _ := rulesets[0]["rules"].([]map[string]any)
	if len(rules) != 1 || rules[0]["ref"] != cfAttackRef(siteID) || rules[0]["action"] != "set_config" {
		fake.mu.Unlock()
		t.Fatalf("rules: %+v", rules)
	}
	ap, _ := rules[0]["action_parameters"].(map[string]any)
	if ap["security_level"] != "under_attack" {
		fake.mu.Unlock()
		t.Fatalf("action params: %+v", rules[0])
	}
	expr, _ := rules[0]["expression"].(string)
	if !strings.Contains(expr, `http.host eq "a.example.com"`) || !strings.Contains(expr, `http.host eq "www.example.com"`) {
		fake.mu.Unlock()
		t.Fatalf("expression: %q", expr)
	}
	fake.mu.Unlock()
	for _, w := range fake.protectionWrites() {
		if w.Method == http.MethodPut && strings.HasSuffix(w.Path, "/rulesets/"+func() string { fake.mu.Lock(); defer fake.mu.Unlock(); return acct.rulesets["z1"][0]["id"].(string) }()) {
			t.Fatalf("full ruleset PUT used: %+v", w)
		}
		if strings.HasSuffix(w.Path, "/settings/security_level") {
			t.Fatalf("zone-wide security_level changed: %+v", w)
		}
	}
	var auditDetails string
	if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.attack' AND target = ? AND result = 'ok' ORDER BY id DESC LIMIT 1`, siteID).Scan(&auditDetails); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"under_attack", "high", "created", "a.example.com"} {
		if !strings.Contains(auditDetails, want) {
			t.Fatalf("audit details missing %q: %s", want, auditDetails)
		}
	}

	disabled := setAttack(t, e, cookie, csrf, siteID, false)
	if disabled.Enabled || disabled.Effective || len(disabled.Zones) != 1 || disabled.Zones[0].Enabled {
		t.Fatalf("disabled status: %+v", disabled)
	}
	fake.mu.Lock()
	rules, _ = acct.rulesets["z1"][0]["rules"].([]map[string]any)
	fake.mu.Unlock()
	if len(rules) != 0 {
		t.Fatalf("our rule not removed: %+v", rules)
	}
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM site_cloudflare_attack WHERE site_id = ?`, siteID).Scan(&n)
	if n != 0 {
		t.Fatalf("stored attack rows left: %d", n)
	}
	if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.attack' AND target = ? AND result = 'ok' ORDER BY id DESC LIMIT 1`, siteID).Scan(&auditDetails); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"removed", "under_attack", "high"} {
		if !strings.Contains(auditDetails, want) {
			t.Fatalf("disable audit missing %q: %s", want, auditDetails)
		}
	}
}

func TestCloudflareAttackKeepsUserRulesAndCreatesMissingRuleset(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones:          []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		securityLevels: map[string]string{"z1": "medium"},
		records:        map[string][]fakeCFRecord{"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Proxied: true}}},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Keep", "a.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d", rec.Code)
	}
	// Existing user rule in the http_config_settings phase.
	fake.mu.Lock()
	acct.rulesets["z1"] = []map[string]any{{
		"id": "rs-user", "name": "User rules", "kind": "zone", "phase": "http_config_settings", "version": "1",
		"rules": []map[string]any{{"id": "rule-user", "ref": "my-rule", "action": "set_config",
			"expression": `http.host eq "landing.example.com"`, "description": "user rule",
			"action_parameters": map[string]any{"security_level": "off"}, "enabled": true}},
	}}
	fake.mu.Unlock()
	setAttack(t, e, cookie, csrf, siteID, true)
	writes := fake.protectionWrites()
	if len(writes) != 1 || writes[0].Method != http.MethodPost || writes[0].Path != "/zones/z1/rulesets/rs-user/rules" {
		t.Fatalf("expected single-rule add, got %+v", writes)
	}
	fake.mu.Lock()
	rules, _ := acct.rulesets["z1"][0]["rules"].([]map[string]any)
	fake.mu.Unlock()
	if len(rules) != 2 {
		t.Fatalf("user rule lost/duplicate: %+v", rules)
	}
	foundUser := false
	for _, r := range rules {
		if r["ref"] == "my-rule" && r["id"] == "rule-user" {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatalf("user rule changed: %+v", rules)
	}
	setAttack(t, e, cookie, csrf, siteID, false)
	writes = fake.protectionWrites()
	last := writes[len(writes)-1]
	if last.Method != http.MethodDelete || !strings.HasPrefix(last.Path, "/zones/z1/rulesets/rs-user/rules/") {
		t.Fatalf("expected single-rule delete, got %+v", last)
	}
	fake.mu.Lock()
	rules, _ = acct.rulesets["z1"][0]["rules"].([]map[string]any)
	fake.mu.Unlock()
	if len(rules) != 1 || rules[0]["ref"] != "my-rule" {
		t.Fatalf("user rule damaged by disable: %+v", rules)
	}

	// Ruleset absent: create the phase entrypoint ruleset with our rule.
	fake.mu.Lock()
	acct.rulesets["z1"] = nil
	fake.mu.Unlock()
	setAttack(t, e, cookie, csrf, siteID, true)
	writes = fake.protectionWrites()
	last = writes[len(writes)-1]
	if last.Method != http.MethodPost || last.Path != "/zones/z1/rulesets" {
		t.Fatalf("expected phase ruleset create, got %+v", last)
	}
	if last.Body["kind"] != "zone" || last.Body["phase"] != "http_config_settings" {
		t.Fatalf("ruleset body: %+v", last.Body)
	}
	fake.mu.Lock()
	rulesets := acct.rulesets["z1"]
	fake.mu.Unlock()
	if len(rulesets) != 1 {
		t.Fatalf("ruleset not stored: %+v", rulesets)
	}
}

func TestCloudflareAttackProxyOffIsIneffectiveAndManualDeleteShowsOff(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones:          []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		securityLevels: map[string]string{"z1": "medium"},
		records:        map[string][]fakeCFRecord{"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Proxied: false}}},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Off", "a.example.com")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`)
	st := setAttack(t, e, cookie, csrf, siteID, true)
	if !st.Enabled || st.Effective || st.Zones[0].Effective {
		t.Fatalf("unproxied host must be ineffective: %+v", st)
	}
	if p := st.Zones[0].Domains[0].Proxied; p == nil || *p {
		t.Fatalf("proxied flag: %+v", st.Zones[0].Domains[0])
	}
	// The user deletes our rule directly in Cloudflare: the status is off.
	fake.mu.Lock()
	acct.rulesets["z1"][0]["rules"] = []map[string]any{}
	fake.mu.Unlock()
	v := getProtection(t, e, cookie, siteID)
	if v.Attack.Enabled || v.Attack.Effective || v.Attack.Zones[0].Enabled || v.Attack.Zones[0].EnabledAt != 0 {
		t.Fatalf("manually deleted rule still shown enabled: %+v", v.Attack)
	}
	// A later domain change must not recreate the rule the user deleted.
	rec := e.do(req{method: "PATCH", path: "/api/sites/" + siteID, cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"domains":[{"name":"a.example.com","primary":true},{"name":"www.example.com","primary":false}]}`, "details_version", e.siteDetailsVersion(t, cookie, siteID))})
	if rec.Code != 200 {
		t.Fatalf("domain update: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	rulesLeft := len(acct.rulesets["z1"][0]["rules"].([]map[string]any))
	fake.mu.Unlock()
	if rulesLeft != 0 {
		t.Fatalf("sync recreated a manually deleted rule: %d", rulesLeft)
	}
	// Disabling again succeeds and clears the stored row.
	setAttack(t, e, cookie, csrf, siteID, false)
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM site_cloudflare_attack WHERE site_id = ?`, siteID).Scan(&n)
	if n != 0 {
		t.Fatalf("stored row not cleared: %d", n)
	}
}

func TestCloudflareAttackSyncOnDomainChangeAndSiteDelete(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones:          []cloudflare.Zone{{ID: "z1", Name: "example.com"}, {ID: "z2", Name: "other.test"}},
		securityLevels: map[string]string{"z1": "high", "z2": "low"},
		records: map[string][]fakeCFRecord{
			"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Proxied: true}, {ID: "r2", Type: "A", Name: "b.example.com", Proxied: true}},
			"z2": {{ID: "r3", Type: "A", Name: "c.other.test", Proxied: true}},
		},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()
	siteID := e.createSite(cookie, csrf, "Sync", "a.example.com")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`)
	setAttack(t, e, cookie, csrf, siteID, true)

	// Domain added in the same zone: the rule expression is updated.
	rec := e.do(req{method: "PATCH", path: "/api/sites/" + siteID, cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"domains":[{"name":"a.example.com","primary":true},{"name":"b.example.com","primary":false}]}`, "details_version", e.siteDetailsVersion(t, cookie, siteID))})
	if rec.Code != 200 {
		t.Fatalf("domain update: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	exprs := fakeRuleExpressions(acct, "z1")
	fake.mu.Unlock()
	if len(exprs) != 1 || !strings.Contains(exprs[0], "b.example.com") {
		t.Fatalf("rule not updated after domain add: %v", exprs)
	}
	var rowDomains string
	if err := e.s.db.R.QueryRow(`SELECT domains FROM site_cloudflare_attack WHERE site_id = ? AND zone_id = 'z1'`, siteID).Scan(&rowDomains); err != nil || !strings.Contains(rowDomains, "b.example.com") {
		t.Fatalf("stored domains: %q %v", rowDomains, err)
	}
	var sysAudit string
	if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.attack' AND actor = 'system' AND result = 'ok' ORDER BY id DESC LIMIT 1`).Scan(&sysAudit); err != nil || !strings.Contains(sysAudit, "updated") {
		t.Fatalf("sync audit: %q %v", sysAudit, err)
	}

	// Domain moved to another zone: old rule removed, new zone rule created.
	rec = e.do(req{method: "PATCH", path: "/api/sites/" + siteID, cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"domains":[{"name":"a.example.com","primary":true},{"name":"c.other.test","primary":false}]}`, "details_version", e.siteDetailsVersion(t, cookie, siteID))})
	if rec.Code != 200 {
		t.Fatalf("domain move: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	z1Exprs := fakeRuleExpressions(acct, "z1")
	z2Exprs := fakeRuleExpressions(acct, "z2")
	fake.mu.Unlock()
	if len(z1Exprs) != 1 || strings.Contains(z1Exprs[0], "c.other.test") || !strings.Contains(z1Exprs[0], "a.example.com") {
		t.Fatalf("z1 expression after move: %v", z1Exprs)
	}
	if len(z2Exprs) != 1 || !strings.Contains(z2Exprs[0], "c.other.test") {
		t.Fatalf("z2 rule not created: %v", z2Exprs)
	}

	// Deleting the site removes its rule (site must be suspended first).
	rec = e.do(req{method: "POST", path: "/api/sites/" + siteID + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`})
	if rec.Code != 200 {
		t.Fatalf("suspend: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "DELETE", path: "/api/sites/" + siteID, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Sync"}`})
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	z1Exprs = fakeRuleExpressions(acct, "z1")
	z2Exprs = fakeRuleExpressions(acct, "z2")
	fake.mu.Unlock()
	if len(z1Exprs) != 0 || len(z2Exprs) != 0 {
		t.Fatalf("rules left after site delete: z1=%v z2=%v", z1Exprs, z2Exprs)
	}
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM site_cloudflare_attack WHERE site_id = ?`, siteID).Scan(&n)
	if n != 0 {
		t.Fatalf("attack rows left after delete: %d", n)
	}
}

func TestCloudflareAttackPermissionMissingAndValidation(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	fake.add("tok-limited", &fakeCFAccount{
		zones:          []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		securityLevels: map[string]string{"z1": "medium"},
		records:        map[string][]fakeCFRecord{"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Proxied: true}}},
		missing:        map[string]bool{"config_edit": true},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Limited", "a.example.com")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-limited"}`)

	v := getProtection(t, e, cookie, siteID)
	if v.Attack.Available || v.Attack.Reason != cloudflare.CodeMissingPermission || v.Attack.MissingPermission != "config_edit" {
		t.Fatalf("attack missing permission status: %+v", v.Attack)
	}
	if len(v.OptionalMissingPermissions) != 1 || v.OptionalMissingPermissions[0] != "config_edit" {
		t.Fatalf("optional permissions: %v", v.OptionalMissingPermissions)
	}
	// Existing required permissions list must not include the optional ones.
	if rec := e.do(req{method: "GET", path: "/api/sites/" + siteID + "/cloudflare", cookie: cookie}); rec.Code != 200 {
		t.Fatalf("site status: %d %s", rec.Code, rec.Body.String())
	} else if strings.Contains(rec.Body.String(), "config_edit") || strings.Contains(rec.Body.String(), "bot_edit") {
		t.Fatalf("optional permission leaked into missing_permissions: %s", rec.Body.String())
	}
	rec := e.do(req{method: "PUT", path: "/api/sites/" + siteID + "/cloudflare/attack", cookie: cookie, csrf: csrf, origin: origin, body: `{"enabled":true}`})
	if rec.Code != 422 || errCode(t, rec) != cloudflare.CodeMissingPermission || !strings.Contains(rec.Body.String(), `"permission":"config_edit"`) {
		t.Fatalf("enable without permission: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + siteID + "/cloudflare/attack", cookie: cookie, csrf: csrf, origin: origin, body: `{}`}); rec.Code != 422 || errCode(t, rec) != "cloudflare.settings_invalid" {
		t.Fatalf("missing enabled: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + siteID + "/cloudflare/attack", cookie: cookie, csrf: csrf, body: `{"enabled":true}`}); rec.Code != 403 {
		t.Fatalf("csrf/origin required: %d", rec.Code)
	}
}

// An account that does not answer must not look like a site that left its zone.
func TestCloudflareAttackStaysWhileCloudflareIsAway(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Attacked", "attacked.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %s", rec.Body.String())
	}
	setAttack(t, e, cookie, csrf, site, true)
	if got := fakeRuleExpressions(acct, "z1"); len(got) != 1 {
		t.Fatalf("rule: %v", got)
	}
	payload, _ := json.Marshal(cfPurgePayload{SiteID: site})
	acct.zonesFail = 500
	if err := e.s.cfAttackSyncJob(context.Background(), payload); err == nil {
		t.Fatal("the sync did not ask for another try")
	}
	acct.zonesFail = 0
	if got := fakeRuleExpressions(acct, "z1"); len(got) != 1 {
		t.Fatalf("the protection was removed: %v", got)
	}
	if v := getProtection(t, e, cookie, site); !v.Attack.Enabled || v.Attack.Partial {
		t.Fatalf("status: %+v", v.Attack)
	}
}
