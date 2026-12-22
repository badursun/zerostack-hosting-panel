package control

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

func (s *Server) getSiteHolding(w http.ResponseWriter, r *http.Request) {
	h, err := s.pub.GetSiteHolding(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"holding": h})
}

func (s *Server) putSiteHolding(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UseDefault bool          `json:"use_default"`
		Page       *holding.Page `json:"page"`
		Version    string        `json:"version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	page := holding.Page{}
	if in.Page != nil {
		page = *in.Page
	}
	h, err := s.pub.SetSiteHoldingVersion(r.Context(), r.PathValue("id"), in.Version, in.UseDefault, page)
	details := map[string]any{"holding_use_default": in.UseDefault}
	if !in.UseDefault {
		details["holding_template"] = page.Template
	}
	s.audited(r, "site.update", r.PathValue("id"), err, details)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"holding": h})
}

// uploadHoldingLogo accepts a PNG, JPEG or WebP image of at most 200 KB as multipart "file"
// (or "logo"). The content, never the file name, decides whether it is accepted.
func (s *Server) uploadHoldingLogo(w http.ResponseWriter, r *http.Request) {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, "request.content_type", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, holding.MaxLogoBytes+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
		return
	}
	var data []byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeError(w, http.StatusRequestEntityTooLarge, "holding.logo_too_large", nil)
				return
			}
			writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
			return
		}
		name := part.FormName()
		if (name != "file" && name != "logo") || data != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			continue
		}
		b, err := io.ReadAll(io.LimitReader(part, holding.MaxLogoBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
			return
		}
		if len(b) > holding.MaxLogoBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "holding.logo_too_large", nil)
			return
		}
		data = b
	}
	if data == nil {
		writeError(w, http.StatusUnprocessableEntity, "holding.invalid_logo", nil)
		return
	}
	logo, err := s.pub.SaveHoldingLogo(r.Context(), data)
	s.audited(r, "settings.update", "", err, map[string]any{"holding_logo": true})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logo": logo})
}

func previewLang(setting, accept string, langs []string) string {
	if setting != "auto" {
		if slices.Contains(langs, setting) {
			return setting
		}
		return i18n.Source
	}
	for part := range strings.SplitSeq(accept, ",") {
		tag := strings.TrimSpace(strings.Split(part, ";")[0])
		if tag == "" {
			continue
		}
		if slices.Contains(langs, tag) {
			return tag
		}
		base, _, _ := strings.Cut(tag, "-")
		if slices.Contains(langs, base) {
			return base
		}
	}
	return i18n.Source
}

// previewHolding renders a holding page for the panel before it is saved or switched on. The
// page description travels base64url-encoded in d, so the panel can show unsaved edits in an
// iframe of its own origin without putting HTML into the panel document.
func (s *Server) previewHolding(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("d")
	if raw == "" {
		writeError(w, http.StatusBadRequest, "holding.invalid_page", nil)
		return
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) > 64<<10 {
		writeError(w, http.StatusUnprocessableEntity, "holding.invalid_page", nil)
		return
	}
	var in struct {
		State   string          `json:"state"`
		Page    holding.Page    `json:"page"`
		Contact holding.Contact `json:"contact_details"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "holding.invalid_page", nil)
		return
	}
	page, err := holding.NormalizePage(in.Page)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	contact, err := holding.NormalizeContact(in.Contact)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	cats, err := i18n.Load()
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	var langSetting string
	_ = s.db.R.QueryRowContext(r.Context(), `SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&langSetting)
	if langSetting == "" {
		langSetting = "en"
	}
	lang := previewLang(langSetting, r.Header.Get("Accept-Language"), cats.Languages())
	var logoURI string
	if page.Logo != nil {
		if data, err := s.pub.HoldingLogoData(r.Context(), *page.Logo); err == nil {
			if uri, err := holding.DataURI(*page.Logo, data); err == nil {
				logoURI = uri
			}
		}
	}
	mode := in.State
	if mode != holding.ModeSuspended {
		mode = holding.ModeMaintenance
	}
	body := holding.Render(holding.RenderOptions{Lang: lang, Mode: mode, Page: page, Contact: contact, LogoDataURI: logoURI})
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
