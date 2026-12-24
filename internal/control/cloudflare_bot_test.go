package control

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

func botPreview(t *testing.T, e *env, cookie *http.Cookie, csrf, siteID string, enabled bool) (*httptest.ResponseRecorder, cfBotPreview) {
	t.Helper()
	body := `{"enabled":false}`
	if enabled {
		body = `{"enabled":true}`
	}
	rec := cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/bot/preview", body)
	var out cfBotPreview
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return rec, out
}

func botApplyRec(e *env, cookie *http.Cookie, csrf, siteID string, enabled bool, confirm string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"enabled": enabled, "confirm": confirm})
	return cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/bot/apply", string(body))
}

func TestCloudflareBotFreeEnableDisableAndImpact(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones:   []cloudflare.Zone{{ID: "z1", Name: "webs.test"}},
		records: map[string][]fakeCFRecord{"z1": {{ID: "r1", Type: "A", Name: "a.webs.test", Proxied: true}}},
		bot: map[string]map[string]any{"z1": {
			"fight_mode":               false,
			"ai_bots_protection":       "disabled",
			"using_latest_model":       true,
			"stale_zone_configuration": map[string]any{"fight_mode": false},
		}},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Bot", "a.webs.test")
	otherInZone := e.createSite(cookie, csrf, "Second", "b.webs.test")
	e.createSite(cookie, csrf, "Elsewhere", "c.other.org")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`)

	v := getProtection(t, e, cookie, siteID)
	if !v.Bot.Available || v.Bot.Plan != cloudflare.BotPlanFree || v.Bot.Enabled || v.Bot.ManagedByUs || v.Bot.EnabledExternally {
		t.Fatalf("initial bot status: %+v", v.Bot)
	}
	if v.Bot.PanelAffected || len(v.Bot.ZoneSites) != 2 {
		t.Fatalf("impact: %+v", v.Bot)
	}
	seen := map[string]bool{}
	for _, s := range v.Bot.ZoneSites {
		seen[s.ID] = true
	}
	if !seen[siteID] || !seen[otherInZone] {
		t.Fatalf("zone sites: %+v", v.Bot.ZoneSites)
	}

	rec, pv := botPreview(t, e, cookie, csrf, siteID, true)
	if rec.Code != 200 || !pv.Enabled || pv.CurrentEnabled || !pv.Available || pv.ManagedByUs || pv.EnabledExternally {
		t.Fatalf("preview: %d %+v", rec.Code, pv)
	}
	if len(pv.Changes) != 1 || pv.Changes[0].Field != "fight_mode" || pv.Changes[0].Old != false || pv.Changes[0].New != true || len(pv.Skipped) != 0 || len(pv.Confirm) != 64 {
		t.Fatalf("preview changes: %+v", pv)
	}
	if len(fake.protectionWrites()) != 0 {
		t.Fatal("preview wrote to Cloudflare")
	}
	if r := botApplyRec(e, cookie, csrf, siteID, true, "wrong"); r.Code != 409 || errCode(t, r) != cloudflare.CodeProtectionChanged {
		t.Fatalf("wrong confirm: %d %s", r.Code, r.Body.String())
	}
	if r := botApplyRec(e, cookie, csrf, siteID, true, ""); r.Code != 422 || errCode(t, r) != cloudflare.CodeConfirmRequired {
		t.Fatalf("missing confirm: %d %s", r.Code, r.Body.String())
	}
	if len(fake.protectionWrites()) != 0 {
		t.Fatal("rejected apply wrote")
	}

	r := botApplyRec(e, cookie, csrf, siteID, true, pv.Confirm)
	if r.Code != 200 {
		t.Fatalf("apply enable: %d %s", r.Code, r.Body.String())
	}
	var applied cfBotApplyResult
	if err := json.Unmarshal(r.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if !applied.Requested || !applied.Enabled || !applied.Changed || !applied.ManagedByUs || applied.EnabledExternally {
		t.Fatalf("apply enable result: %+v", applied)
	}
	writes := fake.protectionWrites()
	if len(writes) != 1 || writes[0].Method != http.MethodPut || writes[0].Path != "/zones/z1/bot_management" {
		t.Fatalf("bot writes: %+v", writes)
	}
	if _, bad := writes[0].Body["using_latest_model"]; bad {
		t.Fatal("read-only field sent")
	}
	if _, bad := writes[0].Body["stale_zone_configuration"]; bad {
		t.Fatal("read-only field sent")
	}
	fake.mu.Lock()
	cfg := acct.bot["z1"]
	fake.mu.Unlock()
	if cfg["fight_mode"] != true || cfg["ai_bots_protection"] != "disabled" {
		t.Fatalf("stored bot config: %+v", cfg)
	}
	v = getProtection(t, e, cookie, siteID)
	if !v.Bot.Enabled || !v.Bot.ManagedByUs || v.Bot.EnabledExternally || v.Bot.EnabledAt == 0 {
		t.Fatalf("enabled bot status: %+v", v.Bot)
	}
	var details string
	if err := e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.bot' AND target = ? AND result = 'ok' ORDER BY id DESC LIMIT 1`, siteID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"fight_mode", "z1", "true", "false"} {
		if !strings.Contains(details, want) {
			t.Fatalf("bot audit missing %q: %s", want, details)
		}
	}

	rec, pv = botPreview(t, e, cookie, csrf, siteID, false)
	if rec.Code != 200 || !pv.ManagedByUs || len(pv.Changes) != 1 || pv.Changes[0].Field != "fight_mode" || pv.Changes[0].Old != true || pv.Changes[0].New != false {
		t.Fatalf("preview disable: %d %+v", rec.Code, pv)
	}
	r = botApplyRec(e, cookie, csrf, siteID, false, pv.Confirm)
	if r.Code != 200 {
		t.Fatalf("apply disable: %d %s", r.Code, r.Body.String())
	}
	if err := json.Unmarshal(r.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Requested || applied.Enabled || !applied.Changed || applied.ManagedByUs {
		t.Fatalf("apply disable result: %+v", applied)
	}
	fake.mu.Lock()
	cfg = acct.bot["z1"]
	fake.mu.Unlock()
	if cfg["fight_mode"] != false || cfg["ai_bots_protection"] != "disabled" {
		t.Fatalf("restored bot config: %+v", cfg)
	}
	var snap int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM cloudflare_bot_protection WHERE zone_id = 'z1'`).Scan(&snap)
	if snap != 0 {
		t.Fatalf("snapshot not removed: %d", snap)
	}
}

func TestCloudflareBotBusinessSnapshotRestoresOnlyUntouchedFields(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones:   []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{"z1": {{ID: "r1", Type: "A", Name: "a.example.com", Proxied: true}}},
		bot: map[string]map[string]any{"z1": {
			"sbfm_definitely_automated":       "allow",
			"sbfm_likely_automated":           "allow",
			"sbfm_verified_bots":              "allow",
			"sbfm_static_resource_protection": false,
			"enable_js":                       false,
			"optimize_wordpress":              false,
			"ai_bots_protection":              "disabled",
			"using_latest_model":              true,
		}},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Biz", "a.example.com")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`)

	v := getProtection(t, e, cookie, siteID)
	if !v.Bot.Available || v.Bot.Plan != cloudflare.BotPlanBusiness || !v.Bot.PanelAffected {
		t.Fatalf("business status: %+v", v.Bot)
	}
	_, pv := botPreview(t, e, cookie, csrf, siteID, true)
	if pv.Plan != cloudflare.BotPlanBusiness || len(pv.Changes) != 4 {
		t.Fatalf("business preview: %+v", pv)
	}
	for _, ch := range pv.Changes {
		if ch.Field == "sbfm_verified_bots" || ch.Field == "optimize_wordpress" {
			t.Fatalf("unexpected field change: %+v", ch)
		}
	}
	r := botApplyRec(e, cookie, csrf, siteID, true, pv.Confirm)
	if r.Code != 200 {
		t.Fatalf("apply business enable: %d %s", r.Code, r.Body.String())
	}
	fake.mu.Lock()
	cfg := acct.bot["z1"]
	if cfg["sbfm_definitely_automated"] != "managed_challenge" || cfg["sbfm_likely_automated"] != "managed_challenge" ||
		cfg["sbfm_static_resource_protection"] != true || cfg["enable_js"] != true || cfg["optimize_wordpress"] != false {
		fake.mu.Unlock()
		t.Fatalf("enabled config: %+v", cfg)
	}
	// The user changes one of the fields ZeroStack wrote, directly in Cloudflare.
	cfg["sbfm_definitely_automated"] = "block"
	fake.mu.Unlock()

	rec, pv2 := botPreview(t, e, cookie, csrf, siteID, false)
	if rec.Code != 200 {
		t.Fatalf("disable preview: %d", rec.Code)
	}
	if len(pv2.Skipped) != 1 || pv2.Skipped[0].Field != "sbfm_definitely_automated" || pv2.Skipped[0].Current != "block" || pv2.Skipped[0].RestoreTo != "allow" {
		t.Fatalf("skipped fields: %+v", pv2.Skipped)
	}
	if len(pv2.Changes) != 3 {
		t.Fatalf("restore changes: %+v", pv2.Changes)
	}
	r = botApplyRec(e, cookie, csrf, siteID, false, pv2.Confirm)
	if r.Code != 200 {
		t.Fatalf("apply business disable: %d %s", r.Code, r.Body.String())
	}
	var applied cfBotApplyResult
	_ = json.Unmarshal(r.Body.Bytes(), &applied)
	// The field the user changed (block) is still active, so protection remains on.
	if applied.Requested || !applied.Enabled || applied.ManagedByUs || !applied.Changed || len(applied.Skipped) != 1 {
		t.Fatalf("business disable result: %+v", applied)
	}
	fake.mu.Lock()
	cfg = acct.bot["z1"]
	fake.mu.Unlock()
	if cfg["sbfm_definitely_automated"] != "block" || cfg["sbfm_likely_automated"] != "allow" ||
		cfg["sbfm_static_resource_protection"] != false || cfg["enable_js"] != false || cfg["optimize_wordpress"] != false {
		t.Fatalf("restored config: %+v", cfg)
	}
	var details string
	_ = e.s.db.R.QueryRow(`SELECT details FROM audit_log WHERE action = 'cloudflare.bot' AND target = ? AND result = 'ok' ORDER BY id DESC LIMIT 1`, siteID).Scan(&details)
	if !strings.Contains(details, "sbfm_definitely_automated") || !strings.Contains(details, "skipped") {
		t.Fatalf("skip not audited: %s", details)
	}
}

