package control

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

type settingsView struct {
	PublicPagesLanguage string `json:"public_pages_language"`
}

func (s *Server) settingsRoutes() []route {
	return []route{
		{http.MethodGet, "/api/settings", true, s.getSettings},
		{http.MethodPut, "/api/settings", true, s.putSettings},
	}
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v := settingsView{PublicPagesLanguage: "en"}
	var lang string
	err := s.db.R.QueryRowContext(r.Context(), `SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&lang)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.writeDomainError(w, r, err)
		return
	}
	if lang != "" {
		v.PublicPagesLanguage = lang
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsView
	if !readJSON(w, r, &in) {
		return
	}
	cats, err := i18n.Load()
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	valid := in.PublicPagesLanguage == "auto"
	for _, l := range cats.Languages() {
		valid = valid || l == in.PublicPagesLanguage
	}
	if !valid {
		writeError(w, http.StatusUnprocessableEntity, "settings.invalid_language", nil)
		return
	}
	_, err = s.db.W.ExecContext(r.Context(), `INSERT INTO settings (key, value, updated_at) VALUES ('public_pages_language', ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, in.PublicPagesLanguage, time.Now().UnixMilli())
	if err == nil {
		err = s.pub.WriteManifest(r.Context(), "")
	}
	s.audited(r, "settings.update", "", err, map[string]any{"public_pages_language": in.PublicPagesLanguage})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}
