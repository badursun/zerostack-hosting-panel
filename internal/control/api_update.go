package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

func (s *Server) updateRoutes() []route {
	return []route{
		{http.MethodGet, "/api/update", true, s.getUpdate},
		{http.MethodPost, "/api/update/check", true, s.checkUpdateNow},
		{http.MethodPost, "/api/update/apply", true, s.applyUpdate},
		{http.MethodPut, "/api/update/settings", true, s.putUpdateSettings},
	}
}

type updateReleaseView struct {
	Version          string `json:"version"`
	Changelog        string `json:"changelog"`
	PublishedAt      string `json:"published_at"`
	AssetSize        int64  `json:"asset_size"`
	MinUpdatableFrom string `json:"min_updatable_from"`
	SchemaVersion    int    `json:"schema_version"`
}

type updateRollbackView struct {
	Available bool   `json:"available"`
	Version   string `json:"version"`
	Snapshot  string `json:"snapshot"`
}

type updateJobView struct {
	ID      int64  `json:"id"`
	State   string `json:"state"`
	Version string `json:"version"`
	Error   string `json:"error"`
}

type updateView struct {
	Mode            string             `json:"mode"`
	Version         string             `json:"version"`
	ImageVersion    string             `json:"image_version,omitempty"`
	Platform        string             `json:"platform"`
	Supported       bool               `json:"supported"`
	Reason          string             `json:"reason"`
	CanApply        bool               `json:"can_apply"`
	Prereleases     bool               `json:"prereleases"`
	CheckedAt       int64              `json:"checked_at"`
	CheckError      string             `json:"check_error"`
	Available       bool               `json:"available"`
	AvailableReason string             `json:"available_reason"`
	Release         updateReleaseView  `json:"release"`
	Trial           bool               `json:"trial"` // this release still has to prove itself and may be taken back
	Blocked         []string           `json:"blocked"`
	Rollback        updateRollbackView `json:"rollback"`
	Job             updateJobView      `json:"job"`
}

func updateReason(err error) string {
	switch {
	case errors.Is(err, update.ErrNotNewer):
		return "update.not_newer"
	case errors.Is(err, update.ErrPreRelease):
		return "update.prerelease"
	case errors.Is(err, update.ErrTooOld):
		return "update.too_old"
	case errors.Is(err, update.ErrNoAsset):
		return "update.no_asset"
	case errors.Is(err, update.ErrSignature):
		return "update.signature_invalid"
	case errors.Is(err, update.ErrInvalid):
		return "update.invalid_release"
	default:
		return "update.internal"
	}
}

func (s *Server) updateView(ctx context.Context) (updateView, error) {
	v := updateView{
		Mode:         s.updateMode(),
		Version:      s.updateVersion,
		ImageVersion: s.imageVersion,
		Platform:     s.updatePlatform,
		Prereleases:  false,
		Blocked:      []string{},
	}
	v.Supported, v.Reason = s.updateSupport()
	pre, err := s.prereleases(ctx)
	if err != nil {
		return v, err
	}
	v.Prereleases = pre
	v.CanApply = v.Supported && v.Mode == "in-app"
	v.Trial = s.onTrial()
	if st, err := launcher.Load(s.cfg.DataDir); err == nil {
		if st.Blocked != nil {
			v.Blocked = append(v.Blocked, st.Blocked...)
		}
		if st.Healthy != nil {
			if rec, ok, err := s.loadRollback(ctx); err == nil && ok && rec.ToVersion == st.Healthy.Version {
				v.Rollback = updateRollbackView{Available: true, Version: rec.FromVersion, Snapshot: rec.Snapshot}
			}
		}
	}
	row, err := s.loadUpdateCheck(ctx)
	if err != nil {
		return v, err
	}
	v.CheckedAt = row.CheckedAt
	if row.Error != "" {
		v.CheckError = row.Error
	}
	if !v.Supported {
		v.Available = false
		v.AvailableReason = v.Reason
	} else if row.Error == "" && len(row.Raw) > 0 && s.updateKeyErr == nil {
		r, err := update.Open(row.Raw, row.Sig, s.updateKeys)
		if err != nil {
			v.CheckError = updateReason(err)
		} else {
			v.Release = updateReleaseView{
				Version: r.Version, Changelog: r.Changelog, PublishedAt: r.PublishedAt.UTC().Format(time.RFC3339),
				MinUpdatableFrom: r.MinUpdatableFrom, SchemaVersion: r.SchemaVersion,
			}
			asset, err := r.For(s.updateVersion, s.updatePlatform, pre)
			switch {
			case err != nil && errors.Is(err, update.ErrNoAsset):
				v.AvailableReason = updateReason(err)
			case err != nil && errors.Is(err, update.ErrNotNewer):
				v.AvailableReason = updateReason(err)
			case err != nil:
				v.AvailableReason = updateReason(err)
			case containsVersion(v.Blocked, r.Version):
				v.AvailableReason = "update.blocked"
			default:
				v.Available = true
				v.Release.AssetSize = asset.Size
			}
		}
	}
	if job, ok, err := s.latestUpdateJob(ctx); err == nil && ok {
		v.Job = job
	}
	return v, nil
}

