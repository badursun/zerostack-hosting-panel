package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func (s *Server) backupRoutes() []route {
	return []route{
		{http.MethodGet, "/api/backups", true, s.listBackups},
		{http.MethodGet, "/api/backups/runs", true, s.listBackupRuns},
		{http.MethodPut, "/api/backups/storage", true, s.putBackupStorage},
		{http.MethodDelete, "/api/backups/storage", true, s.deleteBackupStorage},
		{http.MethodPost, "/api/backups/run", true, s.runBackup},
		{http.MethodGet, "/api/backups/{snapshot}", true, s.getBackup},
		{http.MethodPost, "/api/backups/{snapshot}/restore", true, s.restoreBackup},
	}
}

// pinned protects what a running backup reads from garbage collection.
func (s *Server) pinned(site string) []int64 {
	m := s.backups.Load()
	if m == nil {
		return nil
	}
	return m.Pinned(site)
}

func (s *Server) backupJob(ctx context.Context, payload json.RawMessage) error {
	m := s.backups.Load()
	if m == nil {
		return nil
	}
	var p struct {
		Trigger string `json:"trigger"`
	}
	_ = json.Unmarshal(payload, &p)
	if p.Trigger != "manual" {
		p.Trigger = "schedule"
	}
	err := m.Run(ctx, p.Trigger)
	return err
}

type backupRun struct {
	ID            int64              `json:"id"`
	Trigger       string             `json:"trigger"`
	State         string             `json:"state"`
	StartedAt     int64              `json:"started_at"`
	FinishedAt    *int64             `json:"finished_at,omitempty"`
	Snapshot      string             `json:"snapshot,omitempty"`
	Sites         int                `json:"sites"`
	Uploaded      int                `json:"uploaded"`
	UploadedBytes int64              `json:"uploaded_bytes"`
	Errors        []backup.SiteError `json:"errors"`
}

// backupsOverview is the complete overview shown by GET /api/backups and carried by a storage
// version conflict, so the UI can replace its cached overview with either one.
func (s *Server) backupsOverview(ctx context.Context) (map[string]any, error) {
	st, source, err := s.backupStorage(ctx)
	if err != nil {
		return nil, err
	}
	// Only the last run: the history has its own pages.
	runs, err := s.backupRuns(ctx, "", 0, 1)
	if err != nil {
		return nil, err
	}
	version, err := s.storageVersion(ctx, st, source)
	if err != nil {
		return nil, err
	}
	m := s.backups.Load()
	out := map[string]any{"configured": m != nil, "keep": backup.Keep, "runs": runs, "snapshots": []string{}, "time": s.cfg.BackupTime, "source": source,
		"storage_version": version}
	if m != nil {
		st.SecretKey = "" // write-only
		out["storage"] = st
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if ids, err := m.SnapshotIDs(ctx); err != nil {
			s.log.Warn("backup storage not reachable", "error", err)
			out["storage_error"] = storageCode(err)
		} else if ids != nil {
			out["snapshots"] = ids
			// Restore points made before a key rotation open only with the old key.
			other := []string{}
			for _, id := range ids {
				if _, err := m.Snapshot(ctx, id); errors.Is(err, backup.ErrForeign) {
					other = append(other, id)
				}
			}
			out["snapshots_other_key"] = other
		}
	}
	return out, nil
}

