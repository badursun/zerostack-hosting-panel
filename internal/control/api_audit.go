package control

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func (s *Server) auditRoutes() []route {
	return []route{
		{http.MethodGet, "/api/audit/settings", true, s.getAuditSettings},
		{http.MethodPut, "/api/audit/settings", true, s.putAuditSettings},
		{http.MethodGet, "/api/audit/retention/impact", true, s.auditRetentionImpact},
		{http.MethodGet, "/api/audit/archives", true, s.listAuditArchives},
		{http.MethodGet, "/api/audit/archives/{name}", true, s.downloadAuditArchive},
	}
}

func auditInvalid(w http.ResponseWriter, field string) {
	writeError(w, http.StatusUnprocessableEntity, "audit.invalid_filter", map[string]any{"field": field})
}

// parseDateFilter accepts a YYYY-MM-DD date in the business time zone (to is the start of the
// next day, so both ends are inclusive days) or an RFC3339 timestamp (exact boundary).
func parseDateFilter(v string, loc *time.Location, endOfDay bool) (int64, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, nil
	}
	if loc == nil {
		loc = time.UTC
	}
	if t, err := time.ParseInLocation("2006-01-02", v, loc); err == nil {
		if endOfDay {
			t = t.AddDate(0, 0, 1)
		}
		return t.UnixMilli(), nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return 0, err
	}
	return t.UnixMilli(), nil
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f audit.Filter
	cursor := q.Get("cursor")
	if cursor == "" {
		cursor = q.Get("before") // legacy parameter from the first UI
	}
	if cursor != "" {
		id, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || id < 0 {
			auditInvalid(w, "cursor")
			return
		}
		f.Cursor = id
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			auditInvalid(w, "limit")
			return
		}
		f.Limit = n
	}
	var err error
	if f.FromMs, err = parseDateFilter(q.Get("from"), s.cfg.Location, false); err != nil {
		auditInvalid(w, "from")
		return
	}
	if f.ToMs, err = parseDateFilter(q.Get("to"), s.cfg.Location, true); err != nil {
		auditInvalid(w, "to")
		return
	}
	if f.FromMs > 0 && f.ToMs > 0 && f.FromMs >= f.ToMs {
		auditInvalid(w, "to")
		return
	}
	if action := strings.TrimSpace(q.Get("action")); action != "" {
		switch {
		case strings.HasSuffix(action, "."):
			f.Group = strings.TrimSuffix(action, ".")
		case strings.Contains(action, "."):
			f.Action = action
		default:
			f.Group = action
		}
	}
	switch result := q.Get("result"); result {
	case "":
	case audit.OK, audit.Failed, audit.Denied:
		f.Result = result
	default:
		auditInvalid(w, "result")
		return
	}
	f.Site = strings.TrimSpace(q.Get("site"))
	f.Query = strings.TrimSpace(q.Get("q"))
	if len(f.Query) > 200 {
		auditInvalid(w, "q")
		return
	}
	entries, next, err := s.audit.List(r.Context(), f)
	if err != nil {
		s.log.Error("audit list failed", "error", err)
		s.writeInternal(w, r, err)
		return
	}
	nextCursor := ""
	if next != nil {
		nextCursor = *next
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "next_cursor": nextCursor})
}

func (s *Server) auditSettingsView(ctx context.Context) (map[string]any, error) {
	days, without, err := s.auditRetentionSetting(ctx)
	if err != nil {
		return nil, err
	}
	waiting := int64(0)
	if s.backups.Load() == nil && without == "keep" {
		if dur, _, _, err := s.effectiveAuditRetention(ctx); err == nil {
			waiting, err = s.audit.CountOlderThan(ctx, s.nowTime().UTC().Add(-dur).UnixMilli())
			if err != nil {
				return nil, err
			}
		}
	}
	out := map[string]any{
		"retention_days":  days,
		"allowed_days":    auditAllowedDays,
		"source":          "panel",
		"without_storage": without,
		"waiting":         waiting,
		"archive":         map[string]any{"configured": s.backups.Load() != nil},
	}
	if s.cfg.AuditRetention > 0 {
		envDays := int(s.cfg.AuditRetention / (24 * time.Hour))
		out["source"] = "env"
		out["retention_days"] = envDays
		out["env_retention_days"] = envDays
	}
	return out, nil
}