func (s *Server) latestUpdateJob(ctx context.Context) (updateJobView, bool, error) {
	var v updateJobView
	var payload string
	err := s.db.R.QueryRowContext(ctx, `SELECT id, state, payload, last_error FROM jobs WHERE kind = ? ORDER BY id DESC LIMIT 1`, updateJobKind).
		Scan(&v.ID, &v.State, &payload, &v.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, nil
	}
	if err != nil {
		return v, false, err
	}
	var p updateApplyPayload
	_ = json.Unmarshal([]byte(payload), &p)
	v.Version = p.Version
	return v, true, nil
}

func statusForUpdateError(code string) int {
	switch code {
	case "update.disabled", "update.image_mode", "update.unsupported", "update.no_key",
		"update.busy", "update.conflict", "update.disk_space", "update.blocked", "update.not_available":
		return http.StatusConflict
	case "update.no_release":
		return http.StatusNotFound
	case "update.channel_updating":
		return http.StatusServiceUnavailable
	case "update.fetch_failed":
		return http.StatusBadGateway
	case "update.signature_invalid", "update.invalid_release":
		return http.StatusUnprocessableEntity
	case "update.invalid_password":
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) {
	v, err := s.updateView(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) checkUpdateNow(w http.ResponseWriter, r *http.Request) {
	if s.updateMode() == "off" {
		writeError(w, http.StatusConflict, "update.disabled", nil)
		return
	}
	if ok, reason := s.updateSupport(); !ok {
		writeError(w, http.StatusConflict, reason, nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), updateCheckTimeout)
	defer cancel()
	s.updateMu.Lock()
	_, err := s.performUpdateCheck(ctx)
	s.updateMu.Unlock()
	if err != nil {
		var ue *updateError
		if errors.As(err, &ue) {
			s.record(r, "update.check", "", audit.Failed, map[string]any{"error": ue.code})
			writeError(w, statusForUpdateError(ue.code), ue.code, nil)
		} else {
			s.log.Error("update check failed", "error", err)
			s.record(r, "update.check", "", audit.Failed, nil)
			s.writeInternal(w, r, err)
		}
		return
	}
	v, err := s.updateView(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.record(r, "update.check", "", audit.OK, nil)
	writeJSON(w, http.StatusOK, v)
}

type updateSettingsRequest struct {
	Prereleases *bool `json:"prereleases"`
}

func (s *Server) putUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in updateSettingsRequest
	if !readJSON(w, r, &in) {
		return
	}
	if in.Prereleases == nil {
		writeError(w, http.StatusUnprocessableEntity, "update.invalid_setting", nil)
		return
	}
	// Serialize with a running check: after a channel change it must neither finish with the
	// old channel's result nor leave it cached for the new setting.
	s.updateMu.Lock()
	previous, err := s.prereleases(r.Context())
	if err == nil {
		err = s.setPrereleases(r.Context(), *in.Prereleases)
	}
	if err == nil && previous != *in.Prereleases {
		err = s.clearUpdateCheck(r.Context())
	}
	s.updateMu.Unlock()
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.record(r, "update.settings", "", audit.OK, map[string]any{"prereleases": *in.Prereleases})
	v, err := s.updateView(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

type updateApplyRequest struct {
	Password string `json:"password"`
	Version  string `json:"version"` // the one that was shown for approval
}

func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request) {
	var in updateApplyRequest
	if !readJSON(w, r, &in) {
		return
	}
	if s.updateMode() == "off" {
		writeError(w, http.StatusConflict, "update.disabled", nil)
		return
	}
	if s.updateMode() == "image" {
		writeError(w, http.StatusConflict, "update.image_mode", nil)
		return
	}
	if ok, reason := s.updateSupport(); !ok {
		writeError(w, http.StatusConflict, reason, nil)
		return
	}
	ip := s.clientIP(r)
	if ok, wait := s.limiter.Allow(ip); !ok {
		secs := int(wait.Round(time.Second).Seconds())
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "auth.rate_limited", map[string]any{"retry_after": secs})
		return
	}
	a, err := s.auth.GetAdmin(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if err := s.auth.Authenticate(r.Context(), a.Username, in.Password); err != nil {
		if !errors.Is(err, auth.ErrBadCredentials) {
			s.log.Error("authentication error", "error", err)
		}
		s.limiter.Failure(ip)
		s.record(r, "update.apply", "", audit.Failed, map[string]any{"reason": "invalid_password"})
		writeError(w, http.StatusUnprocessableEntity, "update.invalid_password", nil)
		return
	}
	s.limiter.Success(ip)

	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	ctx := r.Context()
	if kinds, err := s.activeJobKinds(ctx); err != nil {
		s.writeDomainError(w, r, err)
		return
	} else if kinds["update"] {
		writeError(w, http.StatusConflict, "update.busy", nil)
		return
	} else if kinds["backup"] {
		writeError(w, http.StatusConflict, "update.conflict", map[string]any{"kind": "backup"})
		return
	} else if kinds["git.deploy"] {
		writeError(w, http.StatusConflict, "update.conflict", map[string]any{"kind": "git.deploy"})
		return
	} else if s.restoreActive.Load() {
		writeError(w, http.StatusConflict, "update.conflict", map[string]any{"kind": "restore"})
		return
	}
	st, err := launcher.Load(s.cfg.DataDir)
	if err != nil {
		s.log.Error("release state unreadable", "error", err)
		writeError(w, http.StatusConflict, "update.state_unreadable", nil)
		return
	}
	if st.Trial != nil {
		writeError(w, http.StatusConflict, "update.busy", nil)
		return
	}
	row, err := s.loadUpdateCheck(ctx)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if row.Error != "" || len(row.Raw) == 0 {
		writeError(w, http.StatusConflict, "update.not_available", nil)
		return
	}
	rel, err := update.Open(row.Raw, row.Sig, s.updateKeys)
	if err != nil {
		writeError(w, http.StatusConflict, "update.not_available", nil)
		return
	}
	if in.Version != rel.Version {
		writeError(w, http.StatusConflict, "update.release_changed", map[string]any{"version": rel.Version})
		return
	}
	pre, err := s.prereleases(ctx)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	asset, err := rel.For(s.updateVersion, s.updatePlatform, pre)
	if err != nil {
		writeError(w, http.StatusConflict, "update.not_available", map[string]any{"reason": updateReason(err)})
		return
	}
	if containsVersion(st.Blocked, rel.Version) {
		writeError(w, http.StatusConflict, "update.blocked", nil)
		return
	}
	need := s.updateDiskNeed(asset.Size)
	avail, err := s.updateFreeDisk(s.cfg.DataDir)
	if err != nil {
		s.log.Error("free disk check failed", "error", err)
		s.writeInternal(w, r, err)
		return
	}
	if avail < need {
		writeError(w, http.StatusConflict, "update.disk_space", map[string]any{"required": need, "available": avail})
		return
	}
	id, err := s.jobs.EnqueueExclusive(ctx, updateJobKind, "apply", updateApplyPayload{
		Version: rel.Version, From: s.updateVersion, Actor: "admin", IP: ip,
	}, time.Time{})
	if errors.Is(err, jobs.ErrDuplicate) {
		writeError(w, http.StatusConflict, "update.busy", nil)
		return
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.record(r, "update.apply", "", audit.OK, map[string]any{
		"from": s.updateVersion, "to": rel.Version, "job_id": id, "stage": "queued",
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"job_id": id, "version": rel.Version})
}