// listBackups shows the storage, the last runs and the restore points. Storage being down is
// part of the answer, not an error: the runs are still worth seeing.
func (s *Server) listBackups(w http.ResponseWriter, r *http.Request) {
	out, err := s.backupsOverview(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

const (
	maxRunsPage = 100
	// backupRunAge is how long the history of backup runs is kept.
	backupRunAge = 365 * 24 * time.Hour
)

// listBackupRuns is the paged history of backup runs, newest first.
func (s *Server) listBackupRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var before int64
	if c := q.Get("cursor"); c != "" {
		var err error
		if before, err = strconv.ParseInt(c, 10, 64); err != nil || before < 0 {
			writeError(w, http.StatusUnprocessableEntity, "backup.invalid_filter", map[string]any{"field": "cursor"})
			return
		}
	}
	state := q.Get("state")
	switch state {
	case "", "running", "done", "failed", "interrupted":
	default:
		writeError(w, http.StatusUnprocessableEntity, "backup.invalid_filter", map[string]any{"field": "state"})
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, maxRunsPage)
	runs, err := s.backupRuns(r.Context(), state, before, limit+1)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	next := ""
	if len(runs) > limit {
		runs = runs[:limit]
		next = strconv.FormatInt(runs[limit-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "next_cursor": next})
}

// pruneBackupRuns drops old history. The restore points do not depend on it.
func (s *Server) pruneBackupRuns(ctx context.Context) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM backup_runs WHERE state != 'running' AND started_at < ?`,
		s.nowTime().Add(-backupRunAge).UnixMilli())
	return err
}

// backupRuns returns runs older than the id before (0 = from the newest), newest first.
func (s *Server) backupRuns(ctx context.Context, state string, before int64, limit int) ([]backupRun, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, trigger, state, started_at, finished_at, snapshot, sites, uploaded, uploaded_bytes, errors
		FROM backup_runs WHERE (? = '' OR state = ?) AND (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?`, state, state, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []backupRun{}
	for rows.Next() {
		var b backupRun
		var errs string
		if err := rows.Scan(&b.ID, &b.Trigger, &b.State, &b.StartedAt, &b.FinishedAt, &b.Snapshot, &b.Sites, &b.Uploaded, &b.UploadedBytes, &errs); err != nil {
			return nil, err
		}
		b.Errors = []backup.SiteError{}
		_ = json.Unmarshal([]byte(errs), &b.Errors)
		out = append(out, b)
	}
	return out, rows.Err()
}

var errNoBackups = &publish.Error{Code: "backup.not_configured"}

func (s *Server) runBackup(w http.ResponseWriter, r *http.Request) {
	if s.backups.Load() == nil {
		s.writeDomainError(w, r, errNoBackups)
		return
	}
	_, err := s.jobs.EnqueueExclusive(r.Context(), "backup", "manual", map[string]string{"trigger": "manual"}, time.Time{})
	if errors.Is(err, jobs.ErrDuplicate) {
		err = backup.ErrBusy
	}
	s.audited(r, "backup.run", "", err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

// siteInBackup compares a site in a restore point with the site as it is now.
type siteInBackup struct {
	backup.SiteBackup
	Exists      bool `json:"exists"`
	SameContent bool `json:"same_content"`
	// RedirectsDiffer: the details include other redirect rules than today's.
	RedirectsDiffer bool `json:"redirects_differ"`
	// Current holds today's details of an existing site, to show what metadata would change.
	Current *publish.Site `json:"current,omitempty"`
	// Conflicts are domains another site uses now; the details cannot be restored then.
	Conflicts []string `json:"conflicts"`
}

func (s *Server) getBackup(w http.ResponseWriter, r *http.Request) {
	m := s.backups.Load()
	if m == nil {
		s.writeDomainError(w, r, errNoBackups)
		return
	}
	snap, err := m.Snapshot(r.Context(), r.PathValue("snapshot"))
	if err != nil {
		s.writeStorageError(w, r, err)
		return
	}
	current, err := s.pub.List(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	usedBy := map[string]string{}
	for _, c := range current {
		for _, d := range c.Domains {
			usedBy[d.Name] = c.ID
		}
	}
	list := []siteInBackup{}
	for _, sb := range snap.Sites {
		// Older manifests stored no lists for a site without redirects; the panel reads them as arrays.
		if sb.Domains == nil {
			sb.Domains = []publish.DomainInput{}
		}
		if sb.Redirects == nil {
			sb.Redirects = []content.Redirect{}
		}
		v := siteInBackup{SiteBackup: sb, Conflicts: []string{}}
		if i := slices.IndexFunc(current, func(c publish.Site) bool { return c.ID == sb.ID }); i >= 0 {
			v.Exists, v.Current = true, &current[i]
			v.SameContent = current[i].Fingerprint == sb.Fingerprint
			rules, err := s.pub.Redirects(r.Context(), sb.ID)
			if err != nil {
				s.writeDomainError(w, r, err)
				return
			}
			v.RedirectsDiffer = !slices.Equal(rules, sb.Redirects)
		}
		for _, d := range sb.Domains {
			if owner, used := usedBy[d.Name]; used && owner != sb.ID {
				v.Conflicts = append(v.Conflicts, d.Name)
			}
		}
		list = append(list, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": snap.ID, "created_at": snap.CreatedAt, "version": snap.Version, "sites": list})
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	var in struct {
		Sites    []string `json:"sites"`
		Metadata bool     `json:"metadata"`
		Confirm  string   `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Confirm != "restore" || len(in.Sites) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "restore.confirmation", nil)
		return
	}
	m := s.backups.Load()
	if m == nil {
		s.writeDomainError(w, r, errNoBackups)
		return
	}
	// An update job must not run while a restore writes the database and content.
	s.updateMu.Lock()
	kinds, kindsErr := s.activeJobKinds(r.Context())
	if kindsErr != nil {
		s.updateMu.Unlock()
		s.writeDomainError(w, r, kindsErr)
		return
	}
	if kinds["update"] {
		s.updateMu.Unlock()
		writeError(w, http.StatusConflict, "backup.update_running", nil)
		return
	}
	s.restoreActive.Store(true)
	s.updateMu.Unlock()
	defer s.restoreActive.Store(false)

	id := r.PathValue("snapshot")
	results, err := m.Restore(r.Context(), id, in.Sites, in.Metadata)
	if err != nil {
		s.audited(r, "backup.restore", "", err, map[string]any{"snapshot": id})
		s.writeStorageError(w, r, err)
		return
	}
	type result struct {
		backup.SiteResult
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
	}
	out := []result{}
	for _, res := range results {
		s.audited(r, "backup.restore", res.Site, res.Err, map[string]any{"snapshot": id, "metadata": in.Metadata, "files": res.Files})
		v := result{SiteResult: res, OK: res.Err == nil}
		if res.Err != nil {
			v.Error = errorCode(res.Err)
			s.log.Error("site not restored", "site", res.Site, "snapshot", id, "error", res.Err)
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}
