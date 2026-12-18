package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// P11 protection extension: zone-wide bot protection (Bot Fight Mode on Free, Super Bot Fight
// Mode on Pro/Business). The API shape depends on the zone's plan.

type cfBotZoneSite struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

type cfBotStatus struct {
	Available         bool            `json:"available"`
	Reason            string          `json:"reason"`
	MissingPermission string          `json:"missing_permission"`
	ZoneID            string          `json:"zone_id"`
	ZoneName          string          `json:"zone_name"`
	AccountID         string          `json:"account_id"`
	AccountLabel      string          `json:"account_label"`
	Plan              string          `json:"plan"`
	Enabled           bool            `json:"enabled"`
	EnabledExternally bool            `json:"enabled_externally"`
	ManagedByUs       bool            `json:"managed_by_us"`
	EnabledAt         int64           `json:"enabled_at"`
	ZoneSites         []cfBotZoneSite `json:"zone_sites"`
	PanelAffected     bool            `json:"panel_affected"`
	PanelHost         string          `json:"panel_host"`
}

func emptyBotStatus(reason string) cfBotStatus {
	return cfBotStatus{Reason: reason, Plan: cloudflare.BotPlanUnknown, ZoneSites: []cfBotZoneSite{}}
}

type cfBotSkippedField struct {
	Field     string `json:"field"`
	Current   any    `json:"current"`
	RestoreTo any    `json:"restore_to"`
}

type cfBotPreview struct {
	Enabled           bool                `json:"enabled"` // the requested state
	Available         bool                `json:"available"`
	Reason            string              `json:"reason"`
	MissingPermission string              `json:"missing_permission"`
	ZoneID            string              `json:"zone_id"`
	ZoneName          string              `json:"zone_name"`
	AccountID         string              `json:"account_id"`
	AccountLabel      string              `json:"account_label"`
	Plan              string              `json:"plan"`
	CurrentEnabled    bool                `json:"current_enabled"`
	EnabledExternally bool                `json:"enabled_externally"`
	ManagedByUs       bool                `json:"managed_by_us"`
	ZoneSites         []cfBotZoneSite     `json:"zone_sites"`
	PanelAffected     bool                `json:"panel_affected"`
	PanelHost         string              `json:"panel_host"`
	Changes           []cfBotFieldChange  `json:"changes"`
	Skipped           []cfBotSkippedField `json:"skipped"`
	Confirm           string              `json:"confirm"`
}

type cfBotApplyResult struct {
	Requested         bool                `json:"requested"`
	Enabled           bool                `json:"enabled"` // actual protection state after the call
	Changed           bool                `json:"changed"`
	ZoneID            string              `json:"zone_id"`
	ZoneName          string              `json:"zone_name"`
	AccountID         string              `json:"account_id"`
	AccountLabel      string              `json:"account_label"`
	Plan              string              `json:"plan"`
	ZoneSites         []cfBotZoneSite     `json:"zone_sites"`
	PanelAffected     bool                `json:"panel_affected"`
	PanelHost         string              `json:"panel_host"`
	ManagedByUs       bool                `json:"managed_by_us"`
	EnabledExternally bool                `json:"enabled_externally"`
	Changes           []cfBotFieldChange  `json:"changes"`
	Skipped           []cfBotSkippedField `json:"skipped"`
}

// cfBotDefaults are the values of fields that may be absent from a bot_management response.
var cfBotDefaults = map[string]any{
	"fight_mode":                      false,
	"sbfm_definitely_automated":       "allow",
	"sbfm_likely_automated":           "allow",
	"sbfm_verified_bots":              "allow",
	"sbfm_static_resource_protection": false,
	"enable_js":                       false,
}

func cfBotTarget(plan string) map[string]any {
	switch plan {
	case cloudflare.BotPlanFree:
		return map[string]any{"fight_mode": true}
	case cloudflare.BotPlanPro:
		return map[string]any{
			"sbfm_definitely_automated":       "managed_challenge",
			"sbfm_verified_bots":              "allow",
			"sbfm_static_resource_protection": true,
			"enable_js":                       true,
		}
	case cloudflare.BotPlanBusiness:
		return map[string]any{
			"sbfm_definitely_automated":       "managed_challenge",
			"sbfm_likely_automated":           "managed_challenge",
			"sbfm_verified_bots":              "allow",
			"sbfm_static_resource_protection": true,
			"enable_js":                       true,
		}
	}
	return nil
}