func TestCloudflareBotAlreadyEnabledExternallyAndEnterprise(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	ext := &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		bot:   map[string]map[string]any{"z1": {"fight_mode": true}},
	}
	fake.add("tok-ext", ext)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Ext", "a.example.com")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-ext"}`)

	v := getProtection(t, e, cookie, siteID)
	if !v.Bot.Enabled || v.Bot.ManagedByUs || !v.Bot.EnabledExternally {
		t.Fatalf("external status: %+v", v.Bot)
	}
	if rec, _ := botPreview(t, e, cookie, csrf, siteID, false); rec.Code != 409 {
		t.Fatalf("disable external: %d", rec.Code)
	} else {
	}
	rec, pv := botPreview(t, e, cookie, csrf, siteID, true)
	if rec.Code != 200 || len(pv.Changes) != 0 || !pv.EnabledExternally {
		t.Fatalf("enable external preview: %d %+v", rec.Code, pv)
	}
	r := botApplyRec(e, cookie, csrf, siteID, true, pv.Confirm)
	if r.Code != 200 {
		t.Fatalf("apply external enable: %d %s", r.Code, r.Body.String())
	}
	if len(fake.protectionWrites()) != 0 {
		t.Fatal("external enable wrote")
	}

	fake.mu.Lock()
	fake.accounts["tok-ext"].bot["z1"] = map[string]any{
		"auto_update_model": false, "bm_cookie_enabled": true, "suppress_session_score": false,
		"sbfm_definitely_automated": "allow", "sbfm_likely_automated": "allow", "sbfm_verified_bots": "allow",
		"sbfm_static_resource_protection": false, "enable_js": false,
	}
	fake.mu.Unlock()
	v = getProtection(t, e, cookie, siteID)
	if v.Bot.Available || v.Bot.Reason != cloudflare.CodeBotUnsupported || v.Bot.Plan != cloudflare.BotPlanEnterpriseBM {
		t.Fatalf("enterprise status: %+v", v.Bot)
	}
	if rec, _ := botPreview(t, e, cookie, csrf, siteID, true); rec.Code != 422 {
		t.Fatalf("enterprise preview: %d", rec.Code)
	} else {
	}
}

func TestCloudflareBotFingerprintStaleAndMissingPermission(t *testing.T) {
	t.Parallel()
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		bot:   map[string]map[string]any{"z1": {"fight_mode": false, "ai_bots_protection": "disabled"}},
	}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Stale", "a.example.com")
	cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`)
	_, pv := botPreview(t, e, cookie, csrf, siteID, true)
	fake.mu.Lock()
	acct.bot["z1"]["ai_bots_protection"] = "block"
	fake.mu.Unlock()
	if r := botApplyRec(e, cookie, csrf, siteID, true, pv.Confirm); r.Code != 409 || errCode(t, r) != cloudflare.CodeProtectionChanged {
		t.Fatalf("stale bot apply: %d %s", r.Code, r.Body.String())
	}
	if len(fake.protectionWrites()) != 0 {
		t.Fatal("stale bot apply wrote")
	}
	// A new site in the zone changes the displayed impact, so the old confirmation is stale too.
	fake.mu.Lock()
	acct.bot["z1"]["ai_bots_protection"] = "disabled"
	fake.mu.Unlock()
	_, pvSite := botPreview(t, e, cookie, csrf, siteID, true)
	e.createSite(cookie, csrf, "New Zone Site", "b.example.com")
	if r := botApplyRec(e, cookie, csrf, siteID, true, pvSite.Confirm); r.Code != 409 || errCode(t, r) != cloudflare.CodeProtectionChanged {
		t.Fatalf("stale impact apply: %d %s", r.Code, r.Body.String())
	}
	if len(fake.protectionWrites()) != 0 {
		t.Fatal("stale impact apply wrote")
	}

	fake.mu.Lock()
	fake.accounts["tok-valid"].missing["bot_edit"] = true
	fake.mu.Unlock()
	v := getProtection(t, e, cookie, siteID)
	if v.Bot.Available || v.Bot.Reason != cloudflare.CodeMissingPermission || v.Bot.MissingPermission != "bot_edit" {
		t.Fatalf("missing bot permission: %+v", v.Bot)
	}
	if len(v.OptionalMissingPermissions) != 1 || v.OptionalMissingPermissions[0] != "bot_edit" {
		t.Fatalf("optional list: %v", v.OptionalMissingPermissions)
	}
	if rec, _ := botPreview(t, e, cookie, csrf, siteID, true); rec.Code != 422 {
		t.Fatalf("missing bot permission preview: %d", rec.Code)
	} else {
	}
}
