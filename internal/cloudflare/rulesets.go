package cloudflare

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// RulesetRule is one rule of a Cloudflare ruleset. ActionParameters is decoded loosely so
// rules owned by the user (which may use any action shape) do not break reading a ruleset.
type RulesetRule struct {
	ID               string         `json:"id,omitempty"`
	Ref              string         `json:"ref,omitempty"`
	Action           string         `json:"action,omitempty"`
	ActionParameters map[string]any `json:"action_parameters,omitempty"`
	Expression       string         `json:"expression,omitempty"`
	Description      string         `json:"description,omitempty"`
	Enabled          *bool          `json:"enabled,omitempty"`
}

// Ruleset is a zone ruleset with its rules.
type Ruleset struct {
	ID          string        `json:"id"`
	Name        string        `json:"name,omitempty"`
	Description string        `json:"description,omitempty"`
	Kind        string        `json:"kind,omitempty"`
	Phase       string        `json:"phase,omitempty"`
	Version     string        `json:"version,omitempty"`
	Rules       []RulesetRule `json:"rules,omitempty"`
}

// ZoneSecurityLevel reads the zone's security_level setting: off, essentially_off, low,
// medium, high or under_attack.
func (c *Client) ZoneSecurityLevel(ctx context.Context, token, zoneID string) (string, error) {
	var res struct {
		Value string `json:"value"`
	}
	_, err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/settings/security_level", nil, nil, token, "ssl_read", &res)
	if err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(res.Value)), nil
}

// ListRulesets lists the zone's rulesets (without their rules), following cursor pagination.
func (c *Client) ListRulesets(ctx context.Context, token, zoneID string) ([]Ruleset, error) {
	out := []Ruleset{}
	cursor := ""
	for page := 0; page < 100; page++ {
		q := url.Values{"per_page": {"50"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var batch []Ruleset
		info, err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/rulesets", q, nil, token, "config_edit", &batch)
		if err != nil {
			return nil, err
		}
		out = append(out, batch...)
		if info == nil || info.Cursors.After == "" || info.Cursors.After == cursor || len(batch) == 0 {
			break
		}
		cursor = info.Cursors.After
	}
	return out, nil
}

// GetRuleset reads one zone ruleset including its rules.
func (c *Client) GetRuleset(ctx context.Context, token, zoneID, rulesetID string) (Ruleset, error) {
	var out Ruleset
	if !validRecordID(rulesetID) {
		return out, &Error{Code: CodeAPI, Detail: "invalid ruleset id"}
	}
	_, err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/rulesets/"+url.PathEscape(rulesetID), nil, nil, token, "config_edit", &out)
	return out, err
}

// CreateRuleset creates a zone phase entrypoint ruleset with the given rules.
func (c *Client) CreateRuleset(ctx context.Context, token, zoneID, name, phase string, rules []RulesetRule) (Ruleset, error) {
	var out Ruleset
	body := map[string]any{"name": name, "kind": "zone", "phase": phase, "rules": rules}
	_, err := c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/rulesets", nil, body, token, "config_edit", &out)
	return out, err
}

// AddRulesetRule adds one rule to an existing ruleset (the rest of the ruleset is untouched).
func (c *Client) AddRulesetRule(ctx context.Context, token, zoneID, rulesetID string, rule RulesetRule) (Ruleset, error) {
	var out Ruleset
	if !validRecordID(rulesetID) {
		return out, &Error{Code: CodeAPI, Detail: "invalid ruleset id"}
	}
	_, err := c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/rulesets/"+url.PathEscape(rulesetID)+"/rules", nil, rule, token, "config_edit", &out)
	return out, err
}

// UpdateRulesetRule replaces one rule in an existing ruleset (single-rule PATCH, never a full
// ruleset PUT).
func (c *Client) UpdateRulesetRule(ctx context.Context, token, zoneID, rulesetID, ruleID string, rule RulesetRule) (Ruleset, error) {
	var out Ruleset
	if !validRecordID(rulesetID) || !validRecordID(ruleID) {
		return out, &Error{Code: CodeAPI, Detail: "invalid ruleset or rule id"}
	}
	_, err := c.do(ctx, http.MethodPatch, "/zones/"+url.PathEscape(zoneID)+"/rulesets/"+url.PathEscape(rulesetID)+"/rules/"+url.PathEscape(ruleID), nil, rule, token, "config_edit", &out)
	return out, err
}

// DeleteRulesetRule deletes one rule from a ruleset (the rest of the ruleset is untouched).
func (c *Client) DeleteRulesetRule(ctx context.Context, token, zoneID, rulesetID, ruleID string) (Ruleset, error) {
	var out Ruleset
	if !validRecordID(rulesetID) || !validRecordID(ruleID) {
		return out, &Error{Code: CodeAPI, Detail: "invalid ruleset or rule id"}
	}
	_, err := c.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(zoneID)+"/rulesets/"+url.PathEscape(rulesetID)+"/rules/"+url.PathEscape(ruleID), nil, nil, token, "config_edit", &out)
	return out, err
}