func cfBotValue(cfg map[string]any, field string) any {
	if v, ok := cfg[field]; ok {
		return v
	}
	return cfBotDefaults[field]
}

func cfBotEqual(a, b any) bool { return reflect.DeepEqual(a, b) }

func cfBotActive(plan string, cfg map[string]any) bool {
	switch plan {
	case cloudflare.BotPlanFree:
		v, _ := cfBotValue(cfg, "fight_mode").(bool)
		return v
	case cloudflare.BotPlanPro, cloudflare.BotPlanBusiness:
		if s, _ := cfBotValue(cfg, "sbfm_definitely_automated").(string); s != "allow" {
			return true
		}
		if plan == cloudflare.BotPlanBusiness {
			if s, _ := cfBotValue(cfg, "sbfm_likely_automated").(string); s != "allow" {
				return true
			}
		}
		if v, _ := cfBotValue(cfg, "sbfm_static_resource_protection").(bool); v {
			return true
		}
		if v, _ := cfBotValue(cfg, "enable_js").(bool); v {
			return true
		}
		if s, _ := cfBotValue(cfg, "sbfm_verified_bots").(string); s == "block" {
			return true
		}
	}
	return false
}

// cfBotWritableBody copies the current configuration without read-only fields and applies
// the fields we are changing; unrelated settings (AI bots, optimize_wordpress, ...) stay.
func cfBotWritableBody(cfg map[string]any, writes map[string]any) map[string]any {
	body := map[string]any{}
	for k, v := range cfg {
		if k == "using_latest_model" || k == "stale_zone_configuration" {
			continue
		}
		body[k] = v
	}
	for k, v := range writes {
		body[k] = v
	}
	return body
}

