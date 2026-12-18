package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// P11 protection extension: site-scoped Under Attack mode through a Configuration Rule
// (http_config_settings phase). Only the site's own hostnames are matched; the zone-wide
// security_level setting is never changed.

const (
	CFJobAttackSync = "cloudflare.attack_sync"

	cfAttackPhase       = "http_config_settings"
	cfAttackRuleAction  = "set_config"
	cfUnderAttackValue  = "under_attack"
	cfAttackRulesetName = "ZeroStack"
)

type cfAttackDomainStatus struct {
	Domain  string `json:"domain"`
	Proxied *bool  `json:"proxied"`
}

type cfAttackZoneStatus struct {
	ZoneID            string                 `json:"zone_id"`
	ZoneName          string                 `json:"zone_name"`
	AccountID         string                 `json:"account_id"`
	AccountLabel      string                 `json:"account_label"`
	Domains           []cfAttackDomainStatus `json:"domains"`
	Enabled           bool                   `json:"enabled"`
	Effective         bool                   `json:"effective"`
	EnabledAt         int64                  `json:"enabled_at"`
	OldSecurityLevel  string                 `json:"old_security_level"`
	ZoneSecurityLevel string                 `json:"zone_security_level"`
}

type cfAttackStatus struct {
	Available         bool                 `json:"available"`
	Reason            string               `json:"reason"`
	MissingPermission string               `json:"missing_permission"`
	Enabled           bool                 `json:"enabled"` // in at least one zone
	Partial           bool                 `json:"partial"` // enabled, but not in every zone of the site
	Effective         bool                 `json:"effective"`
	EnabledAt         int64                `json:"enabled_at"`
	Zones             []cfAttackZoneStatus `json:"zones"`
	UnmatchedDomains  []string             `json:"unmatched_domains"`
}

func emptyAttackStatus(reason string) cfAttackStatus {
	return cfAttackStatus{Reason: reason, Zones: []cfAttackZoneStatus{}, UnmatchedDomains: []string{}}
}

func cfAttackRef(siteID string) string { return "zs-attack-" + siteID }

// cfAttackExpression matches exactly the given hosts in the zone.
func cfAttackExpression(domains []string) string {
	parts := make([]string, 0, len(domains))
	for _, d := range sortedStrings(domains) {
		parts = append(parts, `http.host eq "`+d+`"`)
	}
	return strings.Join(parts, " or ")
}

func cfAttackRule(siteID string, domains []string) cloudflare.RulesetRule {
	enabled := true
	return cloudflare.RulesetRule{
		Ref:              cfAttackRef(siteID),
		Action:           cfAttackRuleAction,
		Expression:       cfAttackExpression(domains),
		Description:      "ZeroStack under attack mode for site " + siteID,
		ActionParameters: map[string]any{"security_level": cfUnderAttackValue},
		Enabled:          &enabled,
	}
}

func cfAttackRuleActive(r cloudflare.RulesetRule) bool {
	if r.Enabled != nil && !*r.Enabled {
		return false
	}
	if r.Action != cfAttackRuleAction {
		return false
	}
	v, _ := r.ActionParameters["security_level"].(string)
	return v == cfUnderAttackValue
}

type cfAttackZoneGroup struct {
	Zone    cfZoneRef
	Domains []string
}

// cfAttackGroups groups the site's own domains by the connected zone that owns them.
func cfAttackGroups(site publish.Site, zones []cfZoneRef) (groups []cfAttackZoneGroup, unmatched []string) {
	idx := map[string]int{}
	unmatched = []string{}
	for _, d := range site.Domains {
		z, ok := matchCFZone(d.Name, zones)
		if !ok {
			unmatched = append(unmatched, d.Name)
			continue
		}
		k := z.AccountID + "\x00" + z.ID
		i, seen := idx[k]
		if !seen {
			i = len(groups)
			idx[k] = i
			groups = append(groups, cfAttackZoneGroup{Zone: z, Domains: []string{}})
		}
		groups[i].Domains = append(groups[i].Domains, d.Name)
	}
	for i := range groups {
		groups[i].Domains = sortedStrings(groups[i].Domains)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Zone.ID != groups[j].Zone.ID {
			return groups[i].Zone.ID < groups[j].Zone.ID
		}
		return groups[i].Zone.AccountID < groups[j].Zone.AccountID
	})
	sort.Strings(unmatched)
	if unmatched == nil {
		unmatched = []string{}
	}
	return groups, unmatched
}

