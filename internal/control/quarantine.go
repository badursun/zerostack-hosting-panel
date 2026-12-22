package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
)

// crashQuarantine counts unclean exits for a site's parsing job. After two crashes for the
// same site, kind and content generation it quarantines the job so the scheduler stops
// retrying it until a new publication or an explicit manual run.
func (s *Server) crashQuarantine(ctx context.Context, kind string, raw []byte) (bool, error) {
	var p perfPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return false, nil
	}
	switch kind {
	case JobAnalyze, JobOptimize, JobLoadtest, JobImages, JobMinify:
	default:
		return false, nil
	}
	var gen int64
	err := s.db.R.QueryRowContext(ctx, `SELECT current_generation FROM sites WHERE id = ? AND deleted_at IS NULL`, p.SiteID).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	tx, err := s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var crashes, storedGen int64
	var quarantinedAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT crashes, generation, quarantined_at FROM job_quarantine WHERE kind = ? AND site_id = ?`, kind, p.SiteID).
		Scan(&crashes, &storedGen, &quarantinedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if storedGen != gen {
		crashes = 0
		quarantinedAt = sql.NullInt64{}
	}
	crashes++
	now := s.nowMillis()
	newly := false
	if crashes >= 2 && !quarantinedAt.Valid {
		quarantinedAt = sql.NullInt64{Int64: now, Valid: true}
		newly = true
	}
	var qArg any
	if quarantinedAt.Valid {
		qArg = quarantinedAt.Int64
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO job_quarantine (kind, site_id, crashes, generation, quarantined_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind, site_id) DO UPDATE SET crashes = excluded.crashes, generation = excluded.generation,
			quarantined_at = excluded.quarantined_at, updated_at = excluded.updated_at`,
		kind, p.SiteID, crashes, gen, qArg, now); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	quarantined := quarantinedAt.Valid
	if newly {
		action := "site.job_quarantined"
		if kind == JobAnalyze {
			action = "site.analyze_quarantined"
		}
		if err := s.audit.Record(ctx, audit.Entry{
			Actor: "system", Action: action, Target: p.SiteID, Result: audit.Failed,
			Details: map[string]any{"kind": kind, "crashes": crashes, "generation": gen},
		}); err != nil && s.log != nil {
			s.log.Warn("quarantine audit write failed", "site", p.SiteID, "kind", kind, "error", err)
		}
	}
	return quarantined, nil
}

func (s *Server) clearQuarantine(ctx context.Context, kind, siteID string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM job_quarantine WHERE kind = ? AND site_id = ?`, kind, siteID)
	return err
}

func (s *Server) quarantinedKinds(ctx context.Context, siteID string) (map[string]bool, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT q.kind FROM job_quarantine q JOIN sites s ON s.id = q.site_id
		WHERE q.site_id = ? AND q.quarantined_at IS NOT NULL AND q.generation = s.current_generation`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			return nil, err
		}
		out[kind] = true
	}
	return out, rows.Err()
}
