package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/archive"
	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/preview"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

func (s *Server) siteRoutes() []route {
	return []route{
		{http.MethodGet, "/api/sites", true, s.listSites},
		{http.MethodPost, "/api/sites", true, s.createSite},
		{http.MethodGet, "/api/sites/{id}", true, s.getSite},
		{http.MethodPatch, "/api/sites/{id}", true, s.updateSite},
		{http.MethodDelete, "/api/sites/{id}", true, s.withRecoverySpace(s.deleteSite)},
		{http.MethodPost, "/api/sites/{id}/extend", true, s.extendSite},
		{http.MethodPost, "/api/sites/{id}/state", true, s.setSiteState},
		{http.MethodGet, "/api/sites/{id}/holding", true, s.getSiteHolding},
		{http.MethodPut, "/api/sites/{id}/holding", true, s.putSiteHolding},
		{http.MethodPost, "/api/holding/logo", true, s.uploadHoldingLogo},
		{http.MethodGet, "/api/holding/preview", true, s.previewHolding},
		{http.MethodPost, "/api/sites/{id}/content", true, s.replaceContent},
		{http.MethodGet, "/api/sites/{id}/redirects", true, s.getRedirects},
		{http.MethodPut, "/api/sites/{id}/redirects", true, s.putRedirects},
		{http.MethodGet, "/api/sites/{id}/files", true, s.listFiles},
		{http.MethodGet, "/api/sites/{id}/files/text", true, s.readText},
		{http.MethodPut, "/api/sites/{id}/files/text", true, s.writeText},
		{http.MethodGet, "/api/sites/{id}/files/raw", true, s.downloadFile},
		{http.MethodPost, "/api/sites/{id}/files/upload", true, s.uploadFiles},
		{http.MethodPost, "/api/sites/{id}/files/mkdir", true, s.makeDir},
		{http.MethodPost, "/api/sites/{id}/files/rename", true, s.renameFile},
		{http.MethodDelete, "/api/sites/{id}/files", true, s.removeFile},
		{http.MethodGet, "/api/sites/{id}/releases", true, s.listReleases},
		{http.MethodPost, "/api/sites/{id}/preview", true, s.previewLink},
		{http.MethodGet, "/api/sites/{id}/thumbnail", true, s.previewLink},
		{http.MethodPost, "/api/sites/{id}/releases/{gen}/rollback", true, s.rollback},
	}
}

// writeDomainError maps publish and archive refusals to responses.
func (s *Server) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	if s.writeDiskFull(w, r, err) {
		return
	}
	var pe *publish.Error
	var ae *archive.Error
	var he *holding.Error
	var rc *revision.Conflict
	switch {
	case errors.As(err, &rc):
		writeConflict(w, rc.Current)
	case errors.As(err, &he):
		writeError(w, http.StatusUnprocessableEntity, he.Code, nil)
	case errors.As(err, &pe):
		status := http.StatusUnprocessableEntity
		switch {
		case pe.Code == "site.not_found" || pe.Code == "files.not_found" || pe.Code == "release.not_found" || pe.Code == "backup.not_found":
			status = http.StatusNotFound
		case pe.Code == "files.conflict" || pe.Code == "files.exists" || pe.Code == "domain.taken" || pe.Code == "site.conflict" || pe.Code == "backup.busy" || pe.Code == revision.ConflictCode:
			status = http.StatusConflict
		}
		writeError(w, status, pe.Code, pe.Params)
	case errors.As(err, &ae):
		params := map[string]any{}
		if ae.Entry != "" {
			params["entry"] = ae.Entry
		}
		writeError(w, http.StatusUnprocessableEntity, ae.Code, params)
	case errors.Is(err, context.Canceled):
		writeError(w, http.StatusRequestTimeout, "request.cancelled", nil)
	default:
		s.writeInternal(w, r, err)
	}
}

func (s *Server) audited(r *http.Request, action, site string, err error, details map[string]any) {
	result := audit.OK
	if err != nil {
		result = audit.Failed
		if details == nil {
			details = map[string]any{}
		}
		var pe *publish.Error
		var ae *archive.Error
		var cfe *cloudflare.Error
		var rc *revision.Conflict
		switch {
		case errors.As(err, &rc):
			details["error"] = rc.Error()
		case errors.As(err, &pe):
			details["error"] = pe.Code
		case errors.As(err, &ae):
			details["error"] = ae.Code
		case errors.As(err, &cfe):
			details["error"] = cfe.Code
		default:
			if diskfull.IsFull(err) {
				details["error"] = "disk_full"
			} else {
				details["error"] = "internal"
			}
		}
	}
	s.record(r, action, site, result, details)
}