// cfAttackRuleState finds our rule by ref in the zone's http_config_settings phase ruleset.
// rulesetID is empty when the zone has no such ruleset yet; found is false when the ruleset
// exists (or not) without our rule.
func (s *Server) cfAttackRuleState(ctx context.Context, token, zoneID, siteID string) (rulesetID string, rule cloudflare.RulesetRule, found bool, err error) {
	list, err := s.cf.ListRulesets(ctx, token, zoneID)
	if err != nil {
		return "", cloudflare.RulesetRule{}, false, err
	}
	phaseID := ""
	for _, rs := range list {
		if rs.Kind == "zone" && rs.Phase == cfAttackPhase {
			phaseID = rs.ID
			break
		}
	}
	if phaseID == "" {
		return "", cloudflare.RulesetRule{}, false, nil
	}
	full, err := s.cf.GetRuleset(ctx, token, zoneID, phaseID)
	if err != nil {
		if cloudflare.CodeOf(err) == cloudflare.CodeZoneMissing {
			return "", cloudflare.RulesetRule{}, false, nil
		}
		return "", cloudflare.RulesetRule{}, false, err
	}
	ref := cfAttackRef(siteID)
	for _, r := range full.Rules {
		if r.Ref == ref {
			return full.ID, r, true, nil
		}
	}
	return full.ID, cloudflare.RulesetRule{}, false, nil
}

// cfAttackStatusFor builds the Under Attack view for a site. zones are the zones readable
// from the connected accounts; accounts supplies tokens for stored rules when no zone matched.
func (s *Server) cfAttackStatusFor(ctx context.Context, site publish.Site, accounts []cfAccount, zones []cfZoneRef, zoneReadMissing bool, problems []cfAccountProblem) (cfAttackStatus, []string) {
	view := emptyAttackStatus("")
	optional := []string{}
	groups, unmatched := cfAttackGroups(site, zones)
	view.UnmatchedDomains = unmatched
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
	if len(groups) == 0 {
		view.Reason = cloudflare.CodeNoZone
		return view, optional
	}
	rows, err := s.loadCFAttackRows(ctx, site.ID)
	if err != nil {
		view.Reason = cloudflare.CodeAPI
		return view, optional
	}
	rowByZone := map[string]cfAttackRow{}
	for _, r := range rows {
		rowByZone[r.ZoneID] = r
	}
	view.Available = true
	missingConfigRules := false
	var firstErr string
	for _, g := range groups {
		z := g.Zone
		zs := cfAttackZoneStatus{ZoneID: z.ID, ZoneName: z.Name, AccountID: z.AccountID, AccountLabel: z.AccountLabel,
			Domains: []cfAttackDomainStatus{}}
		for _, d := range g.Domains {
			p, found, derr := s.cf.DNSProxied(ctx, z.Token, z.ID, d)
			if derr == nil {
				if found {
					zs.Domains = append(zs.Domains, cfAttackDomainStatus{Domain: d, Proxied: &p})
				} else {
					f := false
					zs.Domains = append(zs.Domains, cfAttackDomainStatus{Domain: d, Proxied: &f})
				}
			} else {
				zs.Domains = append(zs.Domains, cfAttackDomainStatus{Domain: d})
			}
		}
		if lvl, lerr := s.cf.ZoneSecurityLevel(ctx, z.Token, z.ID); lerr == nil {
			zs.ZoneSecurityLevel = lvl
		}
		if !missingConfigRules {
			_, rule, found, rerr := s.cfAttackRuleState(ctx, z.Token, z.ID, site.ID)
			if rerr != nil {
				if cloudflare.CodeOf(rerr) == cloudflare.CodeMissingPermission {
					missingConfigRules = true
					view.Available = false
					view.Reason = cloudflare.CodeMissingPermission
					view.MissingPermission = "config_edit"
					optional = append(optional, "config_edit")
				} else if firstErr == "" {
					firstErr = cfErrCode(rerr)
					view.Available = false
				}
			} else {
				zs.Enabled = found && cfAttackRuleActive(rule)
			}
		}
		if zs.Enabled {
			if row, ok := rowByZone[z.ID]; ok {
				zs.EnabledAt = row.EnabledAt
				zs.OldSecurityLevel = row.OldSecurityLevel
			}
			for _, d := range zs.Domains {
				if d.Proxied != nil && *d.Proxied {
					zs.Effective = true
					break
				}
			}
		}
		view.Zones = append(view.Zones, zs)
	}
	if !view.Available && view.Reason == "" {
		view.Reason = firstErr
	}
	if view.Available {
		on := 0
		for _, z := range view.Zones {
			if z.Enabled {
				on++
			}
			if z.Effective {
				view.Effective = true
			}
			if z.Enabled && (view.EnabledAt == 0 || z.EnabledAt > 0 && z.EnabledAt < view.EnabledAt) {
				view.EnabledAt = z.EnabledAt
			}
		}
		view.Enabled, view.Partial = on > 0, on > 0 && on < len(view.Zones)
	}
	sort.Strings(optional)
	return view, optional
}

