package control

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const codeCFAccountNotFound = "cloudflare.account_not_found"

func (s *Server) cloudflareRoutes() []route {
	return []route{
		{http.MethodGet, "/api/cloudflare/accounts", true, s.listCloudflareAccounts},
		{http.MethodPost, "/api/cloudflare/accounts", true, s.addCloudflareAccount},
		{http.MethodDelete, "/api/cloudflare/accounts/{account}", true, s.removeCloudflareAccount},
		{http.MethodPost, "/api/cloudflare/accounts/{account}/check", true, s.checkCloudflareAccount},
		{http.MethodPost, "/api/cloudflare/accounts/{account}/check/{permission}", true, s.checkCloudflarePermission},
		{http.MethodGet, "/api/cloudflare/zones", true, s.listFreeCloudflareZones},
		{http.MethodGet, "/api/cloudflare/dns/preview", true, s.previewNewSiteDNS},
		{http.MethodGet, "/api/sites/{id}/cloudflare", true, s.getSiteCloudflare},
		{http.MethodPut, "/api/sites/{id}/cloudflare", true, s.putSiteCloudflare},
		{http.MethodPost, "/api/sites/{id}/cloudflare/purge", true, s.purgeSiteCloudflare},
		{http.MethodGet, "/api/sites/{id}/cloudflare/dns/preview", true, s.previewSiteCloudflareDNS},
		{http.MethodPost, "/api/sites/{id}/cloudflare/dns/apply", true, s.applySiteCloudflareDNS},
		{http.MethodGet, "/api/sites/{id}/cloudflare/protection", true, s.getSiteCloudflareProtection},
		{http.MethodPut, "/api/sites/{id}/cloudflare/attack", true, s.putSiteCloudflareAttack},
		{http.MethodPost, "/api/sites/{id}/cloudflare/bot/preview", true, s.previewSiteCloudflareBot},
		{http.MethodPost, "/api/sites/{id}/cloudflare/bot/apply", true, s.applySiteCloudflareBot},
		{http.MethodPost, "/api/sites/{id}/cloudflare/certificate", true, s.issueSiteCertificate},
		{http.MethodDelete, "/api/sites/{id}/cloudflare/certificate", true, s.removeSiteCertificate},
	}
}

type cfAccountView struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	TokenHint      string `json:"token_hint"`
	TokenExpiresOn *int64 `json:"token_expires_on,omitempty"`
	CreatedAt      int64  `json:"created_at"`
}

func (s *Server) writeCloudflareError(w http.ResponseWriter, r *http.Request, err error) {
	var ce *cloudflare.Error
	if errors.As(err, &ce) {
		status := http.StatusUnprocessableEntity
		switch ce.Code {
		case cloudflare.CodeRateLimited:
			status = http.StatusTooManyRequests
			if ra, ok := ce.Params["retry_after"]; ok {
				if n, ok := ra.(int); ok {
					w.Header().Set("Retry-After", strconv.Itoa(n))
				}
			}
		case cloudflare.CodeTimeout, cloudflare.CodeAPI, cloudflare.CodeDNSRestoreFailed:
			status = http.StatusBadGateway
		case codeCFAccountNotFound, cloudflare.CodeDomainNotFound, cloudflare.CodeCertNotFound:
			status = http.StatusNotFound
		case cloudflare.CodeDNSChanged, cloudflare.CodeDNSRecordMissing, cloudflare.CodeProtectionChanged, cloudflare.CodeBotNotManaged:
			status = http.StatusConflict
		}
		writeError(w, status, ce.Code, ce.Params)
		return
	}
	s.writeDomainError(w, r, err)
}

func tokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:16])
}

