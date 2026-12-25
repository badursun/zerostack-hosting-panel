package control

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
	"github.com/badursun/zerostack-hosting-panel/internal/gitsrc"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func (s *Server) sourceRoutes() []route {
	return []route{
		{http.MethodPost, "/api/sites/from-url", true, s.createFromURL},
		{http.MethodPost, "/api/sites/from-git", true, s.createFromGit},
		{http.MethodPost, "/api/sites/{id}/content/url", true, s.replaceFromURL},
		{http.MethodGet, "/api/sites/{id}/source", true, s.getSource},
		{http.MethodPut, "/api/sites/{id}/source", true, s.putSource},
		{http.MethodDelete, "/api/sites/{id}/source", true, s.deleteSource},
		{http.MethodPost, "/api/sites/{id}/source/key", true, s.newDeployKey},
		{http.MethodPost, "/api/sites/{id}/source/webhook", true, s.newWebhookSecret},
		{http.MethodPost, "/api/sites/{id}/source/deploy", true, s.deployNow},
	}
}

func keySecret(site string) string  { return "git.key." + site }
func hookSecret(site string) string { return "git.hook." + site }

// writeSourceError maps fetch/git refusals; everything else goes to writeDomainError.
func (s *Server) writeSourceError(w http.ResponseWriter, r *http.Request, err error) {
	if s.writeDiskFull(w, r, err) {
		return
	}
	var fe *fetch.Error
	var ge *gitsrc.Error
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusUnprocessableEntity, fe.Code, nil)
	case errors.As(err, &ge):
		writeError(w, http.StatusUnprocessableEntity, ge.Code, nil)
	default:
		s.writeDomainError(w, r, err)
	}
}

func (s *Server) tmpFile(pattern string) (string, error) {
	dir := filepath.Join(s.cfg.DataDir, "control", "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	f.Close()
	return f.Name(), nil
}

// download fetches a ZIP from a URL into a temp file.
func (s *Server) download(ctx context.Context, rawURL string) (path, name string, err error) {
	path, err = s.tmpFile("url-*.zip")
	if err != nil {
		return "", "", err
	}
	name, err = s.fetcher.Download(ctx, rawURL, path)
	if err != nil {
		os.Remove(path)
		return "", "", err
	}
	return path, name, nil
}

type fromURLRequest struct {
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	OpensOn     string `json:"opens_on"`
	ExpiresOn   string `json:"expires_on"`
	URL         string `json:"url"`
	OwnerEmail  string `json:"owner_email"`
	OwnerNotice bool   `json:"owner_notice"`
	WWW         bool   `json:"www"`
}

func (s *Server) createFromURL(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	finishProgress, onProgress := s.beginUploadProgress(r)
	defer finishProgress()
	var in fromURLRequest
	if !readJSON(w, r, &in) {
		return
	}
	zipPath, name, err := s.download(r.Context(), in.URL)
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	defer os.Remove(zipPath)
	site, rep, err := s.pub.Create(r.Context(), publish.CreateInput{Name: in.Name, Domain: in.Domain, OpensOn: in.OpensOn,
		ExpiresOn: in.ExpiresOn, ZipPath: zipPath, Source: name, OwnerEmail: in.OwnerEmail, OwnerNotice: in.OwnerNotice, OnProgress: onProgress, WWW: in.WWW})
	s.audited(r, "site.create", site.ID, err, map[string]any{"files": rep.Files, "source": "url"})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"site": site, "report": rep})
}

