package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

type settingsView struct {
	PublicPagesLanguage string          `json:"public_pages_language"`
	HoldingPage         holding.Page    `json:"holding_page"`
	ContactDetails      holding.Contact `json:"contact_details"`
	Version             string          `json:"version"`
}

func settingsVersion(v settingsView) string {
	return revision.Of(struct {
		PublicPagesLanguage string          `json:"public_pages_language"`
		HoldingPage         holding.Page    `json:"holding_page"`
		ContactDetails      holding.Contact `json:"contact_details"`
	}{v.PublicPagesLanguage, v.HoldingPage, v.ContactDetails})
}

func (s *Server) settingsFrom(ctx context.Context, q publish.QueryRower) (settingsView, error) {
	v := settingsView{PublicPagesLanguage: "en"}
	var lang string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&lang)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return settingsView{}, err
	}
	if lang != "" {
		v.PublicPagesLanguage = lang
	}
	page, contact, err := s.pub.HoldingSettingsQ(ctx, q)
	if err != nil {
		return settingsView{}, err
	}
	v.HoldingPage, v.ContactDetails = page, contact
	v.Version = settingsVersion(v)
	return v, nil
}

func (s *Server) settingsRoutes() []route {
	return []route{
		{http.MethodGet, "/api/settings", true, s.getSettings},
		{http.MethodPut, "/api/settings", true, s.putSettings},
		{http.MethodGet, "/api/system", true, s.getSystem},
	}
}

// getSystem describes how this installation is set up (read-only: it comes from the
// environment), so the panel can tell where a domain's DNS has to point.
func (s *Server) getSystem(w http.ResponseWriter, _ *http.Request) {
	ips := []string{}
	for _, ip := range s.checker.PublicIPs {
		ips = append(ips, ip.String())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": buildinfo.Version, "proxy": s.provider.Name(), "public_ips": ips,
		"panel_host": s.cfg.PanelHost, "preview_host": s.cfg.PreviewHost,
		"domain_checks": s.cfg.ProbeAddr != "", "max_upload": s.cfg.MaxUpload,
	})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.settingsFrom(r.Context(), s.db.R)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

type settingsInput struct {
	PublicPagesLanguage *string          `json:"public_pages_language"`
	HoldingPage         *holding.Page    `json:"holding_page"`
	ContactDetails      *holding.Contact `json:"contact_details"`
	Version             string           `json:"version"`
}

var errStaleSettings = errors.New("settings changed elsewhere")

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsInput
	if !readJSON(w, r, &in) {
		return
	}
	cats, err := i18n.Load()
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if in.PublicPagesLanguage != nil {
		valid := *in.PublicPagesLanguage == "auto"
		for _, l := range cats.Languages() {
			valid = valid || l == *in.PublicPagesLanguage
		}
		if !valid {
			writeError(w, http.StatusUnprocessableEntity, "settings.invalid_language", nil)
			return
		}
	}
	var pageJSON, contactJSON string
	if in.HoldingPage != nil {
		pg, err := holding.NormalizePage(*in.HoldingPage)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		if pg.Logo != nil {
			if _, err := s.pub.HoldingLogoData(r.Context(), *pg.Logo); err != nil {
				s.writeDomainError(w, r, err)
				return
			}
		}
		b, err := json.Marshal(pg)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		pageJSON = string(b)
	}
	if in.ContactDetails != nil {
		contact, err := holding.NormalizeContact(*in.ContactDetails)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		b, err := json.Marshal(contact)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		contactJSON = string(b)
	}
	now := time.Now().UnixMilli()
	err = s.db.Tx(r.Context(), func(tx *sql.Tx) error {
		current, err := s.settingsFrom(r.Context(), tx)
		if err != nil {
			return err
		}
		if in.Version == "" || in.Version != current.Version {
			return errStaleSettings
		}
		upsert := func(key, value string) error {
			_, err := tx.ExecContext(r.Context(), `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, value, now)
			return err
		}
		if in.PublicPagesLanguage != nil {
			if err := upsert("public_pages_language", *in.PublicPagesLanguage); err != nil {
				return err
			}
		}
		if in.HoldingPage != nil {
			if err := upsert(publish.SettingHoldingPage, pageJSON); err != nil {
				return err
			}
		}
		if in.ContactDetails != nil {
			if err := upsert(publish.SettingContactDetails, contactJSON); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errStaleSettings) {
		current, cerr := s.settingsFrom(r.Context(), s.db.R)
		if cerr != nil {
			s.writeDomainError(w, r, cerr)
			return
		}
		writeConflict(w, current)
		s.audited(r, "settings.update", "", revision.NewConflict(nil), nil)
		return
	}
	if err == nil {
		err = s.pub.WriteManifest(r.Context(), "")
	}
	details := map[string]any{}
	if in.PublicPagesLanguage != nil {
		details["public_pages_language"] = *in.PublicPagesLanguage
	}
	if in.HoldingPage != nil {
		details["holding_template"] = in.HoldingPage.Template
	}
	if in.ContactDetails != nil {
		details["contact_details"] = true
	}
	s.audited(r, "settings.update", "", err, details)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Answer with the complete current view, as GET does; a caller that changed one field
	// still gets the other stored settings.
	s.getSettings(w, r)
}
