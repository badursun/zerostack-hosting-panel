package control

import (
	"net/http"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// maxFormPicks bounds one request; a site with more forms is done in several.
const maxFormPicks = 1000

func (s *Server) formsConnectRoutes() []route {
	return []route{
		{http.MethodGet, "/api/sites/{id}/forms/connect", true, s.planSiteForms},
		{http.MethodPost, "/api/sites/{id}/forms/connect", true, s.connectSiteForms},
	}
}

// planSiteForms lists the forms in the pages of a site and what connecting them would change.
func (s *Server) planSiteForms(w http.ResponseWriter, r *http.Request) {
	plan, err := s.pub.PlanForms(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) connectSiteForms(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Generation int64              `json:"generation"`
		Forms      []publish.FormPick `json:"forms"`
	}
	if !readJSONLimit(w, r, &in, 1<<20) {
		return
	}
	if in.Generation <= 0 || len(in.Forms) == 0 || len(in.Forms) > maxFormPicks {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	err := s.pub.ConnectForms(r.Context(), id, in.Generation, in.Forms)
	s.audited(r, "forms.connect", id, err, map[string]any{"forms": len(in.Forms)})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"connected": len(in.Forms)})
}
