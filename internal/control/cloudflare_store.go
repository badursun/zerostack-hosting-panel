package control

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// Cloudflare integration storage and helpers (ADR-0017, P11.1-2).

// CFJobPurge is the job kind that purges a site's hostnames after a publication.
const CFJobPurge = "cloudflare.purge"

func cfTokenSecret(id string) string { return "cloudflare.token." + id }

// cfAccount is a connected Cloudflare API token.
type cfAccount struct {
	ID             string
	Label          string
	TokenID        string
	TokenExpiresOn *int64
	CreatedAt      int64
	Token          string // only loaded for API calls; never serialized
}

// cloudflareAccounts returns the connected accounts with their decrypted tokens (for API
// calls). Callers must never log or return Token.
func (s *Server) cloudflareAccounts(ctx context.Context) ([]cfAccount, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, label, token_id, token_expires_on, created_at
		FROM cloudflare_accounts ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cfAccount
	for rows.Next() {
		var a cfAccount
		if err := rows.Scan(&a.ID, &a.Label, &a.TokenID, &a.TokenExpiresOn, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		tok, err := s.secrets.Get(ctx, cfTokenSecret(out[i].ID))
		if errors.Is(err, secrets.ErrNotFound) {
			continue // account row without secret: treated as unusable
		}
		if err != nil {
			return nil, err
		}
		out[i].Token = tok
	}
	return out, nil
}

// cfSiteRow is the per-site Cloudflare setting and last purge outcome.
type cfSiteRow struct {
	AutoPurge        bool
	KnownHosts       []string
	PurgeRequestedAt int64
	LastPurgeAt      *int64
	LastPurgeStatus  string
	LastPurgeError   string
}

func (s *Server) loadCFSite(ctx context.Context, siteID string) (cfSiteRow, error) {
	row := cfSiteRow{KnownHosts: []string{}}
	var auto int
	var known string
	err := s.db.R.QueryRowContext(ctx, `SELECT auto_purge, known_hosts, purge_requested_at, last_purge_at, last_purge_status, last_purge_error
		FROM site_cloudflare WHERE site_id = ?`, siteID).Scan(&auto, &known, &row.PurgeRequestedAt, &row.LastPurgeAt, &row.LastPurgeStatus, &row.LastPurgeError)
	if errors.Is(err, sql.ErrNoRows) {
		return row, nil
	}
	if err != nil {
		return row, err
	}
	row.AutoPurge = auto != 0
	if known != "" {
		_ = json.Unmarshal([]byte(known), &row.KnownHosts)
	}
	if row.KnownHosts == nil {
		row.KnownHosts = []string{}
	}
	return row, nil
}

// setCFAutoPurge writes only the auto_purge setting and, on the off→on transition, the
// site's current hostnames. Last purge columns, purge_requested_at and known_hosts of an
// already enabled site are never overwritten by a settings change.
func (s *Server) setCFAutoPurge(ctx context.Context, siteID string, autoPurge bool, currentHosts []string) error {
	known, err := json.Marshal(currentHosts)
	if err != nil {
		return err
	}
	if currentHosts == nil {
		known = []byte("[]")
	}
	auto := 0
	if autoPurge {
		auto = 1
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_cloudflare (site_id, auto_purge, known_hosts) VALUES (?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET
			auto_purge = excluded.auto_purge,
			known_hosts = CASE WHEN site_cloudflare.auto_purge = 0 AND excluded.auto_purge = 1
				THEN excluded.known_hosts ELSE site_cloudflare.known_hosts END`,
		siteID, auto, string(known))
	return err
}

// updateCFPurgeOutcome writes only the last purge columns and known_hosts; it never touches
// auto_purge or purge_requested_at (a purge finishing must not re-enable auto purge).
func (s *Server) updateCFPurgeOutcome(ctx context.Context, siteID string, at int64, status, errCode string, knownHosts []string) error {
	known, err := json.Marshal(knownHosts)
	if err != nil {
		return err
	}
	if knownHosts == nil {
		known = []byte("[]")
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_cloudflare
		(site_id, auto_purge, known_hosts, last_purge_at, last_purge_status, last_purge_error)
		VALUES (?, 0, ?, ?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET known_hosts = excluded.known_hosts,
			last_purge_at = excluded.last_purge_at, last_purge_status = excluded.last_purge_status,
			last_purge_error = excluded.last_purge_error`,
		siteID, string(known), at, status, errCode)
	return err
}

// markCFPurgeRequested records a publication change for the site and returns the timestamp.
func (s *Server) markCFPurgeRequested(ctx context.Context, siteID string, nowMs int64) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE site_cloudflare SET purge_requested_at = ? WHERE site_id = ? AND auto_purge = 1`, nowMs, siteID)
	return err
}

// clearCFPurgeRequested is called when a purge job starts: changes recorded up to now are
// covered by this run, anything newer stays set and triggers a follow-up.
func (s *Server) clearCFPurgeRequested(ctx context.Context, siteID string, upTo int64) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE site_cloudflare SET purge_requested_at = 0 WHERE site_id = ? AND purge_requested_at <= ?`, siteID, upTo)
	return err
}