func cfErrCode(err error) string {
	if code := cloudflare.CodeOf(err); code != "" {
		return code
	}
	return cloudflare.CodeAPI
}

func (s *Server) recordCFSystemAudit(ctx context.Context, action, siteID string, err error, details map[string]any) {
	result := audit.OK
	if err != nil {
		result = audit.Failed
		if details == nil {
			details = map[string]any{}
		}
		details["error"] = cfErrCode(err)
	}
	if rerr := s.audit.Record(ctx, audit.Entry{Actor: "system", Action: action, Target: siteID, Result: result, Details: details}); rerr != nil {
		s.log.Error("audit write failed", "action", action, "error", rerr)
	}
}

func (s *Server) cfAccountByID(accounts []cfAccount, id string) (cfAccount, bool) {
	for _, a := range accounts {
		if a.ID == id {
			return a, true
		}
	}
	return cfAccount{}, false
}

// putSiteCloudflareAttack enables or disables our site-scoped Under Attack rule in every
// zone that owns a domain of the site. It never falls back to the zone-wide setting.
func (s *Server) putSiteCloudflareAttack(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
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
	s.cfProtectMu.Lock()
	defer s.cfProtectMu.Unlock()
	result, err := s.applyCFAttack(ctx, site, *in.Enabled)
	s.audited(r, "cloudflare.attack", site.ID, err, result.auditDetails)
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	// Return the fresh live view (rule presence, proxy state, saved old value).
	view := s.refreshCFAttackView(ctx, site)
	writeJSON(w, http.StatusOK, view)
}

type cfAttackApplyResult struct {
	auditDetails map[string]any
}