// createFromGit publishes a new site from a repository and keeps the repository connected,
// so later deploys need no setup.
func (s *Server) createFromGit(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	finishProgress, onProgress := s.beginUploadProgress(r)
	defer finishProgress()
	var in struct {
		Name        string      `json:"name"`
		Domain      string      `json:"domain"`
		OpensOn     string      `json:"opens_on"`
		ExpiresOn   string      `json:"expires_on"`
		Source      sourceInput `json:"source"`
		OwnerEmail  string      `json:"owner_email"`
		OwnerNotice bool        `json:"owner_notice"`
		WWW         bool        `json:"www"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Source.AutoDeploy = false // needs the webhook, which needs the site
	src, acct, err := s.parseSource(r.Context(), in.Source)
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	zipPath, res, err := s.fetchGit(r.Context(), src, nil, "", acct)
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	defer os.Remove(zipPath)
	site, rep, err := s.pub.Create(r.Context(), publish.CreateInput{Name: in.Name, Domain: in.Domain, OpensOn: in.OpensOn,
		ExpiresOn: in.ExpiresOn, ZipPath: zipPath, Source: releaseSource(src, res), OwnerEmail: in.OwnerEmail, OwnerNotice: in.OwnerNotice, OnProgress: onProgress, WWW: in.WWW})
	s.audited(r, "site.create", site.ID, err, map[string]any{"files": rep.Files, "source": "git", "repo": src.Repo})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// The site is online; failing to remember its repository must not report a failure.
	ctx := context.WithoutCancel(r.Context())
	if err := s.saveSource(ctx, site.ID, src, in.Source); err != nil {
		s.log.Error("cannot save git source", "site", site.ID, "error", err)
	} else if _, err := s.db.W.ExecContext(ctx, `UPDATE site_sources SET last_commit = ?, last_deploy_at = ? WHERE site_id = ?`,
		res.Commit, time.Now().UnixMilli(), site.ID); err != nil {
		s.log.Error("cannot save git source", "site", site.ID, "error", err)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"site": site, "report": rep})
}

func (s *Server) replaceFromURL(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	var in struct {
		URL     string `json:"url"`
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Confirm != "replace-all" {
		writeError(w, http.StatusUnprocessableEntity, "site.replace_confirmation", nil)
		return
	}
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	zipPath, name, err := s.download(r.Context(), in.URL)
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	defer os.Remove(zipPath)
	rep, err := s.pub.DeployContent(r.Context(), id, zipPath, "url", name)
	s.audited(r, "site.replace_content", id, err, map[string]any{"files": rep.Files, "source": "url"})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

type sourceView struct {
	Configured   bool       `json:"configured"`
	Repo         string     `json:"repo"`
	Branch       string     `json:"branch"`
	Subdir       string     `json:"subdir"`
	AutoDeploy   bool       `json:"auto_deploy"`
	SSH          bool       `json:"ssh"`
	PublicKey    string     `json:"public_key,omitempty"`
	AccountID    string     `json:"account_id,omitempty"`
	WebhookURL   string     `json:"webhook_url"`
	WebhookReady bool       `json:"webhook_ready"`
	LastCommit   string     `json:"last_commit,omitempty"`
	LastDeployAt *time.Time `json:"last_deploy_at,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	Version      string     `json:"version"`
}

type sourceRow struct {
	gitsrc.Source
	AutoDeploy bool
	HostKey    string
	AccountID  string
}

func (s *Server) loadSource(ctx context.Context, id string) (*sourceRow, error) {
	var row sourceRow
	err := s.db.R.QueryRowContext(ctx, `SELECT repo, branch, subdir, auto_deploy, host_key, coalesce(account_id, '') FROM site_sources WHERE site_id = ?`, id).
		Scan(&row.Repo, &row.Branch, &row.Subdir, &row.AutoDeploy, &row.HostKey, &row.AccountID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &row, err
}

func (s *Server) panelBase() string {
	if s.cfg.DevMode {
		return "http://" + s.cfg.PanelHost
	}
	return "https://" + s.cfg.PanelHost
}

// sourceVersion hashes the repository connection and the revision tokens of its deploy key
// and webhook secret (derived from their random nonces, never from the secret values). Deploy
// time and last error do not belong to it.
func sourceVersion(configured bool, repo, branch, subdir string, autoDeploy bool, accountID, keyRev, hookRev string) string {
	return revision.Of(struct {
		Configured   bool   `json:"configured"`
		Repo         string `json:"repo"`
		Branch       string `json:"branch"`
		Subdir       string `json:"subdir"`
		AutoDeploy   bool   `json:"auto_deploy"`
		AccountID    string `json:"account_id"`
		KeyRevision  string `json:"key_revision"`
		HookRevision string `json:"hook_revision"`
	}{configured, repo, branch, subdir, autoDeploy, accountID, keyRev, hookRev})
}

var errSourceStale = errors.New("git source changed elsewhere")

func (s *Server) loadSourceView(ctx context.Context, id string) (sourceView, error) {
	if _, err := s.pub.Get(ctx, id); err != nil {
		return sourceView{}, err
	}
	v := sourceView{WebhookURL: s.panelBase() + "/hooks/git/" + id}
	var lastAt sql.NullInt64
	err := s.db.R.QueryRowContext(ctx, `SELECT repo, branch, subdir, auto_deploy, last_commit, last_deploy_at, last_error, coalesce(account_id, '')
		FROM site_sources WHERE site_id = ?`, id).Scan(&v.Repo, &v.Branch, &v.Subdir, &v.AutoDeploy, &v.LastCommit, &lastAt, &v.LastError, &v.AccountID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return sourceView{}, err
	default:
		v.Configured = true
		if lastAt.Valid {
			t := time.UnixMilli(lastAt.Int64).UTC()
			v.LastDeployAt = &t
		}
		if p, err := gitsrc.ParseRepo(v.Repo); err == nil {
			v.SSH = p.SSH
		}
	}
	keyRev, err := s.secrets.Revision(ctx, keySecret(id))
	if err != nil {
		return sourceView{}, err
	}
	hookRev, err := s.secrets.Revision(ctx, hookSecret(id))
	if err != nil {
		return sourceView{}, err
	}
	v.Version = sourceVersion(v.Configured, v.Repo, v.Branch, v.Subdir, v.AutoDeploy, v.AccountID, keyRev, hookRev)
	if pem, err := s.secrets.Get(ctx, keySecret(id)); err == nil {
		v.PublicKey, _ = gitsrc.PublicKeyOf([]byte(pem), "zerostack "+id)
	}
	if _, err := s.secrets.Get(ctx, hookSecret(id)); err == nil {
		v.WebhookReady = true
	}
	return v, nil
}

func (s *Server) getSource(w http.ResponseWriter, r *http.Request) {
	v, err := s.loadSourceView(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) writeSourceConflict(w http.ResponseWriter, r *http.Request, id string) {
	v, err := s.loadSourceView(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeConflict(w, v)
}

func (s *Server) putSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in sourceInput
	if !readJSON(w, r, &in) {
		return
	}
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	src, _, err := s.parseSource(r.Context(), in)
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	err = s.saveSourceVersioned(r.Context(), id, src, in)
	s.audited(r, "site.source", id, err, map[string]any{"repo": src.Repo, "branch": src.Branch, "auto_deploy": in.AutoDeploy})
	if err != nil {
		if errors.Is(err, errSourceStale) {
			s.writeSourceConflict(w, r, id)
			return
		}
		s.writeDomainError(w, r, err)
		return
	}
	s.getSource(w, r)
}

type sourceInput struct {
	Repo       string `json:"repo"`
	Branch     string `json:"branch"`
	Subdir     string `json:"subdir"`
	AutoDeploy bool   `json:"auto_deploy"`
	AccountID  string `json:"account_id"`
	Version    string `json:"version"`
}

// saveSourceVersioned saves the connection in one transaction, checking the version of the
// stored row it replaces. Missing or stale versions are refused.
func (s *Server) saveSourceVersioned(ctx context.Context, id string, src gitsrc.Source, in sourceInput) error {
	var account any
	if in.AccountID != "" {
		account = in.AccountID
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var repo, branch, subdir, accountID string
		var auto bool
		err := tx.QueryRowContext(ctx, `SELECT repo, branch, subdir, auto_deploy, coalesce(account_id, '') FROM site_sources WHERE site_id = ?`, id).
			Scan(&repo, &branch, &subdir, &auto, &accountID)
		configured := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		keyRev, err := s.secrets.RevisionTx(ctx, tx, keySecret(id))
		if err != nil {
			return err
		}
		hookRev, err := s.secrets.RevisionTx(ctx, tx, hookSecret(id))
		if err != nil {
			return err
		}
		if in.Version == "" || in.Version != sourceVersion(configured, repo, branch, subdir, auto, accountID, keyRev, hookRev) {
			return errSourceStale
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO site_sources (site_id, repo, branch, subdir, auto_deploy, account_id, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(site_id) DO UPDATE SET
			host_key = CASE WHEN site_sources.repo = excluded.repo THEN site_sources.host_key ELSE '' END,
			repo = excluded.repo, branch = excluded.branch, subdir = excluded.subdir, auto_deploy = excluded.auto_deploy,
			account_id = excluded.account_id, updated_at = excluded.updated_at`,
			id, src.Repo, src.Branch, src.Subdir, in.AutoDeploy, account, time.Now().UnixMilli())
		return err
	})
}

// parseSource validates a source; a connected account is only accepted for its own host.
func (s *Server) parseSource(ctx context.Context, in sourceInput) (gitsrc.Source, *gitsrc.Account, error) {
	src := gitsrc.Source{Repo: strings.TrimSpace(in.Repo), Branch: strings.TrimSpace(in.Branch), Subdir: strings.Trim(strings.TrimSpace(in.Subdir), "/")}
	if _, err := src.Validate(); err != nil {
		return src, nil, err
	}
	if in.AccountID == "" {
		return src, nil, nil
	}
	acct, err := s.gitAccount(ctx, in.AccountID)
	if err != nil {
		return src, nil, err
	}
	if !acct.Owns(src.Repo) {
		return src, nil, gitsrc.ErrRepo
	}
	return src, acct, nil
}

func (s *Server) saveSource(ctx context.Context, id string, src gitsrc.Source, in sourceInput) error {
	var account any
	if in.AccountID != "" {
		account = in.AccountID
	}
	// Another repository may mean another host and a new SSH host key to learn.
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO site_sources (site_id, repo, branch, subdir, auto_deploy, account_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(site_id) DO UPDATE SET
		host_key = CASE WHEN site_sources.repo = excluded.repo THEN site_sources.host_key ELSE '' END,
		repo = excluded.repo, branch = excluded.branch, subdir = excluded.subdir, auto_deploy = excluded.auto_deploy,
		account_id = excluded.account_id, updated_at = excluded.updated_at`,
		id, src.Repo, src.Branch, src.Subdir, in.AutoDeploy, account, time.Now().UnixMilli())
	return err
}

func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	version := ""
	if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" {
		var in struct {
			Version string `json:"version"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		version = in.Version
	}
	err := s.db.Tx(r.Context(), func(tx *sql.Tx) error {
		var repo, branch, subdir, accountID string
		var auto bool
		err := tx.QueryRowContext(r.Context(), `SELECT repo, branch, subdir, auto_deploy, coalesce(account_id, '') FROM site_sources WHERE site_id = ?`, id).
			Scan(&repo, &branch, &subdir, &auto, &accountID)
		configured := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		keyRev, err := s.secrets.RevisionTx(r.Context(), tx, keySecret(id))
		if err != nil {
			return err
		}
		hookRev, err := s.secrets.RevisionTx(r.Context(), tx, hookSecret(id))
		if err != nil {
			return err
		}
		if version == "" || version != sourceVersion(configured, repo, branch, subdir, auto, accountID, keyRev, hookRev) {
			return errSourceStale
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM site_sources WHERE site_id = ?`, id); err != nil {
			return err
		}
		if err := s.secrets.DeleteTx(r.Context(), tx, keySecret(id)); err != nil {
			return err
		}
		return s.secrets.DeleteTx(r.Context(), tx, hookSecret(id))
	})
	s.audited(r, "site.source_removed", id, err, nil)
	if err != nil {
		if errors.Is(err, errSourceStale) {
			s.writeSourceConflict(w, r, id)
			return
		}
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}

func (s *Server) newDeployKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	priv, pub, err := gitsrc.GenerateKey("zerostack " + id)
	if err == nil {
		err = s.secrets.Set(r.Context(), keySecret(id), string(priv))
	}
	s.audited(r, "site.deploy_key", id, err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	out := map[string]any{"public_key": pub}
	if view, verr := s.loadSourceView(r.Context(), id); verr == nil {
		out["version"] = view.Version
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) newWebhookSecret(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	b := make([]byte, 24)
	rand.Read(b)
	secret := hex.EncodeToString(b)
	err := s.secrets.Set(r.Context(), hookSecret(id), secret)
	s.audited(r, "site.webhook_secret", id, err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Shown once; afterwards only "a secret is set" is visible.
	out := map[string]any{"secret": secret, "webhook_url": s.panelBase() + "/hooks/git/" + id}
	if view, verr := s.loadSourceView(r.Context(), id); verr == nil {
		out["version"] = view.Version
	}
	writeJSON(w, http.StatusOK, out)
}

// deployGit clones the configured branch and publishes it as a release.
func (s *Server) deployGit(ctx context.Context, id string) (publish.Report, error) {
	if _, err := s.pub.Get(ctx, id); err != nil {
		return publish.Report{}, err
	}
	src, err := s.loadSource(ctx, id)
	if err != nil {
		return publish.Report{}, err
	}
	if src == nil {
		return publish.Report{}, &publish.Error{Code: "source.not_configured"}
	}
	var key []byte
	if pem, err := s.secrets.Get(ctx, keySecret(id)); err == nil {
		key = []byte(pem)
	} else if !errors.Is(err, secrets.ErrNotFound) {
		return publish.Report{}, err
	}
	var acct *gitsrc.Account
	if src.AccountID != "" {
		if acct, err = s.gitAccount(ctx, src.AccountID); err != nil {
			return publish.Report{}, err
		}
	}
	var rep publish.Report
	zipPath, res, err := s.fetchGit(ctx, src.Source, key, src.HostKey, acct)
	if err == nil {
		defer os.Remove(zipPath)
		rep, err = s.pub.DeployContent(ctx, id, zipPath, "git", releaseSource(src.Source, res))
	}
	now := time.Now().UnixMilli()
	if err != nil {
		_, _ = s.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE site_sources SET last_error = ?, updated_at = ? WHERE site_id = ?`, errorCode(err), now, id)
		return rep, err
	}
	_, err = s.db.W.ExecContext(ctx, `UPDATE site_sources SET last_commit = ?, last_deploy_at = ?, last_error = '',
		host_key = CASE WHEN host_key = '' THEN ? ELSE host_key END, updated_at = ? WHERE site_id = ?`, res.Commit, now, res.HostKey, now, id)
	return rep, err
}

func releaseSource(src gitsrc.Source, res gitsrc.Result) string {
	return src.Branch + "@" + res.Commit[:min(7, len(res.Commit))]
}

// fetchGit clones a source and packs its files into a temporary ZIP the caller removes.
func (s *Server) fetchGit(ctx context.Context, src gitsrc.Source, key []byte, hostKey string, acct *gitsrc.Account) (string, gitsrc.Result, error) {
	zipPath, err := s.tmpFile("git-*.zip") // also creates the directory
	if err != nil {
		return "", gitsrc.Result{}, err
	}
	work, err := os.MkdirTemp(filepath.Dir(zipPath), "git-*")
	if err != nil {
		os.Remove(zipPath)
		return "", gitsrc.Result{}, err
	}
	defer os.RemoveAll(work)
	res, err := gitsrc.CloneWithLimit(ctx, src, filepath.Join(work, "repo"), key, hostKey, acct, s.cfg.MaxUpload)
	if err == nil {
		err = gitsrc.ZipTree(filepath.Join(work, "repo"), src.Subdir, zipPath, s.cfg.MaxUpload)
	}
	if err != nil {
		os.Remove(zipPath)
		return "", res, err
	}
	return zipPath, res, nil
}

func errorCode(err error) string {
	var fe *fetch.Error
	var ge *gitsrc.Error
	var pe *publish.Error
	switch {
	case errors.As(err, &fe):
		return fe.Code
	case errors.As(err, &ge):
		return ge.Code
	case errors.As(err, &pe):
		return pe.Code
	}
	if diskfull.IsFull(err) {
		return "disk_full"
	}
	return "internal"
}

func (s *Server) deployNow(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Confirm != "replace-all" {
		writeError(w, http.StatusUnprocessableEntity, "site.replace_confirmation", nil)
		return
	}
	id := r.PathValue("id")
	rep, err := s.deployGit(r.Context(), id)
	s.audited(r, "site.git_deploy", id, err, map[string]any{"files": rep.Files})
	if err != nil {
		s.writeSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

// webhookSlots bounds simultaneous webhook body reads and signature checks: a few per site
// and more for all sites, so requests held open for one site cannot stop another's pushes.
type webhookSlots struct {
	mu    sync.Mutex
	all   int
	sites map[string]int
}

// acquireWebhook takes a place for the site's webhook.
func (s *Server) acquireWebhook(site string) (func(), bool) {
	l := &s.webhookSlots
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.all >= maxWebhookConcurrent || l.sites[site] >= maxWebhookPerSite {
		return nil, false
	}
	if l.sites == nil {
		l.sites = map[string]int{}
	}
	l.all++
	l.sites[site]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.all--
		if l.sites[site]--; l.sites[site] <= 0 {
			delete(l.sites, site)
		}
	}, true
}

// gitWebhook receives GitHub and GitLab push events (no session: authenticated by the
// per-site secret) and queues a deploy of the configured branch.
const (
	// maxWebhookBody bounds one push payload. The body is streamed through HMAC and a JSON
	// token walker, so the handler keeps only the ref, not the commits array. Representative
	// payloads measure 7.4 KiB (GitHub, 1 commit), 17.4 KiB (20), 33.1 KiB (50) and about
	// 1.1 MiB at GitHub's 2048-commit limit; GitLab measures 1.6/7.8/17.5 KiB for 1/20/50
	// commits. 1.5 MiB covers the largest supported push while bounding work per request.
	maxWebhookBody       = 1536 << 10
	maxWebhookJSONDepth  = 64
	maxWebhookConcurrent = 32
	maxWebhookPerSite    = 2
	// webhookBodyTimeout is how long a webhook body may take to arrive; a push sends it at once.
	webhookBodyTimeout = 5 * time.Second
)

func (s *Server) gitWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Unknown/deleted sites and sites without a Git source are refused before the body is read
	// (or buffered), so unauthenticated requests cannot spend panel memory there.
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "request.not_found", nil)
		return
	}
	src, err := s.loadSource(r.Context(), id)
	secret, serr := s.secrets.Get(r.Context(), hookSecret(id))
	if err != nil || src == nil || serr != nil {
		writeError(w, http.StatusNotFound, "request.not_found", nil)
		return
	}
	release, ok := s.acquireWebhook(id)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "webhook.busy", nil)
		return
	}
	defer release()
	// A body held back cannot keep the place: the read ends after webhookBodyTimeout.
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(webhookBodyTimeout)); err == nil {
		defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	}
	if r.ContentLength > maxWebhookBody {
		writeError(w, http.StatusRequestEntityTooLarge, "request.too_large", map[string]any{"max": maxWebhookBody})
		return
	}
	ghSig, github := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
	gitlabToken := r.Header.Get("X-Gitlab-Token")
	if !github && gitlabToken == "" {
		s.webhookDenied(w, r, id)
		return
	}
	if !github && subtle.ConstantTimeCompare([]byte(gitlabToken), []byte(secret)) != 1 {
		s.webhookDenied(w, r, id)
		return
	}
	limited := http.MaxBytesReader(w, r.Body, maxWebhookBody)
	var reader io.Reader = limited
	var mac hash.Hash
	if github {
		mac = hmac.New(sha256.New, []byte(secret))
		reader = io.TeeReader(limited, mac)
	}
	ref, parseErr := webhookRef(reader)
	drainErr := drainWebhookBody(reader)
	if isMaxBytesErr(parseErr) || isMaxBytesErr(drainErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request.too_large", map[string]any{"max": maxWebhookBody})
		return
	}
	if github && !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(strings.ToLower(ghSig))) {
		s.webhookDenied(w, r, id)
		return
	}
	if r.Header.Get("X-GitHub-Event") == "ping" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "pong"})
		return
	}
	// A valid signature with an unreadable body is ignored like an unknown branch, as before.
	if parseErr != nil || ref != "refs/heads/"+src.Branch || !src.AutoDeploy {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	_, err = s.jobs.Enqueue(r.Context(), "git.deploy", id, map[string]string{"site": id}, time.Time{})
	if err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) webhookDenied(w http.ResponseWriter, r *http.Request, id string) {
	_ = s.recordThrottledAudit(r.Context(), audit.Entry{At: s.nowTime(), Actor: "webhook", IP: s.clientIP(r),
		Action: "site.git_webhook", Target: id, Result: audit.Denied}, true)
	writeError(w, http.StatusForbidden, "webhook.signature", nil)
}

func isMaxBytesErr(err error) bool {
	var tooBig *http.MaxBytesError
	return errors.As(err, &tooBig)
}

func drainWebhookBody(r io.Reader) error {
	_, err := io.Copy(io.Discard, r)
	return err
}

// webhookRef reads the top-level "ref" string from a push payload without buffering the
// commits array. Unknown values are walked as JSON tokens, with bounded nesting depth.
func webhookRef(r io.Reader) (string, error) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return "", err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", errors.New("webhook body is not a JSON object")
	}
	var ref string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return "", err
		}
		key, ok := keyTok.(string)
		if !ok {
			return "", errors.New("webhook object key is not a string")
		}
		if key == "ref" {
			var value string
			if err := dec.Decode(&value); err != nil {
				return "", err
			}
			ref = value
			continue
		}
		if err := skipWebhookJSON(dec, 1); err != nil {
			return "", err
		}
	}
	if _, err := dec.Token(); err != nil {
		return "", err
	}
	return ref, nil
}

func skipWebhookJSON(dec *json.Decoder, depth int) error {
	if depth > maxWebhookJSONDepth {
		return errors.New("webhook body is nested too deeply")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' && delim != '[' {
		return nil
	}
	for dec.More() {
		if delim == '{' {
			if _, err := dec.Token(); err != nil {
				return err
			}
		}
		if err := skipWebhookJSON(dec, depth+1); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

// gitDeployJob runs a webhook-triggered deploy.
func (s *Server) gitDeployJob(ctx context.Context, payload json.RawMessage) error {
	var p struct {
		Site string `json:"site"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	rep, err := s.deployGit(ctx, p.Site)
	result := audit.OK
	details := map[string]any{"files": rep.Files}
	if err != nil {
		result = audit.Failed
		details["error"] = errorCode(err)
	}
	_ = s.audit.Record(ctx, audit.Entry{Actor: "webhook", Action: "site.git_deploy", Target: p.Site, Result: result, Details: details})
	return err
}