func cfBotConfirmToken(siteID string, desired bool, z cfZoneRef, plan string, zoneSites []cfBotZoneSite,
	panelAffected bool, panelHost string, current map[string]any, changes []cfBotFieldChange,
	skipped []cfBotSkippedField, currentEnabled, managed, hasSnapshot bool) string {
	if changes == nil {
		changes = []cfBotFieldChange{}
	}
	if skipped == nil {
		skipped = []cfBotSkippedField{}
	}
	if zoneSites == nil {
		zoneSites = []cfBotZoneSite{}
	}
	state := struct {
		SiteID         string              `json:"site_id"`
		Desired        bool                `json:"desired"`
		ZoneID         string              `json:"zone_id"`
		ZoneName       string              `json:"zone_name"`
		AccountID      string              `json:"account_id"`
		Plan           string              `json:"plan"`
		ZoneSites      []cfBotZoneSite     `json:"zone_sites"`
		PanelAffected  bool                `json:"panel_affected"`
		PanelHost      string              `json:"panel_host"`
		Current        map[string]any      `json:"current"`
		Changes        []cfBotFieldChange  `json:"changes"`
		Skipped        []cfBotSkippedField `json:"skipped"`
		CurrentEnabled bool                `json:"current_enabled"`
		ManagedByUs    bool                `json:"managed_by_us"`
		HasSnapshot    bool                `json:"has_snapshot"`
	}{siteID, desired, z.ID, z.Name, z.AccountID, plan, zoneSites, panelAffected, panelHost,
		cfBotWritableBody(current, nil), changes, skipped, currentEnabled, managed, hasSnapshot}
	b, _ := json.Marshal(state)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func matchSiteZone(site publish.Site, zones []cfZoneRef) (cfZoneRef, bool) {
	for _, d := range site.Domains {
		if d.Primary {
			if z, ok := matchCFZone(d.Name, zones); ok {
				return z, true
			}
		}
	}
	for _, d := range site.Domains {
		if z, ok := matchCFZone(d.Name, zones); ok {
			return z, true
		}
	}
	return cfZoneRef{}, false
}

// cfBotZoneSites lists all our (non-deleted) sites with a domain in the zone.
func (s *Server) cfBotZoneSites(ctx context.Context, zoneName string) ([]cfBotZoneSite, error) {
	sites, err := s.pub.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []cfBotZoneSite{}
	zs := []cloudflare.Zone{{Name: zoneName}}
	for _, st := range sites {
		domains := []string{}
		for _, d := range st.Domains {
			if _, ok := cloudflare.MatchZone(d.Name, zs); ok {
				domains = append(domains, d.Name)
			}
		}
		if len(domains) == 0 {
			continue
		}
		out = append(out, cfBotZoneSite{ID: st.ID, Name: st.Name, Domains: sortedStrings(domains)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func cfBotPanelAffected(zoneName, panelHost string) bool {
	if panelHost == "" {
		return false
	}
	_, ok := cloudflare.MatchZone(panelHost, []cloudflare.Zone{{Name: zoneName}})
	return ok
}

// cfBotStatusFor builds the bot protection view without failing the whole response when the
// optional Bot Management permission is missing.
func (s *Server) cfBotStatusFor(ctx context.Context, site publish.Site, accounts []cfAccount, zones []cfZoneRef, zoneReadMissing bool, problems []cfAccountProblem) (cfBotStatus, []string) {
	view := emptyBotStatus("")
	optional := []string{}
	view.PanelHost = s.cfg.PanelHost
	if len(accounts) == 0 {
		view.Reason = cloudflare.CodeNotConfigured
		return view, optional
	}
	if len(zones) == 0 {
		switch {
		case zoneReadMissing:
			view.Reason = cloudflare.CodeMissingPermission
			view.MissingPermission = "zone_read"
		case len(problems) > 0:
			view.Reason = problems[0].Error
		default:
			view.Reason = cloudflare.CodeNoZone
		}
		return view, optional
	}
	z, ok := matchSiteZone(site, zones)
	if !ok {
		view.Reason = cloudflare.CodeNoZone
		return view, optional
	}
	view.ZoneID, view.ZoneName, view.AccountID, view.AccountLabel = z.ID, z.Name, z.AccountID, z.AccountLabel
	if sites, err := s.cfBotZoneSites(ctx, z.Name); err == nil {
		view.ZoneSites = sites
	}
	view.PanelAffected = cfBotPanelAffected(z.Name, view.PanelHost)
	cfg, err := s.cf.GetBotManagement(ctx, z.Token, z.ID)
	if err != nil {
		if cloudflare.CodeOf(err) == cloudflare.CodeMissingPermission {
			view.Reason = cloudflare.CodeMissingPermission
			view.MissingPermission = "bot_edit"
			optional = append(optional, "bot_edit")
		} else {
			view.Reason = cfErrCode(err)
		}
		return view, optional
	}
	plan := cloudflare.BotPlanOf(cfg)
	view.Plan = plan
	if plan == cloudflare.BotPlanEnterpriseBM || plan == cloudflare.BotPlanUnknown {
		view.Reason = cloudflare.CodeBotUnsupported
		return view, optional
	}
	view.Available = true
	view.Enabled = cfBotActive(plan, cfg)
	snap, hasSnap, serr := s.loadCFBotSnapshot(ctx, z.ID)
	if serr != nil {
		view.Available = false
		view.Reason = cloudflare.CodeAPI
		return view, optional
	}
	view.ManagedByUs = view.Enabled && hasSnap
	view.EnabledExternally = view.Enabled && !hasSnap
	if view.ManagedByUs && snap.EnabledAt > 0 {
		view.EnabledAt = snap.EnabledAt
	}
	return view, optional
}

type cfBotPlan struct {
	site              publish.Site
	zone              cfZoneRef
	plan              string
	zoneSites         []cfBotZoneSite
	panelAffected     bool
	panelHost         string
	current           map[string]any
	currentEnabled    bool
	managed           bool
	hasSnapshot       bool
	desired           bool
	changes           []cfBotFieldChange
	skipped           []cfBotSkippedField
	newSnapshot       []cfBotFieldChange
	putBody           map[string]any
	enabledAt         int64
	clearSnapshot     bool
	alreadyExtEnabled bool
	confirm           string
}

func (s *Server) buildCFBotPlan(ctx context.Context, site publish.Site, desired bool) (*cfBotPlan, error) {
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
	}
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	if len(zones) == 0 {
		if len(missing) > 0 {
			return nil, &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": missing[0]}}
		}
		if len(problems) > 0 {
			code := problems[0].Error
			if code == cloudflare.CodeMissingPermission {
				code = cloudflare.CodeMissingPermission
				return nil, &cloudflare.Error{Code: code, Params: map[string]any{"permission": "zone_read"}}
			}
			return nil, &cloudflare.Error{Code: code}
		}
	}
	z, ok := matchSiteZone(site, zones)
	if !ok {
		return nil, &cloudflare.Error{Code: cloudflare.CodeNoZone, Params: map[string]any{"unmatched": domainNames(site)}}
	}
	cfg, err := s.cf.GetBotManagement(ctx, z.Token, z.ID)
	if err != nil {
		return nil, err
	}
	plan := cloudflare.BotPlanOf(cfg)
	if plan == cloudflare.BotPlanEnterpriseBM || plan == cloudflare.BotPlanUnknown {
		return nil, &cloudflare.Error{Code: cloudflare.CodeBotUnsupported, Params: map[string]any{"plan": plan}}
	}
	zoneSites, err := s.cfBotZoneSites(ctx, z.Name)
	if err != nil {
		return nil, err
	}
	p := &cfBotPlan{site: site, zone: z, plan: plan, zoneSites: zoneSites,
		panelAffected: cfBotPanelAffected(z.Name, s.cfg.PanelHost), panelHost: s.cfg.PanelHost,
		current: cfg, desired: desired, changes: []cfBotFieldChange{}, skipped: []cfBotSkippedField{},
		newSnapshot: []cfBotFieldChange{}}
	p.currentEnabled = cfBotActive(plan, cfg)
	snap, hasSnap, err := s.loadCFBotSnapshot(ctx, z.ID)
	if err != nil {
		return nil, err
	}
	p.hasSnapshot = hasSnap
	p.managed = hasSnap && p.currentEnabled
	if desired {
		target := cfBotTarget(plan)
		if p.currentEnabled && !hasSnap {
			// Already enabled in Cloudflare by someone else: report it, do not take ownership.
			p.alreadyExtEnabled = true
		} else {
			existing := map[string]cfBotFieldChange{}
			for _, f := range snap.Snapshot {
				existing[f.Field] = f
			}
			if hasSnap {
				p.enabledAt = snap.EnabledAt
			}
			if p.enabledAt == 0 {
				p.enabledAt = time.Now().UnixMilli()
			}
			writes := map[string]any{}
			fields := make([]string, 0, len(target))
			for k := range target {
				fields = append(fields, k)
			}
			sort.Strings(fields)
			for _, field := range fields {
				want := target[field]
				cur := cfBotValue(cfg, field)
				if cfBotEqual(cur, want) {
					if f, ok := existing[field]; ok {
						p.newSnapshot = append(p.newSnapshot, f)
					}
					continue
				}
				ch := cfBotFieldChange{Field: field, Old: cur, New: want}
				p.changes = append(p.changes, ch)
				existing[field] = ch
				writes[field] = want
			}
			if len(writes) > 0 {
				p.putBody = cfBotWritableBody(cfg, writes)
			}
			// Keep surviving snapshot entries ordered for deterministic storage/token.
			names := make([]string, 0, len(existing))
			for k := range existing {
				names = append(names, k)
			}
			sort.Strings(names)
			p.newSnapshot = p.newSnapshot[:0]
			for _, k := range names {
				p.newSnapshot = append(p.newSnapshot, existing[k])
			}
		}
	} else {
		if p.currentEnabled && !hasSnap {
			return nil, &cloudflare.Error{Code: cloudflare.CodeBotNotManaged}
		}
		if hasSnap {
			p.enabledAt = snap.EnabledAt
			if !p.currentEnabled {
				p.clearSnapshot = true
			}
			// Restore only fields that still hold the value ZeroStack wrote; report the rest.
			snapshot := append([]cfBotFieldChange(nil), snap.Snapshot...)
			sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].Field < snapshot[j].Field })
			writes := map[string]any{}
			for _, f := range snapshot {
				cur := cfBotValue(cfg, f.Field)
				if cfBotEqual(cur, f.New) {
					p.changes = append(p.changes, cfBotFieldChange{Field: f.Field, Old: cur, New: f.Old})
					writes[f.Field] = f.Old
				} else {
					p.skipped = append(p.skipped, cfBotSkippedField{Field: f.Field, Current: cur, RestoreTo: f.Old})
				}
			}
			if len(writes) > 0 {
				p.putBody = cfBotWritableBody(cfg, writes)
			}
		}
	}
	p.confirm = cfBotConfirmToken(site.ID, desired, z, plan, p.zoneSites, p.panelAffected, p.panelHost,
		p.current, p.changes, p.skipped, p.currentEnabled, p.managed, p.hasSnapshot)
	return p, nil
}

func (p *cfBotPlan) previewView() cfBotPreview {
	return cfBotPreview{Enabled: p.desired, Available: true, ZoneID: p.zone.ID, ZoneName: p.zone.Name,
		AccountID: p.zone.AccountID, AccountLabel: p.zone.AccountLabel, Plan: p.plan,
		CurrentEnabled: p.currentEnabled, EnabledExternally: p.currentEnabled && !p.managed, ManagedByUs: p.managed,
		ZoneSites: p.zoneSites, PanelAffected: p.panelAffected, PanelHost: p.panelHost,
		Changes: p.changes, Skipped: p.skipped, Confirm: p.confirm}
}

func (s *Server) getSiteCloudflareProtection(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	site, err := s.pub.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	view := cfProtectionView{OptionalMissingPermissions: []string{}, Attack: emptyAttackStatus(""), Bot: emptyBotStatus("")}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if len(accounts) == 0 {
		view.Attack.Reason = cloudflare.CodeNotConfigured
		view.Bot.Reason = cloudflare.CodeNotConfigured
		view.Bot.PanelHost = s.cfg.PanelHost
		writeJSON(w, http.StatusOK, view)
		return
	}
	view.Configured = true
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	zoneReadMissing := false
	for _, m := range missing {
		if m == "zone_read" {
			zoneReadMissing = true
		}
	}
	attack, optA := s.cfAttackStatusFor(ctx, site, accounts, zones, zoneReadMissing, problems)
	bot, optB := s.cfBotStatusFor(ctx, site, accounts, zones, zoneReadMissing, problems)
	view.Attack = attack
	view.Bot = bot
	seen := map[string]bool{}
	for _, k := range append(optA, optB...) {
		if k != "" && !seen[k] {
			seen[k] = true
			view.OptionalMissingPermissions = append(view.OptionalMissingPermissions, k)
		}
	}
	sort.Strings(view.OptionalMissingPermissions)
	writeJSON(w, http.StatusOK, view)
}

type cfProtectionView struct {
	Configured                 bool           `json:"configured"`
	OptionalMissingPermissions []string       `json:"optional_missing_permissions"`
	Attack                     cfAttackStatus `json:"attack"`
	Bot                        cfBotStatus    `json:"bot"`
}

func (s *Server) previewSiteCloudflareBot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	site, err := s.pub.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if in.Enabled == nil {
		writeError(w, http.StatusUnprocessableEntity, "cloudflare.settings_invalid", nil)
		return
	}
	plan, err := s.buildCFBotPlan(ctx, site, *in.Enabled)
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan.previewView())
}

