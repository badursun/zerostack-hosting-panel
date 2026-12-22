package cloudflare

import (
	"context"
	"net/http"
	"net/url"
)

// Bot management plan shapes returned by GET/PUT /zones/{zone_id}/bot_management.
const (
	BotPlanFree         = "free"          // Bot Fight Mode (fight_mode)
	BotPlanPro          = "pro"           // Super Bot Fight Mode, Pro fields
	BotPlanBusiness     = "business"      // Super Bot Fight Mode, Business fields
	BotPlanEnterpriseBM = "enterprise_bm" // Bot Management subscription (not toggleable)
	BotPlanUnknown      = "unknown"
)

// BotPlanOf classifies a raw bot_management configuration by its plan-specific fields.
func BotPlanOf(cfg map[string]any) string {
	for _, k := range []string{"auto_update_model", "bm_cookie_enabled", "suppress_session_score"} {
		if _, ok := cfg[k]; ok {
			return BotPlanEnterpriseBM
		}
	}
	if _, ok := cfg["sbfm_likely_automated"]; ok {
		return BotPlanBusiness
	}
	if _, ok := cfg["sbfm_definitely_automated"]; ok {
		return BotPlanPro
	}
	if _, ok := cfg["fight_mode"]; ok {
		return BotPlanFree
	}
	return BotPlanUnknown
}

// GetBotManagement returns the raw zone bot management configuration (its shape depends on
// the zone's plan).
func (c *Client) GetBotManagement(ctx context.Context, token, zoneID string) (map[string]any, error) {
	var out map[string]any
	_, err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/bot_management", nil, nil, token, "bot_edit", &out)
	if out == nil {
		out = map[string]any{}
	}
	return out, err
}

// PutBotManagement replaces the zone bot management configuration, returning Cloudflare's
// stored result. Callers must preserve the fields they do not intend to change.
func (c *Client) PutBotManagement(ctx context.Context, token, zoneID string, cfg map[string]any) (map[string]any, error) {
	var out map[string]any
	_, err := c.do(ctx, http.MethodPut, "/zones/"+url.PathEscape(zoneID)+"/bot_management", nil, cfg, token, "bot_edit", &out)
	if out == nil {
		out = map[string]any{}
	}
	return out, err
}
