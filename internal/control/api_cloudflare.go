package control

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func (s *Server) cloudflareRoutes() []route {
	return []route{
		{http.MethodGet, "/api/cloudflare/accounts", true, s.listCloudflareAccounts},
		{http.MethodPost, "/api/cloudflare/accounts", true, s.addCloudflareAccount},
		{http.MethodDelete, "/api/cloudflare/accounts/{account}", true, s.removeCloudflareAccount},
		{http.MethodGet, "/api/sites/{id}/cloudflare", true, s.getSiteCloudflare},
		{http.MethodPut, "/api/sites/{id}/cloudflare", true, s.putSiteCloudflare},
		{http.MethodPost, "/api/sites/{id}/cloudflare/purge", true, s.purgeSiteCloudflare},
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
		case cloudflare.CodeTimeout, cloudflare.CodeAPI:
			status = http.StatusBadGateway
		}
		writeError(w, status, ce.Code, ce.Params)
		return
	}
	s.writeDomainError(w, r, err)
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
	info, err := s.cf.VerifyToken(r.Context(), token)
	s.audited(r, "cloudflare.account_connected", "", err, map[string]any{"label": label})
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	var expires *int64
	if info.ExpiresOn != nil && *info.ExpiresOn != "" {
		if t, perr := time.Parse(time.RFC3339, *info.ExpiresOn); perr == nil {
			ms := t.UnixMilli()
			expires = &ms
		}
	}
	now := time.Now().UnixMilli()
	ctx := r.Context()
	var id string
	err = func() error {
		err := s.db.R.QueryRowContext(ctx, `SELECT id FROM cloudflare_accounts WHERE token_id = ?`, info.ID).Scan(&id)
		switch {
		case err == nil:
			if _, err := s.db.W.ExecContext(ctx, `UPDATE cloudflare_accounts SET label = ?, token_expires_on = ? WHERE id = ?`, label, expires, id); err != nil {
				return err
			}
		case errors.Is(err, sql.ErrNoRows):
			id = newCFAccountID()
			if _, err := s.db.W.ExecContext(ctx, `INSERT INTO cloudflare_accounts (id, label, token_id, token_expires_on, created_at)
				VALUES (?, ?, ?, ?, ?)`, id, label, info.ID, expires, now); err != nil {
				return err
			}
		default:
			return err
		}
		if err := s.secrets.Set(ctx, cfTokenSecret(id), token); err != nil {
			_, _ = s.db.W.ExecContext(context.WithoutCancel(ctx), `DELETE FROM cloudflare_accounts WHERE id = ?`, id)
			return err
		}
		return nil
	}()
	if err != nil {
		s.audited(r, "cloudflare.account_connected", id, err, map[string]any{"label": label})
		s.writeDomainError(w, r, err)
		return
	}
	s.audited(r, "cloudflare.account_connected", id, nil, map[string]any{"label": label})
	writeJSON(w, http.StatusCreated, cfAccountView{ID: id, Label: label, TokenHint: secrets.Hint(token),
		TokenExpiresOn: expires, CreatedAt: now})
}

func (s *Server) removeCloudflareAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("account")
	err := func() error {
		if _, err := s.db.W.ExecContext(r.Context(), `DELETE FROM cloudflare_accounts WHERE id = ?`, id); err != nil {
			return err
		}
		return s.secrets.Delete(r.Context(), cfTokenSecret(id))
	}()
	s.audited(r, "cloudflare.account_removed", id, err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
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
	row, err := s.loadCFSite(r.Context(), site.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	enabling := *in.AutoPurge && !row.AutoPurge
	row.AutoPurge = *in.AutoPurge
	if enabling {
		row.KnownHosts = domainNames(site)
	}
	err = s.saveCFSite(r.Context(), site.ID, row)
	s.audited(r, "cloudflare.settings", site.ID, err, map[string]any{"auto_purge": row.AutoPurge})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"auto_purge": row.AutoPurge})
}

func (s *Server) purgeSiteCloudflare(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	row, err := s.loadCFSite(r.Context(), site.ID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	current := domainNames(site)
	hosts := uniqueHosts(current, row.KnownHosts)
	res, perr := s.purgeCFHosts(r.Context(), hosts)
	now := time.Now().UnixMilli()
	if perr != nil {
		code := cloudflare.CodeOf(perr)
		if code == "" {
			code = cloudflare.CodeAPI
		}
		if code != cloudflare.CodeNotConfigured {
			if uerr := s.updateCFPurgeResult(r.Context(), site.ID, &row, now, "failed", code); uerr != nil {
				s.log.Error("cannot store cloudflare purge result", "site", site.ID, "error", uerr)
			}
		}
		s.audited(r, "cloudflare.purge", site.ID, perr, map[string]any{"hosts": hosts, "zones": len(res.Zones),
			"unmatched": res.Unmatched})
		if len(res.Zones) > 0 {
			// Partial failure per zone: the report is still a valid 200 answer.
			writeJSON(w, http.StatusOK, res)
			return
		}
		s.writeCloudflareError(w, r, perr)
		return
	}
	row.KnownHosts = uniqueHosts(current)
	if err := s.updateCFPurgeResult(r.Context(), site.ID, &row, now, "accepted", ""); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.audited(r, "cloudflare.purge", site.ID, nil, map[string]any{"hosts": hosts, "zones": len(res.Zones),
		"unmatched": res.Unmatched})
	writeJSON(w, http.StatusOK, res)
}
