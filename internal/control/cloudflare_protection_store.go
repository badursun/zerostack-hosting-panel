package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
)

// Storage for the Cloudflare protection features (P11 extension): per-site Under Attack
// rules and the per-zone bot protection snapshot.

type cfAttackRow struct {
	SiteID           string
	ZoneID           string
	ZoneName         string
	AccountID        string
	RulesetID        string
	RuleID           string
	OldSecurityLevel string
	Domains          []string
	EnabledAt        int64
	UpdatedAt        int64
}

func (s *Server) loadCFAttackRows(ctx context.Context, siteID string) ([]cfAttackRow, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT site_id, zone_id, zone_name, account_id, ruleset_id, rule_id,
		old_security_level, domains, enabled_at, updated_at FROM site_cloudflare_attack WHERE site_id = ? ORDER BY zone_id`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cfAttackRow{}
	for rows.Next() {
		var r cfAttackRow
		var domains string
		if err := rows.Scan(&r.SiteID, &r.ZoneID, &r.ZoneName, &r.AccountID, &r.RulesetID, &r.RuleID,
			&r.OldSecurityLevel, &domains, &r.EnabledAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Domains = []string{}
		if domains != "" {
			_ = json.Unmarshal([]byte(domains), &r.Domains)
		}
		if r.Domains == nil {
			r.Domains = []string{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Server) loadCFAttackRow(ctx context.Context, siteID, zoneID string) (cfAttackRow, bool, error) {
	rows, err := s.loadCFAttackRows(ctx, siteID)
	if err != nil {
		return cfAttackRow{}, false, err
	}
	for _, r := range rows {
		if r.ZoneID == zoneID {
			return r, true, nil
		}
	}
	return cfAttackRow{}, false, nil
}

func (s *Server) saveCFAttackRow(ctx context.Context, r cfAttackRow) error {
	domains, err := json.Marshal(sortedStrings(r.Domains))
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_cloudflare_attack
		(site_id, zone_id, zone_name, account_id, ruleset_id, rule_id, old_security_level, domains, enabled_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(site_id, zone_id) DO UPDATE SET
			zone_name = excluded.zone_name, account_id = excluded.account_id, ruleset_id = excluded.ruleset_id,
			rule_id = excluded.rule_id, old_security_level = excluded.old_security_level,
			domains = excluded.domains, enabled_at = excluded.enabled_at, updated_at = excluded.updated_at`,
		r.SiteID, r.ZoneID, r.ZoneName, r.AccountID, r.RulesetID, r.RuleID, r.OldSecurityLevel, string(domains), r.EnabledAt, r.UpdatedAt)
	return err
}

func (s *Server) deleteCFAttackRow(ctx context.Context, siteID, zoneID string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM site_cloudflare_attack WHERE site_id = ? AND zone_id = ?`, siteID, zoneID)
	return err
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// cfBotFieldChange is one field changed by ZeroStack's bot protection profile.
type cfBotFieldChange struct {
	Field string `json:"field"`
	Old   any    `json:"old"`
	New   any    `json:"new"`
}

// cfBotSnapshotRow is the saved pre-enable state for a zone.
type cfBotSnapshotRow struct {
	ZoneID    string
	ZoneName  string
	AccountID string
	Plan      string
	Snapshot  []cfBotFieldChange
	EnabledAt int64
	UpdatedAt int64
}

func (s *Server) loadCFBotSnapshot(ctx context.Context, zoneID string) (cfBotSnapshotRow, bool, error) {
	var r cfBotSnapshotRow
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT zone_id, zone_name, account_id, plan, snapshot, enabled_at, updated_at
		FROM cloudflare_bot_protection WHERE zone_id = ?`, zoneID).Scan(&r.ZoneID, &r.ZoneName, &r.AccountID, &r.Plan, &raw, &r.EnabledAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	r.Snapshot = []cfBotFieldChange{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &r.Snapshot)
	}
	if r.Snapshot == nil {
		r.Snapshot = []cfBotFieldChange{}
	}
	return r, true, nil
}

func (s *Server) saveCFBotSnapshot(ctx context.Context, r cfBotSnapshotRow) error {
	if r.Snapshot == nil {
		r.Snapshot = []cfBotFieldChange{}
	}
	raw, err := json.Marshal(r.Snapshot)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO cloudflare_bot_protection
		(zone_id, zone_name, account_id, plan, snapshot, enabled_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(zone_id) DO UPDATE SET zone_name = excluded.zone_name, account_id = excluded.account_id,
			plan = excluded.plan, snapshot = excluded.snapshot, enabled_at = excluded.enabled_at, updated_at = excluded.updated_at`,
		r.ZoneID, r.ZoneName, r.AccountID, r.Plan, string(raw), r.EnabledAt, r.UpdatedAt)
	return err
}

func (s *Server) deleteCFBotSnapshot(ctx context.Context, zoneID string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM cloudflare_bot_protection WHERE zone_id = ?`, zoneID)
	return err
}
