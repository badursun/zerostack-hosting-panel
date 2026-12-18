package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// BackupStore builds the storage client from the configuration.
func BackupStore(cfg *config.Config) *backup.S3 {
	return &backup.S3{Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, Bucket: cfg.S3Bucket, AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey.Reveal()}
}

func (s *Server) backupRoutes() []route {
	return []route{
		{http.MethodGet, "/api/backups", true, s.listBackups},
		{http.MethodPost, "/api/backups/run", true, s.runBackup},
		{http.MethodGet, "/api/backups/{snapshot}", true, s.getBackup},
		{http.MethodPost, "/api/backups/{snapshot}/restore", true, s.restoreBackup},
	}
}

// pinned protects what a running backup reads from garbage collection.
func (s *Server) pinned(site string) []int64 {
	if s.backups == nil {
		return nil
	}
	return s.backups.Pinned(site)
}

func (s *Server) backupJob(ctx context.Context, payload json.RawMessage) error {
	var p struct {
		Trigger string `json:"trigger"`
	}
	_ = json.Unmarshal(payload, &p)
	if p.Trigger != "manual" {
		p.Trigger = "schedule"
	}
	return s.backups.Run(ctx, p.Trigger)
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

// listBackups shows the setup, the last runs and the restore points. Storage being down is
// part of the answer, not an error: the runs are still worth seeing.
func (s *Server) listBackups(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"configured": s.backups != nil, "keep": backup.Keep, "runs": []backupRun{}, "snapshots": []string{}}
	if s.backups == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	u, _ := url.Parse(s.cfg.S3Endpoint)
	out["storage"] = u.Host + "/" + s.cfg.S3Bucket + "/" + s.cfg.S3Prefix
	out["time"] = s.cfg.BackupTime
	runs, err := s.backupRuns(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	out["runs"] = runs
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if ids, err := s.backups.SnapshotIDs(ctx); err != nil {
		s.log.Warn("backup storage not reachable", "error", err)
		out["storage_error"] = "backup.storage"
	} else if ids != nil {
		out["snapshots"] = ids
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) backupRuns(ctx context.Context) ([]backupRun, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, trigger, state, started_at, finished_at, snapshot, sites, uploaded, uploaded_bytes, errors
		FROM backup_runs ORDER BY id DESC LIMIT 20`)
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
	if s.backups == nil {
		s.writeDomainError(w, r, errNoBackups)
		return
	}
	_, err := s.jobs.Enqueue(r.Context(), "backup", "manual", map[string]string{"trigger": "manual"}, time.Time{})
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
	// Current holds today's details of an existing site, to show what metadata would change.
	Current *publish.Site `json:"current,omitempty"`
	// Conflicts are domains another site uses now; the details cannot be restored then.
	Conflicts []string `json:"conflicts"`
}

func (s *Server) getBackup(w http.ResponseWriter, r *http.Request) {
	if s.backups == nil {
		s.writeDomainError(w, r, errNoBackups)
		return
	}
	snap, err := s.backups.Snapshot(r.Context(), r.PathValue("snapshot"))
	if err != nil {
		s.writeDomainError(w, r, err)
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
		v := siteInBackup{SiteBackup: sb, Conflicts: []string{}}
		if i := slices.IndexFunc(current, func(c publish.Site) bool { return c.ID == sb.ID }); i >= 0 {
			v.Exists, v.Current = true, &current[i]
			v.SameContent = current[i].Fingerprint == sb.Fingerprint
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
	if s.backups == nil {
		s.writeDomainError(w, r, errNoBackups)
		return
	}
	id := r.PathValue("snapshot")
	results, err := s.backups.Restore(r.Context(), id, in.Sites, in.Metadata)
	if err != nil {
		s.audited(r, "backup.restore", "", err, map[string]any{"snapshot": id})
		s.writeDomainError(w, r, err)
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
