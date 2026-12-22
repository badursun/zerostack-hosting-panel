package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestRulesetsClientRequestsAndPagination(t *testing.T) {
	f := &fakeCF{t: t}
	var pages []string
	f.handler = func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/rulesets":
			if r.URL.Query().Get("per_page") != "50" {
				t.Errorf("per_page: %s", r.URL.RawQuery)
			}
			cur := r.URL.Query().Get("cursor")
			pages = append(pages, cur)
			res := []map[string]any{{"id": "rs1", "name": "ZeroStack", "kind": "zone", "phase": "http_config_settings"}}
			next := ""
			if cur == "" {
				next = "page2"
			} else {
				res = []map[string]any{{"id": "rs2", "name": "Other", "kind": "zone", "phase": "http_request_firewall_custom"}}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": res,
				"result_info": map[string]any{"cursors": map[string]any{"after": next}}})
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/rulesets/rs1":
			writeCF(w, 200, true, nil, map[string]any{"id": "rs1", "kind": "zone", "phase": "http_config_settings",
				"rules": []map[string]any{{"id": "r-user", "ref": "user", "action": "set_config", "expression": "true", "enabled": true}}})
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/rulesets":
			if body["kind"] != "zone" || body["phase"] != "http_config_settings" {
				t.Errorf("create body: %+v", body)
			}
			writeCF(w, 200, true, nil, map[string]any{"id": "rs-new", "rules": []map[string]any{{"id": "r-1", "ref": "zs-attack-s_x"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/rulesets/rs1/rules":
			if body["ref"] != "zs-attack-s_x" || body["action"] != "set_config" {
				t.Errorf("add rule body: %+v", body)
			}
			writeCF(w, 200, true, nil, map[string]any{"id": "rs1", "rules": []map[string]any{{"id": "r-new", "ref": "zs-attack-s_x"}}})
		case r.Method == http.MethodPatch && r.URL.Path == "/zones/z1/rulesets/rs1/rules/r-1":
			if body["expression"] != `http.host eq "a.example.com"` || body["enabled"] != true {
				t.Errorf("update rule body: %+v", body)
			}
			writeCF(w, 200, true, nil, map[string]any{"id": "rs1", "rules": []map[string]any{{"id": "r-1", "ref": "zs-attack-s_x"}}})
		case r.Method == http.MethodDelete && r.URL.Path == "/zones/z1/rulesets/rs1/rules/r-1":
			writeCF(w, 200, true, nil, map[string]any{"id": "rs1", "rules": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/settings/security_level":
			writeCF(w, 200, true, nil, map[string]any{"id": "security_level", "value": "high"})
		default:
			writeCF(w, 405, false, []map[string]any{{"code": 10000, "message": "unexpected " + r.Method + " " + r.URL.Path}}, nil)
		}
	}
	c, _ := newClientFor(t, f)
	ctx := context.Background()
	list, err := c.ListRulesets(ctx, "tok", "z1")
	if err != nil || len(list) != 2 || list[1].ID != "rs2" || strings.Join(pages, ",") != ",page2" {
		t.Fatalf("list: %+v pages=%v err=%v", list, pages, err)
	}
	rs, err := c.GetRuleset(ctx, "tok", "z1", "rs1")
	if err != nil || len(rs.Rules) != 1 || rs.Rules[0].Ref != "user" {
		t.Fatalf("get: %+v %v", rs, err)
	}
	if _, err := c.CreateRuleset(ctx, "tok", "z1", "ZeroStack", "http_config_settings", []RulesetRule{{Action: "set_config"}}); err != nil {
		t.Fatal(err)
	}
	enabled := true
	rule := RulesetRule{Ref: "zs-attack-s_x", Action: "set_config", Expression: `http.host eq "a.example.com"`, Enabled: &enabled,
		ActionParameters: map[string]any{"security_level": "under_attack"}}
	if out, err := c.AddRulesetRule(ctx, "tok", "z1", "rs1", rule); err != nil || out.Rules[0].ID != "r-new" {
		t.Fatalf("add: %+v %v", out, err)
	}
	if _, err := c.UpdateRulesetRule(ctx, "tok", "z1", "rs1", "r-1", rule); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DeleteRulesetRule(ctx, "tok", "z1", "rs1", "r-1"); err != nil {
		t.Fatal(err)
	}
	if lvl, err := c.ZoneSecurityLevel(ctx, "tok", "z1"); err != nil || lvl != "high" {
		t.Fatalf("security level: %q %v", lvl, err)
	}
	// Invalid ids never reach the API; missing permission uses config_edit.
	before := len(f.requests())
	if _, err := c.UpdateRulesetRule(ctx, "tok", "z1", "../x", "r-1", rule); CodeOf(err) == "" {
		t.Fatalf("bad ruleset id accepted: %v", err)
	}
	if len(f.requests()) != before {
		t.Fatal("invalid id reached API")
	}
	deny := &fakeCF{t: t}
	deny.handler = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeCF(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Config Rules"}}, nil)
	}
	c2, _ := newClientFor(t, deny)
	_, err = c2.ListRulesets(ctx, "tok", "z1")
	var ce *Error
	if CodeOf(err) != CodeMissingPermission || !asError(err, &ce) || ce.Params["permission"] != "config_edit" {
		t.Fatalf("missing config_edit: %v", err)
	}
}

func TestBotManagementClientAndPlans(t *testing.T) {
	f := &fakeCF{t: t}
	f.handler = func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/bot_management":
			writeCF(w, 200, true, nil, map[string]any{"fight_mode": false, "using_latest_model": true})
		case r.Method == http.MethodPut && r.URL.Path == "/zones/z1/bot_management":
			if body["fight_mode"] != true {
				t.Errorf("bot put body: %+v", body)
			}
			writeCF(w, 200, true, nil, map[string]any{"fight_mode": true})
		default:
			writeCF(w, 405, false, []map[string]any{{"code": 10000, "message": "unexpected"}}, nil)
		}
	}
	c, _ := newClientFor(t, f)
	ctx := context.Background()
	cfg, err := c.GetBotManagement(ctx, "tok", "z1")
	if err != nil || cfg["fight_mode"] != false || BotPlanOf(cfg) != BotPlanFree {
		t.Fatalf("get bot: %+v %v", cfg, err)
	}
	out, err := c.PutBotManagement(ctx, "tok", "z1", map[string]any{"fight_mode": true})
	if err != nil || out["fight_mode"] != true {
		t.Fatalf("put bot: %+v %v", out, err)
	}
	for cfg, want := range map[string]map[string]any{
		BotPlanPro:          {"sbfm_definitely_automated": "allow", "fight_mode": false},
		BotPlanBusiness:     {"sbfm_definitely_automated": "allow", "sbfm_likely_automated": "allow"},
		BotPlanEnterpriseBM: {"auto_update_model": false, "sbfm_definitely_automated": "allow"},
		BotPlanUnknown:      {"enable_js": false},
	} {
		if got := BotPlanOf(want); got != cfg {
			t.Errorf("BotPlanOf(%v) = %q want %q", want, got, cfg)
		}
	}
	deny := &fakeCF{t: t}
	deny.handler = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeCF(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Bot Management"}}, nil)
	}
	c2, _ := newClientFor(t, deny)
	_, err = c2.GetBotManagement(ctx, "tok", "z1")
	var ce *Error
	if CodeOf(err) != CodeMissingPermission || !asError(err, &ce) || ce.Params["permission"] != "bot_edit" {
		t.Fatalf("missing bot_edit: %v", err)
	}
}
