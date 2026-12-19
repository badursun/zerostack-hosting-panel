package control

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/gitsrc"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func (s *Server) gitAccountRoutes() []route {
	return []route{
		{http.MethodGet, "/api/git/accounts", true, s.listGitAccounts},
		{http.MethodPost, "/api/git/accounts", true, s.addGitAccount},
		{http.MethodDelete, "/api/git/accounts/{account}", true, s.removeGitAccount},
		{http.MethodGet, "/api/git/accounts/{account}/repos", true, s.listGitRepos},
		{http.MethodGet, "/api/git/accounts/{account}/branches", true, s.listGitBranches},
	}
}

type gitAccountView struct {
	ID        string `json:"id"`
	Provider  string `json:"provider"`
	Host      string `json:"host"`
	Login     string `json:"login"`
	Sites     int    `json:"sites"`
	CreatedAt int64  `json:"created_at"`
}

func accountSecret(id string) string { return "git.account." + id }

var errNoAccount = &publish.Error{Code: "git.account_not_found"}

// gitAccount loads a connected account with its token.
func (s *Server) gitAccount(ctx context.Context, id string) (*gitsrc.Account, error) {
	var a gitsrc.Account
	err := s.db.R.QueryRowContext(ctx, `SELECT provider, host FROM git_accounts WHERE id = ?`, id).Scan(&a.Provider, &a.Host)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoAccount
	}
	if err != nil {
		return nil, err
	}
	a.Token, err = s.secrets.Get(ctx, accountSecret(id))
	return &a, err
}

func (s *Server) listGitAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.QueryContext(r.Context(), `SELECT a.id, a.provider, a.host, a.login, a.created_at,
		(SELECT count(*) FROM site_sources x JOIN sites s ON s.id = x.site_id WHERE x.account_id = a.id AND s.deleted_at IS NULL)
		FROM git_accounts a ORDER BY a.created_at`)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer rows.Close()
	out := []gitAccountView{}
	for rows.Next() {
		var a gitAccountView
		if err := rows.Scan(&a.ID, &a.Provider, &a.Host, &a.Login, &a.CreatedAt, &a.Sites); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// addGitAccount checks a token with the provider and stores it encrypted. Connecting the
// same account again replaces its token.
func (s *Server) addGitAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string `json:"provider"`
		Host     string `json:"host"`
		Token    string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	host, err := gitsrc.NormalizeHost(in.Provider, in.Host)
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	acct := gitsrc.Account{Provider: in.Provider, Host: host, Token: strings.TrimSpace(in.Token)}
	if acct.Token == "" || len(acct.Token) > 1000 || strings.ContainsAny(acct.Token, " \r\n\t") {
		s.writeSourceError(w, r, gitsrc.ErrToken)
		return
	}
	login, err := acct.Login(r.Context())
	var id string
	if err == nil {
		id, err = s.saveGitAccount(r.Context(), acct, login)
	}
	s.audited(r, "git.account_connected", id, err, map[string]any{"provider": in.Provider, "host": host, "login": login})
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "login": login})
}

func (s *Server) saveGitAccount(ctx context.Context, acct gitsrc.Account, login string) (string, error) {
	var id string
	err := s.db.W.QueryRowContext(ctx, `SELECT id FROM git_accounts WHERE provider = ? AND host = ? AND login = ?`,
		acct.Provider, acct.Host, login).Scan(&id)
	known := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		b := make([]byte, 8)
		rand.Read(b)
		id = "g_" + hex.EncodeToString(b)
	} else if err != nil {
		return "", err
	}
	// The token first: an account must never be listed without one.
	if err := s.secrets.Set(ctx, accountSecret(id), acct.Token); err != nil || known {
		return id, err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO git_accounts (id, provider, host, login, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, acct.Provider, acct.Host, login, time.Now().UnixMilli())
	return id, err
}

func (s *Server) removeGitAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("account")
	err := func() error {
		var sites int
		if err := s.db.W.QueryRowContext(r.Context(), `SELECT count(*) FROM site_sources x JOIN sites s ON s.id = x.site_id
			WHERE x.account_id = ? AND s.deleted_at IS NULL`, id).Scan(&sites); err != nil {
			return err
		}
		if sites > 0 {
			return &publish.Error{Code: "git.account_in_use", Params: map[string]any{"count": sites}}
		}
		return s.db.Tx(r.Context(), func(t *sql.Tx) error {
			if _, err := t.ExecContext(r.Context(), `UPDATE site_sources SET account_id = NULL WHERE account_id = ?`, id); err != nil {
				return err
			}
			_, err := t.ExecContext(r.Context(), `DELETE FROM git_accounts WHERE id = ?`, id)
			return err
		})
	}()
	if err == nil {
		err = s.secrets.Delete(r.Context(), accountSecret(id))
	}
	s.audited(r, "git.account_removed", id, err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}

func (s *Server) listGitRepos(w http.ResponseWriter, r *http.Request) {
	acct, err := s.gitAccount(r.Context(), r.PathValue("account"))
	var repos []gitsrc.Repo
	if err == nil {
		repos, err = acct.Repos(r.Context())
	}
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func (s *Server) listGitBranches(w http.ResponseWriter, r *http.Request) {
	acct, err := s.gitAccount(r.Context(), r.PathValue("account"))
	var branches []string
	if err == nil {
		branches, err = acct.Branches(r.Context(), r.URL.Query().Get("repo"))
	}
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"branches": branches})
}