func (s *Server) getAuditSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.auditSettingsView(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) putAuditSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RetentionDays  *int    `json:"retention_days"`
		WithoutStorage *string `json:"without_storage"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	prevDays, prevWithout, err := s.auditRetentionSetting(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Validate everything before writing anything, then store both fields in one transaction
	// so a request never saves half of its settings.
	newDays, newWithout := prevDays, prevWithout
	var opErr error
	if in.RetentionDays != nil {
		days := *in.RetentionDays
		switch {
		case !slices.Contains(auditAllowedDays, days):
			opErr = &publish.Error{Code: "audit.retention_invalid", Params: map[string]any{"allowed": auditAllowedDays}}
		case s.cfg.AuditRetention > 0:
			opErr = &publish.Error{Code: "audit.retention_env"}
		default:
			newDays = days
		}
	}
	if opErr == nil && in.WithoutStorage != nil {
		v := *in.WithoutStorage
		if v != "keep" && v != "delete" {
			opErr = &publish.Error{Code: "audit.without_storage_invalid"}
		} else {
			newWithout = v
		}
	}
	details := map[string]any{}
	if opErr == nil {
		if in.RetentionDays != nil {
			details["audit_retention_days"] = newDays
		}
		if in.WithoutStorage != nil {
			details["audit_without_storage"] = newWithout
		}
		if newDays != prevDays || newWithout != prevWithout {
			opErr = s.db.Tx(r.Context(), func(tx *sql.Tx) error {
				now := time.Now().UnixMilli()
				for k, v := range map[string]string{
					auditSettingRetention:      strconv.Itoa(newDays),
					auditSettingWithoutStorage: newWithout,
				} {
					if _, err := tx.ExecContext(r.Context(), `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
						ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, now); err != nil {
						return err
					}
				}
				return nil
			})
		}
	}
	s.audited(r, "settings.update", "", opErr, details)
	if opErr != nil {
		s.writeDomainError(w, r, opErr)
		return
	}
	trigger := newDays < prevDays || newWithout != prevWithout
	if trigger {
		if _, err := s.jobs.EnqueueExclusive(r.Context(), JobAuditRetention, "on-demand", map[string]bool{"full": true}, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
			s.log.Error("cannot queue audit retention", "error", err)
		}
	}
	view, err := s.auditSettingsView(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) auditRetentionImpact(w http.ResponseWriter, r *http.Request) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || !slices.Contains(auditAllowedDays, days) {
		writeError(w, http.StatusUnprocessableEntity, "audit.retention_invalid", map[string]any{"allowed": auditAllowedDays})
		return
	}
	cutoff := s.nowTime().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	affected, err := s.audit.CountOlderThan(r.Context(), cutoff.UnixMilli())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	_, without, err := s.auditRetentionSetting(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	_, _, source, err := s.effectiveAuditRetention(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"days":            days,
		"cutoff":          cutoff.Format(time.RFC3339),
		"affected":        affected,
		"source":          source,
		"without_storage": without,
		"archive":         map[string]any{"configured": s.backups.Load() != nil},
	})
}