func (s *Server) applyCFAttack(ctx context.Context, site publish.Site, enabled bool) (cfAttackApplyResult, error) {
	res := cfAttackApplyResult{auditDetails: map[string]any{"enabled": enabled, "zones": []any{}}}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return res, err
	}
	if len(accounts) == 0 {
		return res, &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
	}
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	groups, unmatched := cfAttackGroups(site, zones)
	if len(groups) == 0 {
		if len(missing) > 0 {
			return res, &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": missing[0]}}
		}
		if len(problems) > 0 {
			code := problems[0].Error
			if code == cloudflare.CodeMissingPermission {
				code = cloudflare.CodeAPI
			}
			return res, &cloudflare.Error{Code: code}
		}
		return res, &cloudflare.Error{Code: cloudflare.CodeNoZone, Params: map[string]any{"unmatched": unmatched}}
	}
	res.auditDetails["unmatched_domains"] = unmatched
	var changes []any
	fail := func(err error) (cfAttackApplyResult, error) {
		res.auditDetails["changes"] = changes
		return res, err
	}
	if enabled {
		for _, g := range groups {
			z := g.Zone
			now := time.Now().UnixMilli()
			row, hasRow, err := s.loadCFAttackRow(ctx, site.ID, z.ID)
			if err != nil {
				return fail(err)
			}
			rulesetID, rule, found, err := s.cfAttackRuleState(ctx, z.Token, z.ID, site.ID)
			if err != nil {
				return fail(err)
			}
			oldLevel := row.OldSecurityLevel
			if !hasRow || oldLevel == "" {
				oldLevel, err = s.cf.ZoneSecurityLevel(ctx, z.Token, z.ID)
				if err != nil {
					return fail(err)
				}
			}
			desired := cfAttackRule(site.ID, g.Domains)
			action := "unchanged"
			ruleID := rule.ID
			if found {
				active := cfAttackRuleActive(rule)
				sameExpr := rule.Expression == desired.Expression
				if !(active && sameExpr && (rule.Enabled == nil || *rule.Enabled)) {
					updated, uerr := s.cf.UpdateRulesetRule(ctx, z.Token, z.ID, rulesetID, rule.ID, desired)
					if uerr != nil {
						return fail(uerr)
					}
					ruleID = cfRuleIDByRef(updated, cfAttackRef(site.ID), rule.ID)
					action = "updated"
				}
			} else if rulesetID != "" {
				updated, aerr := s.cf.AddRulesetRule(ctx, z.Token, z.ID, rulesetID, desired)
				if aerr != nil {
					return fail(aerr)
				}
				ruleID = cfRuleIDByRef(updated, cfAttackRef(site.ID), "")
				action = "created"
			} else {
				created, cerr := s.cf.CreateRuleset(ctx, z.Token, z.ID, cfAttackRulesetName, cfAttackPhase, []cloudflare.RulesetRule{desired})
				if cerr != nil {
					return fail(cerr)
				}
				rulesetID = created.ID
				ruleID = cfRuleIDByRef(created, cfAttackRef(site.ID), "")
				if ruleID == "" && len(created.Rules) > 0 {
					ruleID = created.Rules[0].ID
				}
				action = "created"
			}
			enabledAt := row.EnabledAt
			if !hasRow || !found || !cfAttackRuleActive(rule) || enabledAt == 0 {
				enabledAt = now
			}
			nr := cfAttackRow{SiteID: site.ID, ZoneID: z.ID, ZoneName: z.Name, AccountID: z.AccountID,
				RulesetID: rulesetID, RuleID: ruleID, OldSecurityLevel: oldLevel, Domains: g.Domains, EnabledAt: enabledAt, UpdatedAt: now}
			if err := s.saveCFAttackRow(ctx, nr); err != nil {
				return fail(err)
			}
			oldDomains := []string{}
			if hasRow {
				oldDomains = row.Domains
			}
			changes = append(changes, map[string]any{
				"zone_id": z.ID, "zone_name": z.Name, "account_id": z.AccountID, "action": action,
				"domains": g.Domains, "old_domains": oldDomains,
				"old_security_level": oldLevel, "new_security_level": cfUnderAttackValue,
			})
		}
		res.auditDetails["changes"] = changes
		return res, nil
	}

	// Disable: remove our rule in every zone that owns a site domain or has a stored row.
	rows, err := s.loadCFAttackRows(ctx, site.ID)
	if err != nil {
		return fail(err)
	}
	rowByZone := map[string]cfAttackRow{}
	for _, row := range rows {
		rowByZone[row.ZoneID] = row
	}
	type target struct {
		zone    cfZoneRef
		domains []string
	}
	targets := map[string]target{}
	for _, g := range groups {
		targets[g.Zone.ID] = target{zone: g.Zone, domains: g.Domains}
	}
	for _, row := range rows {
		if _, ok := targets[row.ZoneID]; ok {
			continue
		}
		acct, ok := s.cfAccountByID(accounts, row.AccountID)
		if !ok || acct.Token == "" {
			continue
		}
		z := cfZoneRef{Zone: cloudflare.Zone{ID: row.ZoneID, Name: row.ZoneName}, AccountID: acct.ID, AccountLabel: acct.Label, Token: acct.Token}
		targets[row.ZoneID] = target{zone: z, domains: row.Domains}
	}
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, zid := range keys {
		t := targets[zid]
		z := t.zone
		row, hasRow := rowByZone[z.ID]
		rulesetID, rule, found, err := s.cfAttackRuleState(ctx, z.Token, z.ID, site.ID)
		if err != nil {
			return fail(err)
		}
		action := "missing"
		oldRuleValue := ""
		if found {
			oldRuleValue, _ = rule.ActionParameters["security_level"].(string)
			if oldRuleValue == "" {
				oldRuleValue = cfUnderAttackValue
			}
			_, derr := s.cf.DeleteRulesetRule(ctx, z.Token, z.ID, rulesetID, rule.ID)
			if derr != nil && cloudflare.CodeOf(derr) != cloudflare.CodeZoneMissing {
				return fail(derr)
			}
			action = "removed"
		}
		if err := s.deleteCFAttackRow(ctx, site.ID, z.ID); err != nil {
			return fail(err)
		}
		if !hasRow && action == "missing" {
			continue
		}
		oldLevel := row.OldSecurityLevel
		oldDomains := row.Domains
		if oldDomains == nil {
			oldDomains = []string{}
		}
		if oldRuleValue == "" {
			oldRuleValue = cfUnderAttackValue
		}
		changes = append(changes, map[string]any{
			"zone_id": z.ID, "zone_name": z.Name, "account_id": z.AccountID, "action": action,
			"domains": t.domains, "old_domains": oldDomains,
			"old_security_level": oldRuleValue, "new_security_level": oldLevel,
		})
	}
	res.auditDetails["changes"] = changes
	return res, nil
}