// extendDeadlines gives long uploads and publications time to finish.
func extendDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(30 * time.Minute)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

// saveUpload streams one multipart file part to a temp file, enforcing the size limit.
func (s *Server) saveUpload(part io.Reader) (string, error) {
	dir := filepath.Join(s.cfg.DataDir, "control", "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "upload-*.zip")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(part, s.cfg.MaxUpload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > s.cfg.MaxUpload {
		err = &publish.Error{Code: "upload.too_large", Params: map[string]any{"max": s.cfg.MaxUpload}}
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// readZipForm reads a multipart form with text fields and one "file" part (the ZIP).
// maxRedirectsField bounds the JSON list of first redirect rules a new site's form may carry:
// 1000 rules of ordinary length fit with room to spare.
const maxRedirectsField = 512 << 10

func (s *Server) readZipForm(w http.ResponseWriter, r *http.Request) (map[string]string, string, error) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" {
		return nil, "", &publish.Error{Code: "request.content_type"}
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", &publish.Error{Code: "request.invalid_form"}
	}
	fields := map[string]string{}
	zipPath := ""
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			if zipPath != "" {
				os.Remove(zipPath)
			}
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return nil, "", &publish.Error{Code: "upload.too_large", Params: map[string]any{"max": s.cfg.MaxUpload}}
			}
			return nil, "", &publish.Error{Code: "request.invalid_form"}
		}
		name := part.FormName()
		if part.FileName() != "" && name == "file" && zipPath == "" {
			if zipPath, err = s.saveUpload(part); err != nil {
				return nil, "", err
			}
			fields["_file"] = filepath.Base(part.FileName())
			continue
		}
		if name == "_file" {
			continue
		}
		if name == "redirects" {
			b, _ := io.ReadAll(io.LimitReader(part, maxRedirectsField+1))
			if len(b) > maxRedirectsField {
				if zipPath != "" {
					os.Remove(zipPath)
				}
				return nil, "", &publish.Error{Code: "redirect.too_many", Params: map[string]any{"max": 1000}}
			}
			fields[name] = string(b)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(part, 4096))
		fields[name] = string(b)
	}
	if zipPath == "" {
		return fields, "", &publish.Error{Code: "upload.missing_file"}
	}
	return fields, zipPath, nil
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	list, err := s.pub.List(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": list})
}

func (s *Server) createSite(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	finishProgress, onProgress := s.beginUploadProgress(r)
	defer finishProgress()
	onProgress = s.testOnlyPublishHold(r, onProgress)
	fields, zipPath, err := s.readZipForm(w, r)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer os.Remove(zipPath)
	ownerNotice := fields["owner_notice"] == "1" || fields["owner_notice"] == "true"
	var redirects []content.Redirect
	if v := fields["redirects"]; v != "" {
		if json.Unmarshal([]byte(v), &redirects) != nil {
			s.writeDomainError(w, r, &publish.Error{Code: "request.invalid_form"})
			return
		}
	}
	site, rep, err := s.pub.Create(r.Context(), publish.CreateInput{Name: fields["name"], Domain: fields["domain"],
		OpensOn: fields["opens_on"], ExpiresOn: fields["expires_on"], ZipPath: zipPath, Source: fields["_file"],
		OwnerEmail: fields["owner_email"], OwnerNotice: ownerNotice, OnProgress: onProgress,
		Redirects: redirects, AllowExternalRedirects: s.cfg.AllowExternalRedirects, WWW: fields["www"] == "1" || fields["www"] == "true"})
	s.audited(r, "site.create", site.ID, err, map[string]any{"files": rep.Files, "skipped": rep.SkippedTotal})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"site": site, "report": rep})
}

func (s *Server) getSite(w http.ResponseWriter, r *http.Request) {
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": site})
}