func (s *Server) listCloudflareAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.cloudflareAccounts(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	out := []cfAccountView{}
	for _, a := range accounts {
		hint := ""
		if a.Token != "" {
			hint = secrets.Hint(a.Token)
		}
		out = append(out, cfAccountView{ID: a.ID, Label: a.Label, TokenHint: hint,
			TokenExpiresOn: a.TokenExpiresOn, CreatedAt: a.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// verifyCloudflareToken checks a token with /user/tokens/verify. Some tokens (for example
// account-owned tokens) are not accepted there; a token that can list zones is valid too, with
// a stable fingerprint as its token id.
func (s *Server) verifyCloudflareToken(ctx context.Context, token string) (tokenID string, expires *int64, err error) {
	info, verr := s.cf.VerifyToken(ctx, token)
	if verr == nil {
		if info.ExpiresOn != nil && *info.ExpiresOn != "" {
			if t, perr := time.Parse(time.RFC3339, *info.ExpiresOn); perr == nil {
				ms := t.UnixMilli()
				expires = &ms
			}
		}
		return info.ID, expires, nil
	}
	code := cloudflare.CodeOf(verr)
	if code == cloudflare.CodeTokenInvalid || code == cloudflare.CodeTokenInactive {
		if _, zerr := s.cf.ListZones(ctx, token); zerr == nil {
			return "sha256:" + tokenFingerprint(token), nil, nil
		}
	}
	return "", nil, verr
}

func (s *Server) addCloudflareAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
		Label string `json:"label"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	token := strings.TrimSpace(in.Token)
	label := strings.TrimSpace(in.Label)
	if token == "" || len(token) > 500 || strings.ContainsAny(token, " \t\r\n") {
		err := &cloudflare.Error{Code: cloudflare.CodeTokenInvalid}
		s.audited(r, "cloudflare.account_connected", "", err, map[string]any{"label": label})
		s.writeCloudflareError(w, r, err)
		return
	}
	if len(label) > 100 || strings.ContainsAny(label, "\r\n") {
		writeError(w, http.StatusUnprocessableEntity, "cloudflare.label_invalid", nil)
		return
	}
	ctx := r.Context()
	tokenID, expires, err := s.verifyCloudflareToken(ctx, token)
	if err != nil {
		s.audited(r, "cloudflare.account_connected", "", err, map[string]any{"label": label})
		s.writeCloudflareError(w, r, err)
		return
	}
	now := time.Now().UnixMilli()
	var id string
	var createdAt int64
	inserted := false
	err = func() error {
		err := s.db.R.QueryRowContext(ctx, `SELECT id, created_at FROM cloudflare_accounts WHERE token_id = ?`, tokenID).Scan(&id, &createdAt)
		switch {
		case err == nil:
			if _, err := s.db.W.ExecContext(ctx, `UPDATE cloudflare_accounts SET label = ?, token_expires_on = ? WHERE id = ?`, label, expires, id); err != nil {
				return err
			}
		case errors.Is(err, sql.ErrNoRows):
			id = newCFAccountID()
			createdAt = now
			inserted = true
			if _, err := s.db.W.ExecContext(ctx, `INSERT INTO cloudflare_accounts (id, label, token_id, token_expires_on, created_at)
				VALUES (?, ?, ?, ?, ?)`, id, label, tokenID, expires, now); err != nil {
				return err
			}
		default:
			return err
		}
		if err := s.secrets.Set(ctx, cfTokenSecret(id), token); err != nil {
			// Only a newly created row is rolled back; an updated account keeps its row (and
			// its old secret) when the new secret cannot be written.
			if inserted {
				_, _ = s.db.W.ExecContext(context.WithoutCancel(ctx), `DELETE FROM cloudflare_accounts WHERE id = ?`, id)
			}
			return err
		}
		return nil
	}()
	s.audited(r, "cloudflare.account_connected", id, err, map[string]any{"label": label})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.invalidateCFZoneCache()
	writeJSON(w, http.StatusCreated, cfAccountView{ID: id, Label: label, TokenHint: secrets.Hint(token),
		TokenExpiresOn: expires, CreatedAt: createdAt})
}

func (s *Server) removeCloudflareAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("account")
	ctx := r.Context()
	var one int
	err := s.db.R.QueryRowContext(ctx, `SELECT 1 FROM cloudflare_accounts WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		nf := &cloudflare.Error{Code: codeCFAccountNotFound}
		s.audited(r, "cloudflare.account_removed", id, nf, nil)
		s.writeCloudflareError(w, r, nf)
		return
	}
	if err == nil {
		err = func() error {
			if _, err := s.db.W.ExecContext(ctx, `DELETE FROM cloudflare_accounts WHERE id = ?`, id); err != nil {
				return err
			}
			return s.secrets.Delete(ctx, cfTokenSecret(id))
		}()
	}
	s.audited(r, "cloudflare.account_removed", id, err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.invalidateCFZoneCache()
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}

func (s *Server) getSiteCloudflare(w http.ResponseWriter, r *http.Request) {
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	view, err := s.cloudflareSiteStatus(r.Context(), site)
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) putSiteCloudflare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AutoPurge *bool `json:"auto_purge"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.AutoPurge == nil {
		writeError(w, http.StatusUnprocessableEntity, "cloudflare.settings_invalid", nil)
		return
	}
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	err = s.setCFAutoPurge(r.Context(), site.ID, *in.AutoPurge, domainNames(site))
	s.audited(r, "cloudflare.settings", site.ID, err, map[string]any{"auto_purge": *in.AutoPurge})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"auto_purge": *in.AutoPurge})
}

func (s *Server) purgeSiteCloudflare(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	ctx := r.Context()
	site, err := s.pub.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	row, err := s.loadCFSite(ctx, site.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	current := domainNames(site)
	hosts := uniqueHosts(current, row.KnownHosts)
	res, perr := s.purgeCFHosts(ctx, hosts)
	now := time.Now().UnixMilli()
	status, code := "accepted", ""
	if perr != nil {
		status = "failed"
		code = cloudflare.CodeOf(perr)
		if code == "" {
			code = cloudflare.CodeAPI
		}
	}
	known := cfKnownAfterAttempt(current, row.KnownHosts, perr == nil)
	if uerr := s.updateCFPurgeOutcome(ctx, site.ID, now, status, code, known); uerr != nil {
		s.log.Error("cannot store cloudflare purge result", "site", site.ID, "error", uerr)
		if perr == nil {
			s.writeDomainError(w, r, uerr)
			return
		}
	}
	s.audited(r, "cloudflare.purge", site.ID, perr, map[string]any{"hosts": hosts, "zones": len(res.Zones),
		"unmatched": res.Unmatched, "account_problems": len(res.AccountProblems)})
	if perr != nil && len(res.Zones) == 0 {
		s.writeCloudflareError(w, r, perr)
		return
	}
	// Partial failure per zone (or some accounts reported): the report is still a valid
	// 200 answer and includes the failed zones / account_problems.
	writeJSON(w, http.StatusOK, res)
}