func cfRuleIDByRef(rs cloudflare.Ruleset, ref, fallback string) string {
	for _, r := range rs.Rules {
		if r.Ref == ref && r.ID != "" {
			return r.ID
		}
	}
	return fallback
}

func (s *Server) refreshCFAttackView(ctx context.Context, site publish.Site) cfAttackStatus {
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil || len(accounts) == 0 {
		return emptyAttackStatus(cloudflare.CodeNotConfigured)
	}
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	zoneReadMissing := false
	for _, m := range missing {
		if m == "zone_read" {
			zoneReadMissing = true
		}
	}
	view, _ := s.cfAttackStatusFor(ctx, site, accounts, zones, zoneReadMissing, problems)
	return view
}

// requestCloudflareAttackSync queues a sync when the site has an enabled attack rule and its
// domains changed or the site was deleted (OnChange is called after every manifest write).
func (s *Server) requestCloudflareAttackSync(siteID string) {
	if siteID == "" || s.jobs == nil {
		return
	}
	ctx := context.Background()
	rows, err := s.loadCFAttackRows(ctx, siteID)
	if err != nil {
		s.log.Error("cannot check cloudflare attack rules", "site", siteID, "error", err)
		return
	}
	if len(rows) == 0 {
		return
	}
	if _, err := s.jobs.Enqueue(ctx, CFJobAttackSync, fmt.Sprintf("cloudflare.attack:%s:%d", siteID, time.Now().UnixNano()), cfPurgePayload{SiteID: siteID}, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.log.Error("cannot queue cloudflare attack sync", "site", siteID, "error", err)
	}
}