// cfActivePurgeJob returns the pending or running purge job of a site, if any.
func (s *Server) cfActivePurgeJob(ctx context.Context, siteID string) (id int64, state string, found bool, err error) {
	err = s.db.R.QueryRowContext(ctx, `SELECT id, state FROM jobs
		WHERE kind = ? AND key LIKE ? AND state IN ('queued', 'running') ORDER BY id DESC LIMIT 1`,
		CFJobPurge, "cloudflare.purge:"+siteID+":%").Scan(&id, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return id, state, true, nil
}

func newCFAccountID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return "cf_" + hex.EncodeToString(b)
}

// cfZoneRef is a zone together with the account token that can read it.
type cfZoneRef struct {
	cloudflare.Zone
	AccountID    string
	AccountLabel string
	Token        string
}

// cfAccountProblem reports an account that could not be used (without stopping the others).
type cfAccountProblem struct {
	AccountID    string `json:"account_id"`
	AccountLabel string `json:"account_label"`
	Error        string `json:"error"`
}

// collectCFZones lists every zone of every connected account. A failing account is recorded
// in problems and the other accounts continue; missing permissions are collected so the
// panel can show which token permission is missing.
func (s *Server) collectCFZones(ctx context.Context, accounts []cfAccount) (zones []cfZoneRef, missing []string, problems []cfAccountProblem) {
	problems = []cfAccountProblem{}
	seenMissing := map[string]bool{}
	for _, acct := range accounts {
		if acct.Token == "" {
			problems = append(problems, cfAccountProblem{AccountID: acct.ID, AccountLabel: acct.Label, Error: cloudflare.CodeTokenInvalid})
			continue
		}
		list, zerr := s.cf.ListZones(ctx, acct.Token)
		if zerr != nil {
			code := cloudflare.CodeOf(zerr)
			if code == "" {
				code = cloudflare.CodeAPI
			}
			if code == cloudflare.CodeMissingPermission {
				var ce *cloudflare.Error
				if errors.As(zerr, &ce) {
					if p, _ := ce.Params["permission"].(string); p != "" && !seenMissing[p] {
						seenMissing[p] = true
						missing = append(missing, p)
					}
				}
			}
			problems = append(problems, cfAccountProblem{AccountID: acct.ID, AccountLabel: acct.Label, Error: code})
			s.log.Warn("cloudflare account failed", "account", acct.ID, "error", zerr.Error())
			continue
		}
		for _, z := range list {
			zones = append(zones, cfZoneRef{Zone: z, AccountID: acct.ID, AccountLabel: acct.Label, Token: acct.Token})
		}
	}
	return zones, missing, problems
}

// matchCFZone finds the longest-suffix zone among all connected accounts.
func matchCFZone(domain string, zones []cfZoneRef) (cfZoneRef, bool) {
	var best cfZoneRef
	found := false
	bestLen := -1
	bestAccount := ""
	for _, z := range zones {
		one, ok := cloudflare.MatchZone(domain, []cloudflare.Zone{z.Zone})
		if !ok {
			continue
		}
		nameLen := len(strings.TrimSuffix(strings.ToLower(one.Name), "."))
		if nameLen > bestLen || nameLen == bestLen && z.AccountID < bestAccount {
			best, bestLen, bestAccount, found = z, nameLen, z.AccountID, true
		}
	}
	return best, found
}

// uniqueHosts returns the normalized union preserving order, skipping invalid hosts.
func uniqueHosts(lists ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range lists {
		for _, h := range list {
			n, ok := cloudflare.NormalizeHost(h)
			if !ok || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// cfKnownAfterAttempt decides what known_hosts becomes after a purge attempt: on success only
// the still-current hostnames remain; on failure every attempted host stays remembered so it
// is retried/cleaned up even if it was already removed from the site.
func cfKnownAfterAttempt(current, previous []string, success bool) []string {
	if success {
		return uniqueHosts(current)
	}
	return uniqueHosts(current, previous)
}