func (s *Server) updateSite(w http.ResponseWriter, r *http.Request) {
	var in publish.DetailsInput
	if !readJSON(w, r, &in) {
		return
	}
	site, err := s.pub.UpdateDetailsVersion(r.Context(), r.PathValue("id"), in)
	s.audited(r, "site.update", r.PathValue("id"), err, nil)
	if s.forms != nil {
		s.forms.InvalidateSite(r.PathValue("id"))
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if in.Domains != nil {
		s.syncTurnstileSiteDomains(context.WithoutCancel(r.Context()), r.PathValue("id"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": site})
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.pub.Delete(r.Context(), r.PathValue("id"), in.Confirm)
	s.audited(r, "site.delete", r.PathValue("id"), err, nil)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	s.turnstileAfterSiteDeleted(ctx, r.PathValue("id"))
	// Form messages are personal data: they go with the site, not after the general retention.
	if err := s.forms.DeleteSiteData(ctx, r.PathValue("id")); err != nil {
		s.log.Warn("form data of a deleted site not removed; the next prune retries", "site", r.PathValue("id"), "error", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) extendSite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DryRun bool `json:"dry_run"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ext, err := s.pub.ExtendOneYear(r.Context(), r.PathValue("id"), in.DryRun)
	if !in.DryRun {
		s.audited(r, "site.extend", r.PathValue("id"), err, map[string]any{"from": ext.From, "to": ext.To})
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"extension": ext, "applied": !in.DryRun})
}

func (s *Server) setSiteState(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State            string `json:"state"`
		MaintenanceUntil string `json:"maintenance_until"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var err error
	details := map[string]any{"state": in.State}
	if in.State == "maintenance" {
		var until *time.Time
		if raw := strings.TrimSpace(in.MaintenanceUntil); raw != "" {
			t, perr := time.Parse(time.RFC3339, raw)
			if perr != nil {
				writeError(w, http.StatusUnprocessableEntity, "site.invalid_maintenance_until", nil)
				return
			}
			until = &t
			details["maintenance_until"] = t.UTC().Format(time.RFC3339)
		}
		err = s.pub.SetMaintenance(r.Context(), r.PathValue("id"), until)
	} else {
		err = s.pub.SetState(r.Context(), r.PathValue("id"), in.State)
	}
	s.audited(r, "site.state", r.PathValue("id"), err, details)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	resp := map[string]any{"state": in.State}
	if d, ok := details["maintenance_until"]; ok {
		resp["maintenance_until"] = d
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) replaceContent(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	finishProgress, onProgress := s.beginUploadProgress(r)
	defer finishProgress()
	fields, zipPath, err := s.readZipForm(w, r)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer os.Remove(zipPath)
	if fields["confirm"] != "replace-all" {
		writeError(w, http.StatusUnprocessableEntity, "site.replace_confirmation", nil)
		return
	}
	rep, err := s.pub.ReplaceContentProgress(r.Context(), r.PathValue("id"), zipPath, fields["_file"], onProgress)
	s.audited(r, "site.replace_content", r.PathValue("id"), err, map[string]any{"files": rep.Files, "skipped": rep.SkippedTotal})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

func (s *Server) getRedirects(w http.ResponseWriter, r *http.Request) {
	rules, err := s.pub.Redirects(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"redirects": rules, "version": publish.RedirectsVersion(rules)})
}

func (s *Server) putRedirects(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Redirects []content.Redirect `json:"redirects"`
		Version   string             `json:"version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.pub.SetRedirectsVersion(r.Context(), r.PathValue("id"), in.Version, in.Redirects, s.cfg.AllowExternalRedirects)
	s.audited(r, "site.redirects", r.PathValue("id"), err, map[string]any{"count": len(in.Redirects)})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"redirects": in.Redirects})
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	l, err := s.pub.ListFiles(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) readText(w http.ResponseWriter, r *http.Request) {
	text, fi, err := s.pub.ReadText(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": fi, "content": text})
}

func (s *Server) writeText(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Content string `json:"content"`
		ETag    string `json:"etag"`
	}
	if !readJSONLimit(w, r, &in, 2*publish.MaxEditableBytes) {
		return
	}
	if len(in.Content) > publish.MaxEditableBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "files.too_large", nil)
		return
	}
	path := r.URL.Query().Get("path")
	fi, err := s.pub.WriteFile(r.Context(), r.PathValue("id"), path, in.ETag, []byte(in.Content))
	s.audited(r, "file.write", r.PathValue("id"), err, map[string]any{"path": path})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": fi})
}

// downloadFile serves a site file as an attachment in a sandbox: uploaded HTML or SVG is never
// rendered as a document of the panel origin.
func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	f, fi, err := s.pub.OpenFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", fi.Type)
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(fi.Path)}))
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.FormatInt(fi.Size, 10))
	_, _ = io.Copy(w, f)
}

func (s *Server) uploadFiles(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, "request.content_type", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
		return
	}
	// Spool parts to temp files first so a failed request publishes nothing.
	var uploads []publish.Upload
	var temps []*os.File
	defer func() {
		for _, t := range temps {
			t.Close()
			os.Remove(t.Name())
		}
	}()
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
			return
		}
		if part.FormName() != "files" || part.FileName() == "" {
			continue
		}
		if len(uploads) >= 500 {
			writeError(w, http.StatusUnprocessableEntity, "files.too_many", nil)
			return
		}
		tmpDir := filepath.Join(s.cfg.DataDir, "control", "tmp")
		if err := os.MkdirAll(tmpDir, 0o700); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		tmp, err := os.CreateTemp(tmpDir, "file-*")
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		temps = append(temps, tmp)
		if _, err := io.Copy(tmp, part); err != nil {
			if s.writeDiskFull(w, r, err) {
				return
			}
			writeError(w, http.StatusRequestEntityTooLarge, "upload.too_large", map[string]any{"max": s.cfg.MaxUpload})
			return
		}
		tmp.Seek(0, io.SeekStart)
		uploads = append(uploads, publish.Upload{Name: filepath.Base(part.FileName()), R: tmp})
	}
	if len(uploads) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "upload.missing_file", nil)
		return
	}
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = "/"
	}
	out, err := s.pub.UploadFiles(r.Context(), r.PathValue("id"), dir, uploads)
	s.audited(r, "file.upload", r.PathValue("id"), err, map[string]any{"dir": dir, "count": len(uploads)})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

func (s *Server) makeDir(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.pub.MakeDir(r.Context(), r.PathValue("id"), in.Path)
	s.audited(r, "file.mkdir", r.PathValue("id"), err, map[string]any{"path": in.Path})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": in.Path})
}

func (s *Server) renameFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.pub.Rename(r.Context(), r.PathValue("id"), in.From, in.To)
	s.audited(r, "file.rename", r.PathValue("id"), err, map[string]any{"from": in.From, "to": in.To})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": in.To})
}

func (s *Server) removeFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	err := s.pub.Remove(r.Context(), r.PathValue("id"), path)
	s.audited(r, "file.delete", r.PathValue("id"), err, map[string]any{"path": path})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": path})
}

func (s *Server) listReleases(w http.ResponseWriter, r *http.Request) {
	list, err := s.pub.Releases(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"releases": list, "retain": publish.RetainReleases})
}

func (s *Server) rollback(w http.ResponseWriter, r *http.Request) {
	gen, err := strconv.ParseInt(r.PathValue("gen"), 10, 64)
	if err != nil || gen <= 0 {
		writeError(w, http.StatusNotFound, "release.not_found", nil)
		return
	}
	newGen, err := s.pub.Rollback(r.Context(), r.PathValue("id"), gen)
	s.audited(r, "site.rollback", r.PathValue("id"), err, map[string]any{"to_release": gen})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"generation": newGen})
}

// previewLink issues a signed, short-lived link that opens the site on the preview host
// (ADR-0010), so it can be checked before its DNS points here.
func (s *Server) previewLink(w http.ResponseWriter, r *http.Request) {
	if s.cfg.PreviewHost == "" {
		writeError(w, http.StatusNotFound, "preview.disabled", nil)
		return
	}
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	key, err := s.pub.PreviewKey(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	exp := time.Now().Add(preview.LinkTTL)
	link := s.cfg.PreviewURL + preview.OpenPath + preview.Sign(key, site.ID, preview.PurposePreview, exp)
	if r.Method == http.MethodGet { // the panel's own picture of the site, not worth an audit entry
		exp = time.Now().Add(preview.TTL)
		link = s.cfg.PreviewURL + preview.ThumbPath + preview.Sign(key, site.ID, preview.PurposeThumb, exp) + "/?g=" + strconv.FormatInt(site.Generation, 10)
	} else {
		s.audited(r, "site.preview", site.ID, nil, nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": link, "expires_at": exp.UTC()})
}