// cfAttackSyncJob keeps our Under Attack rule in sync after domain changes or site deletion.
// It does not recreate a rule the user deleted manually in Cloudflare; instead it drops the
// stored state so the status shows "off".
func (s *Server) cfAttackSyncJob(ctx context.Context, raw json.RawMessage) error {
	var p cfPurgePayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return nil
	}
	s.cfProtectMu.Lock()
	defer s.cfProtectMu.Unlock()
	rows, err := s.loadCFAttackRows(ctx, p.SiteID)
	if err != nil || len(rows) == 0 {
		return err
	}
	site, err := s.pub.Get(ctx, p.SiteID)
	deleted := errors.Is(err, publish.ErrNotFound)
	if err != nil && !deleted {
		return err
	}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return err
	}
	details := map[string]any{"action": "sync", "enabled": !deleted, "changes": []any{}}
	var changes []any
	fail := func(err error) error {
		details["changes"] = changes
		s.recordCFSystemAudit(context.WithoutCancel(ctx), "cloudflare.attack", p.SiteID, err, details)
		return err
	}
	if !deleted {
		zones, _, problems := s.collectCFZones(ctx, accounts)
		// An account that did not answer says nothing about its zones. Taking them for gone would
		// remove the protection in the middle of an attack; try again later instead.
		for _, pr := range problems {
			for _, row := range rows {
				if row.AccountID == pr.AccountID {
					return fail(&cloudflare.Error{Code: pr.Error})
				}
			}
		}
		groups, _ := cfAttackGroups(site, zones)
		current := map[string]cfAttackZoneGroup{}
		curDomains := []string{}
		for _, g := range groups {
			current[g.Zone.ID] = g
			curDomains = append(curDomains, g.Domains...)
		}
		stored := map[string]cfAttackRow{}
		oldDomains := []string{}
		for _, row := range rows {
			stored[row.ZoneID] = row
			oldDomains = append(oldDomains, row.Domains...)
		}
		if sameStringSet(curDomains, oldDomains) {
			return nil
		}
		rowsByZone := stored
		now := time.Now().UnixMilli()
		allZones := append([]string(nil), make([]string, 0)...)
		for zid := range rowsByZone {
			allZones = append(allZones, zid)
		}
		for zid := range current {
			if _, ok := rowsByZone[zid]; !ok {
				allZones = append(allZones, zid)
			}
		}
		sort.Strings(allZones)
		for _, zid := range allZones {
			row, hasRow := rowsByZone[zid]
			g, hasCurrent := current[zid]
			var z cfZoneRef
			if hasCurrent {
				z = g.Zone
			} else {
				acct, ok := s.cfAccountByID(accounts, row.AccountID)
				if !ok || acct.Token == "" {
					continue
				}
				z = cfZoneRef{Zone: cloudflare.Zone{ID: row.ZoneID, Name: row.ZoneName}, AccountID: acct.ID, AccountLabel: acct.Label, Token: acct.Token}
			}
			rulesetID, rule, found, rerr := s.cfAttackRuleState(ctx, z.Token, z.ID, p.SiteID)
			if rerr != nil {
				return fail(rerr)
			}
			if !hasCurrent {
				// A domain left this zone (or no domains of the site remain there).
				action := "missing"
				if found {
					if _, derr := s.cf.DeleteRulesetRule(ctx, z.Token, z.ID, rulesetID, rule.ID); derr != nil && cloudflare.CodeOf(derr) != cloudflare.CodeZoneMissing {
						return fail(derr)
					}
					action = "removed"
				}
				if err := s.deleteCFAttackRow(ctx, p.SiteID, z.ID); err != nil {
					return fail(err)
				}
				changes = append(changes, map[string]any{"zone_id": z.ID, "zone_name": z.Name, "action": action,
					"old_domains": row.Domains, "new_domains": []string{}, "old_security_level": "under_attack", "new_security_level": row.OldSecurityLevel})
				continue
			}
			if hasRow && sameStringSet(row.Domains, g.Domains) {
				continue
			}
			if hasRow {
				if !found {
					// The user deleted our rule in Cloudflare: drop our state, do not recreate.
					if err := s.deleteCFAttackRow(ctx, p.SiteID, z.ID); err != nil {
						return fail(err)
					}
					changes = append(changes, map[string]any{"zone_id": z.ID, "zone_name": z.Name, "action": "missing",
						"old_domains": row.Domains, "new_domains": g.Domains, "old_security_level": row.OldSecurityLevel, "new_security_level": ""})
					continue
				}
				oldDomains := row.Domains
				desired := cfAttackRule(p.SiteID, g.Domains)
				updated, uerr := s.cf.UpdateRulesetRule(ctx, z.Token, z.ID, rulesetID, rule.ID, desired)
				if uerr != nil {
					return fail(uerr)
				}
				row.RulesetID = rulesetID
				row.RuleID = cfRuleIDByRef(updated, cfAttackRef(p.SiteID), rule.ID)
				row.Domains = g.Domains
				row.UpdatedAt = now
				if err := s.saveCFAttackRow(ctx, row); err != nil {
					return fail(err)
				}
				changes = append(changes, map[string]any{"zone_id": z.ID, "zone_name": z.Name, "action": "updated",
					"old_domains": oldDomains, "new_domains": g.Domains, "old_security_level": row.OldSecurityLevel, "new_security_level": cfUnderAttackValue})
				continue
			}
			// Domain added in a new zone while the site's attack mode is active: add a rule.
			oldLevel, lerr := s.cf.ZoneSecurityLevel(ctx, z.Token, z.ID)
			if lerr != nil {
				return fail(lerr)
			}
			desired := cfAttackRule(p.SiteID, g.Domains)
			var ruleID string
			if rulesetID == "" {
				created, cerr := s.cf.CreateRuleset(ctx, z.Token, z.ID, cfAttackRulesetName, cfAttackPhase, []cloudflare.RulesetRule{desired})
				if cerr != nil {
					return fail(cerr)
				}
				rulesetID = created.ID
				ruleID = cfRuleIDByRef(created, cfAttackRef(p.SiteID), "")
				if ruleID == "" && len(created.Rules) > 0 {
					ruleID = created.Rules[0].ID
				}
			} else {
				added, aerr := s.cf.AddRulesetRule(ctx, z.Token, z.ID, rulesetID, desired)
				if aerr != nil {
					return fail(aerr)
				}
				ruleID = cfRuleIDByRef(added, cfAttackRef(p.SiteID), "")
			}
			nr := cfAttackRow{SiteID: p.SiteID, ZoneID: z.ID, ZoneName: z.Name, AccountID: z.AccountID,
				RulesetID: rulesetID, RuleID: ruleID, OldSecurityLevel: oldLevel, Domains: g.Domains, EnabledAt: now, UpdatedAt: now}
			if err := s.saveCFAttackRow(ctx, nr); err != nil {
				return fail(err)
			}
			changes = append(changes, map[string]any{"zone_id": z.ID, "zone_name": z.Name, "action": "created",
				"old_domains": []string{}, "new_domains": g.Domains, "old_security_level": oldLevel, "new_security_level": cfUnderAttackValue})
		}
		details["changes"] = changes
		s.recordCFSystemAudit(context.WithoutCancel(ctx), "cloudflare.attack", p.SiteID, nil, details)
		return nil
	}
	// Deleted site: remove every rule we still remember.
	for _, row := range rows {
		acct, ok := s.cfAccountByID(accounts, row.AccountID)
		action := "missing"
		if ok && acct.Token != "" {
			z := cfZoneRef{Zone: cloudflare.Zone{ID: row.ZoneID, Name: row.ZoneName}, AccountID: acct.ID, AccountLabel: acct.Label, Token: acct.Token}
			rulesetID, rule, found, rerr := s.cfAttackRuleState(ctx, acct.Token, z.ID, p.SiteID)
			if rerr != nil {
				return fail(rerr)
			}
			if found {
				if _, derr := s.cf.DeleteRulesetRule(ctx, acct.Token, z.ID, rulesetID, rule.ID); derr != nil && cloudflare.CodeOf(derr) != cloudflare.CodeZoneMissing {
					return fail(derr)
				}
				action = "removed"
			}
		}
		if err := s.deleteCFAttackRow(ctx, p.SiteID, row.ZoneID); err != nil {
			return fail(err)
		}
		changes = append(changes, map[string]any{"zone_id": row.ZoneID, "zone_name": row.ZoneName, "action": action,
			"old_domains": row.Domains, "new_domains": []string{}, "old_security_level": row.OldSecurityLevel, "new_security_level": ""})
	}
	details["changes"] = changes
	s.recordCFSystemAudit(context.WithoutCancel(ctx), "cloudflare.attack", p.SiteID, nil, details)
	return nil
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := sortedStrings(a), sortedStrings(b)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
