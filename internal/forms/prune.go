package forms

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// PruneStats summarizes one prune run.
type PruneStats struct {
	Wiped   int64 `json:"wiped"`
	Deleted int64 `json:"deleted"`
}

const pruneBatch = 500

// Prune deletes old text and rows in small portions: sent message text after the site's
// retention (immediately when 0), waiting/failed/quarantine messages after at least 7 days,
// old address salts, old trap counts and old mail log rows.
func (s *Service) Prune(ctx context.Context) (PruneStats, error) {
	var st PruneStats
	if err := s.requireStore(); err != nil {
		return st, err
	}
	now := s.now()
	// Salts for earlier days are never needed; make sure they are gone even if no request
	// arrived on the new day.
	if _, err := s.store.W.ExecContext(ctx, `DELETE FROM form_ip_salts WHERE day < ?`, dayKey(now, s.loc)); err != nil {
		return st, err
	}
	if _, err := s.store.W.ExecContext(ctx, `DELETE FROM form_mail_log WHERE sent_at < ?`, now.AddDate(0, 0, -7).UnixMilli()); err != nil {
		return st, err
	}
	if _, err := s.store.W.ExecContext(ctx, `DELETE FROM form_trap_counts WHERE day < ?`, dayKey(now.AddDate(0, 0, -60), s.loc)); err != nil {
		return st, err
	}

	retention := map[string]int{}
	deleted := map[string]bool{}
	rows, err := s.main.R.QueryContext(ctx, `SELECT id, forms_settings, deleted_at FROM sites`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var id string
		var raw sql.NullString
		var deletedAt sql.NullInt64
		if err := rows.Scan(&id, &raw, &deletedAt); err != nil {
			rows.Close()
			return st, err
		}
		if deletedAt.Valid {
			deleted[id] = true
			continue
		}
		days := DefaultRetentionDays
		if raw.Valid {
			if sett, perr := ParseSettings(json.RawMessage(raw.String)); perr == nil {
				days = sett.RetentionDays
			}
		}
		retention[id] = days
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	for id := range deleted {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		var n int64
		if err := s.store.R.QueryRowContext(ctx, `SELECT count(*) FROM form_messages WHERE site_id = ?`, id).Scan(&n); err != nil {
			return st, err
		}
		if err := s.DeleteSiteData(ctx, id); err != nil {
			return st, err
		}
		st.Deleted += n
	}
	// Include sites deleted from the panel that still have old form rows.
	siteIDs := map[string]bool{}
	for id := range retention {
		siteIDs[id] = true
	}
	srows, err := s.store.R.QueryContext(ctx, `SELECT DISTINCT site_id FROM form_messages`)
	if err == nil {
		for srows.Next() {
			var id string
			if srows.Scan(&id) == nil {
				if _, ok := retention[id]; !ok {
					retention[id] = DefaultRetentionDays
				}
				siteIDs[id] = true
			}
		}
		srows.Close()
	}

	for id := range siteIDs {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		days := retention[id]
		if days < 0 {
			days = DefaultRetentionDays
		}
		var sentCut int64
		if days == 0 {
			sentCut = now.UnixMilli() + 1
		} else {
			sentCut = now.AddDate(0, 0, -days).UnixMilli()
		}
		for {
			if err := ctx.Err(); err != nil {
				return st, err
			}
			ids, err := messageIDs(ctx, s.store.R, `site_id = ? AND state = 'sent'
				AND coalesce(sent_at, received_at) <= ?
				AND (size > 0 OR length(fields_enc) > 0 OR text_hash <> '' OR page <> '')
				ORDER BY id LIMIT ?`, id, sentCut, pruneBatch)
			if err != nil {
				return st, err
			}
			if len(ids) == 0 {
				break
			}
			if err := updateIDs(ctx, s.store, `UPDATE form_messages SET fields_enc = x'', size = 0, text_hash = '', page = ''
				WHERE id IN (%s)`, ids); err != nil {
				return st, err
			}
			st.Wiped += int64(len(ids))
		}

		keepDays := max(days, 7)
		if keepDays < 7 {
			keepDays = 7
		}
		oldCut := now.AddDate(0, 0, -keepDays).UnixMilli()
		for {
			if err := ctx.Err(); err != nil {
				return st, err
			}
			// Order does not matter for pruning; dropping it avoids a temp sort across the
			// three states while the index still bounds each batch.
			ids, err := messageIDs(ctx, s.store.R, `site_id = ? AND state IN ('waiting', 'failed', 'quarantine')
				AND received_at <= ? LIMIT ?`, id, oldCut, pruneBatch)
			if err != nil {
				return st, err
			}
			if len(ids) == 0 {
				break
			}
			if err := updateIDs(ctx, s.store, `DELETE FROM form_messages WHERE id IN (%s)`, ids); err != nil {
				return st, err
			}
			st.Deleted += int64(len(ids))
		}
	}
	return st, nil
}

func messageIDs(ctx context.Context, db *sql.DB, where string, args ...any) ([]int64, error) {
	q := `SELECT id FROM form_messages WHERE ` + where
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func updateIDs(ctx context.Context, store *Store, queryWithPlaceholder string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	q := strings.Replace(queryWithPlaceholder, "%s", ph, 1)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	_, err := store.W.ExecContext(ctx, q, args...)
	return err
}

// DeleteSiteData removes every stored form message, mail log row, trap count, health row
// and Turnstile secret of a deleted site, so deleted sites do not keep personal data until
// the general retention passes.
func (s *Service) DeleteSiteData(ctx context.Context, siteID string) error {
	if s == nil {
		return nil
	}
	if s.store != nil {
		for _, table := range []string{"form_messages", "form_mail_log", "form_trap_counts", "form_turnstile_health"} {
			if _, err := s.store.W.ExecContext(ctx, `DELETE FROM `+table+` WHERE site_id = ?`, siteID); err != nil {
				return err
			}
		}
	}
	if s.secrets != nil {
		if err := s.secrets.Delete(ctx, TurnstileSecretName(siteID)); err != nil {
			return err
		}
	}
	s.InvalidateSite(siteID)
	return nil
}
