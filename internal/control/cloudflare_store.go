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

// cfSiteRow is the per-site Cloudflare setting.
type cfSiteRow struct {
	AutoPurge       bool
	KnownHosts      []string
	LastPurgeAt     *int64
	LastPurgeStatus string
	LastPurgeError  string
}

func (s *Server) loadCFSite(ctx context.Context, siteID string) (cfSiteRow, error) {
	row := cfSiteRow{KnownHosts: []string{}}
	var auto int
	var known string
	err := s.db.R.QueryRowContext(ctx, `SELECT auto_purge, known_hosts, last_purge_at, last_purge_status, last_purge_error
		FROM site_cloudflare WHERE site_id = ?`, siteID).Scan(&auto, &known, &row.LastPurgeAt, &row.LastPurgeStatus, &row.LastPurgeError)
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

func (s *Server) saveCFSite(ctx context.Context, siteID string, row cfSiteRow) error {
	known, err := json.Marshal(row.KnownHosts)
	if err != nil {
		return err
	}
	if row.KnownHosts == nil {
		known = []byte("[]")
	}
	auto := 0
	if row.AutoPurge {
		auto = 1
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_cloudflare
		(site_id, auto_purge, known_hosts, last_purge_at, last_purge_status, last_purge_error)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(site_id) DO UPDATE SET
		auto_purge = excluded.auto_purge, known_hosts = excluded.known_hosts,
		last_purge_at = excluded.last_purge_at, last_purge_status = excluded.last_purge_status,
		last_purge_error = excluded.last_purge_error`,
		siteID, auto, string(known), row.LastPurgeAt, row.LastPurgeStatus, row.LastPurgeError)
	return err
}

// updateCFPurgeResult stores the last purge outcome for a site.
func (s *Server) updateCFPurgeResult(ctx context.Context, siteID string, row *cfSiteRow, at int64, status, errCode string) error {
	row.LastPurgeAt = &at
	row.LastPurgeStatus = status
	row.LastPurgeError = errCode
	return s.saveCFSite(ctx, siteID, *row)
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

// collectCFZones lists every zone of every connected account. Fatal errors (invalid token,
// network, rate limit) are returned; missing permissions are collected so the panel can show
// which token permission is missing.
func (s *Server) collectCFZones(ctx context.Context, accounts []cfAccount) (zones []cfZoneRef, missing []string, err error) {
	seenMissing := map[string]bool{}
	for _, acct := range accounts {
		if acct.Token == "" {
			continue
		}
		list, zerr := s.cf.ListZones(ctx, acct.Token)
		if zerr != nil {
			if cloudflare.CodeOf(zerr) == cloudflare.CodeMissingPermission {
				var ce *cloudflare.Error
				if errors.As(zerr, &ce) {
					if p, _ := ce.Params["permission"].(string); p != "" && !seenMissing[p] {
						seenMissing[p] = true
						missing = append(missing, p)
					}
				}
				continue
			}
			return nil, missing, zerr
		}
		for _, z := range list {
			zones = append(zones, cfZoneRef{Zone: z, AccountID: acct.ID, AccountLabel: acct.Label, Token: acct.Token})
		}
	}
	return zones, missing, nil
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