func (s *Server) applySiteCloudflareBot(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	var in struct {
		Enabled *bool  `json:"enabled"`
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	site, err := s.pub.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	details := map[string]any{"enabled": in.Enabled != nil && *in.Enabled}
	if in.Enabled == nil {
		writeError(w, http.StatusUnprocessableEntity, "cloudflare.settings_invalid", nil)
		return
	}
	desired := *in.Enabled
	if strings.TrimSpace(in.Confirm) == "" {
		cerr := &cloudflare.Error{Code: cloudflare.CodeConfirmRequired}
		s.audited(r, "cloudflare.bot", site.ID, cerr, details)
		s.writeCloudflareError(w, r, cerr)
		return
	}
	s.cfProtectMu.Lock()
	defer s.cfProtectMu.Unlock()
	plan, err := s.buildCFBotPlan(ctx, site, desired)
	if err != nil {
		s.audited(r, "cloudflare.bot", site.ID, err, details)
		s.writeCloudflareError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Confirm) != plan.confirm {
		cerr := &cloudflare.Error{Code: cloudflare.CodeProtectionChanged}
		s.audited(r, "cloudflare.bot", site.ID, cerr, details)
		s.writeCloudflareError(w, r, cerr)
		return
	}
	details["zone_id"], details["zone_name"] = plan.zone.ID, plan.zone.Name
	details["account_id"], details["plan"] = plan.zone.AccountID, plan.plan
	details["zone_sites"] = len(plan.zoneSites)
	details["panel_affected"] = plan.panelAffected
	details["changes"], details["skipped"] = plan.changes, plan.skipped
	changed := false
	finalCfg := plan.current
	if len(plan.putBody) > 0 {
		// The old values are kept before they are replaced: without them the protection could not be
		// taken back from here.
		if desired {
			if err := s.saveCFBotSnapshot(ctx, cfBotSnapshotRow{ZoneID: plan.zone.ID, ZoneName: plan.zone.Name,
				AccountID: plan.zone.AccountID, Plan: plan.plan, Snapshot: plan.newSnapshot,
				EnabledAt: plan.enabledAt, UpdatedAt: time.Now().UnixMilli()}); err != nil {
				s.audited(r, "cloudflare.bot", site.ID, err, details)
				s.writeDomainError(w, r, err)
				return
			}
		}
		out, err := s.cf.PutBotManagement(ctx, plan.zone.Token, plan.zone.ID, plan.putBody)
		if err != nil {
			// After a timeout Cloudflare may have made the change, so the values stay then.
			if code := cloudflare.CodeOf(err); desired && !plan.hasSnapshot && code != cloudflare.CodeTimeout && code != cloudflare.CodeAPI {
				_ = s.deleteCFBotSnapshot(context.WithoutCancel(ctx), plan.zone.ID)
			}
			s.audited(r, "cloudflare.bot", site.ID, err, details)
			s.writeCloudflareError(w, r, err)
			return
		}
		changed = true
		if len(out) > 0 {
			finalCfg = out
		} else {
			finalCfg = plan.putBody
		}
	}
	finalEnabled := cfBotActive(plan.plan, finalCfg)
	managed := plan.managed
	if desired {
		if len(plan.changes) > 0 {
			managed = true
		}
	} else if plan.hasSnapshot && (len(plan.changes) > 0 || plan.clearSnapshot || plan.currentEnabled) {
		if err := s.deleteCFBotSnapshot(ctx, plan.zone.ID); err != nil {
			s.audited(r, "cloudflare.bot", site.ID, err, details)
			s.writeDomainError(w, r, err)
			return
		}
		managed = false
	}
	managed = finalEnabled && managed
	s.audited(r, "cloudflare.bot", site.ID, nil, details)
	view := cfBotApplyResult{Requested: desired, Enabled: finalEnabled, Changed: changed,
		ZoneID: plan.zone.ID, ZoneName: plan.zone.Name,
		AccountID: plan.zone.AccountID, AccountLabel: plan.zone.AccountLabel, Plan: plan.plan,
		ZoneSites: plan.zoneSites, PanelAffected: plan.panelAffected, PanelHost: plan.panelHost,
		ManagedByUs: managed, EnabledExternally: finalEnabled && !managed,
		Changes: plan.changes, Skipped: plan.skipped}
	if changed || len(plan.changes) > 0 || len(plan.skipped) > 0 {
		view.Changes = plan.changes
	}
	if view.Changes == nil {
		view.Changes = []cfBotFieldChange{}
	}
	if view.Skipped == nil {
		view.Skipped = []cfBotSkippedField{}
	}
	writeJSON(w, http.StatusOK, view)
}