type auditArchiveView struct {
	Name     string    `json:"name"`
	Month    string    `json:"month"`
	FirstID  int64     `json:"first_id"`
	LastID   int64     `json:"last_id"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

func (s *Server) listAuditArchives(w http.ResponseWriter, r *http.Request) {
	m := s.backups.Load()
	if m == nil {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "archives": []auditArchiveView{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	prefix := m.Prefix + "/audit/"
	objs, err := m.Store.List(ctx, prefix)
	if err != nil {
		s.writeStorageError(w, r, err)
		return
	}
	out := []auditArchiveView{}
	for _, o := range objs {
		name := strings.TrimPrefix(o.Key, prefix)
		if !validAuditArchiveName(name) {
			continue
		}
		mm := auditArchiveName.FindStringSubmatch(name)
		first, _ := strconv.ParseInt(mm[2], 10, 64)
		last, _ := strconv.ParseInt(mm[3], 10, 64)
		out = append(out, auditArchiveView{Name: name, Month: mm[1], FirstID: first, LastID: last,
			Size: o.Size, Modified: o.Modified.UTC()})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Modified.Equal(out[j].Modified) {
			return out[i].Modified.After(out[j].Modified)
		}
		return out[i].Name > out[j].Name
	})
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "archives": out})
}

func (s *Server) downloadAuditArchive(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	name := r.PathValue("name")
	notFound := &publish.Error{Code: "audit.archive_not_found"}
	if !validAuditArchiveName(name) {
		s.audited(r, "audit.archive_download", name, notFound, nil)
		writeError(w, http.StatusNotFound, "audit.archive_not_found", nil)
		return
	}
	m := s.backups.Load()
	if m == nil {
		err := &publish.Error{Code: "audit.storage_not_configured"}
		s.audited(r, "audit.archive_download", name, err, nil)
		s.writeDomainError(w, r, err)
		return
	}
	key := m.Prefix + "/audit/" + name
	size, err := m.Store.Size(r.Context(), key)
	if errors.Is(err, backup.ErrNoObject) {
		s.audited(r, "audit.archive_download", name, notFound, nil)
		writeError(w, http.StatusNotFound, "audit.archive_not_found", nil)
		return
	}
	if err != nil {
		s.audited(r, "audit.archive_download", name, err, nil)
		s.writeStorageError(w, r, err)
		return
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		s.audited(r, "audit.archive_download", name, err, nil)
		s.writeDomainError(w, r, err)
		return
	}
	work, err := os.MkdirTemp(m.Dir, "audit-download-*")
	if err != nil {
		s.audited(r, "audit.archive_download", name, err, nil)
		s.writeDomainError(w, r, err)
		return
	}
	defer os.RemoveAll(work)
	encPath := filepath.Join(work, "archive.enc")
	gotSize, err := func() (int64, error) {
		sum, gotSize, err := m.Store.GetFile(r.Context(), key, encPath, size)
		if err != nil {
			return gotSize, err
		}
		if gotSize != size || sum == "" {
			return gotSize, errors.New("audit archive size changed while downloading")
		}
		return gotSize, nil
	}()
	if err != nil {
		if errors.Is(err, backup.ErrNoObject) {
			s.audited(r, "audit.archive_download", name, notFound, nil)
			writeError(w, http.StatusNotFound, "audit.archive_not_found", nil)
			return
		}
		s.audited(r, "audit.archive_download", name, err, nil)
		s.writeStorageError(w, r, err)
		return
	}
	_ = gotSize
	gzPath := filepath.Join(work, "archive.jsonl.gz")
	decryptErr := func() error {
		in, err := os.Open(encPath)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(gzPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		month := auditArchiveName.FindStringSubmatch(name)[1]
		legacy, derr := backup.DecryptStream(out, in, s.key, backup.PurposeAudit, month)
		if err := errors.Join(derr, out.Close()); err != nil {
			return err
		}
		// An archive in the older format shared its key with the database copy in a backup:
		// it is served only if it really is audit entries.
		if legacy && !looksLikeAuditArchive(gzPath, month) {
			return errors.New("audit archive: not audit entries")
		}
		return nil
	}()
	if decryptErr != nil {
		damaged := &publish.Error{Code: "audit.archive_damaged"}
		s.audited(r, "audit.archive_download", name, damaged, nil)
		s.writeDomainError(w, r, damaged)
		return
	}
	f, err := os.Open(gzPath)
	if err != nil {
		s.audited(r, "audit.archive_download", name, err, nil)
		s.writeDomainError(w, r, err)
		return
	}
	defer f.Close()
	downloadName := "audit-" + strings.TrimSuffix(name, ".enc")
	s.audited(r, "audit.archive_download", name, nil, map[string]any{"size": size})
	h := w.Header()
	h.Set("Content-Type", "application/gzip")
	h.Set("Content-Disposition", `attachment; filename="`+downloadName+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, downloadName, time.Time{}, f)
}

// looksLikeAuditArchive reports whether a gzip file starts with an audit entry of the month (YYYY-MM)
// as one JSON line: an older archive of another month put under this name is not served either.
func looksLikeAuditArchive(gzPath, month string) bool {
	f, err := os.Open(gzPath)
	if err != nil {
		return false
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return false
	}
	line, err := bufio.NewReaderSize(zr, 64<<10).ReadSlice('\n')
	if err != nil {
		return false
	}
	var e struct {
		ID     int64  `json:"id"`
		At     string `json:"at"`
		Action string `json:"action"`
	}
	if json.Unmarshal(line, &e) != nil || e.ID <= 0 || e.Action == "" {
		return false
	}
	// Months are cut in the business time zone; a day of slack on each side covers any offset.
	start, err1 := time.Parse("2006-01", month)
	at, err2 := time.Parse(time.RFC3339Nano, e.At)
	return err1 == nil && err2 == nil && !at.Before(start.AddDate(0, 0, -1)) && at.Before(start.AddDate(0, 1, 1))
}
