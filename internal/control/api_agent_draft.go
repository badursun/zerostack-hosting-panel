package control

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/session"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
)

// A session's uploads and draft, as the chat shows them (ADR-0028): files given with a message,
// the draft's change list, a read-only file view, a preview link, Publish and Discard. Only the
// administrator publishes, from here; it is never a tool.

const agentUploadsPerRequest = 20

var adminPrincipal = siteops.Principal{Kind: siteops.KindAdmin}

func (s *Server) agentDraftRoutes() []route {
	return []route{
		{http.MethodPost, "/api/agent/sessions/{id}/uploads", true, s.postAgentUploads},
		{http.MethodGet, "/api/agent/sessions/{id}/draft", true, s.getAgentDraft},
		{http.MethodGet, "/api/agent/sessions/{id}/draft/file", true, s.getAgentDraftFile},
		{http.MethodPost, "/api/agent/sessions/{id}/draft/preview", true, s.previewAgentDraft},
		{http.MethodPost, "/api/agent/sessions/{id}/draft/publish", true, s.publishAgentDraft},
		{http.MethodPost, "/api/agent/sessions/{id}/draft/discard", true, s.discardAgentDraft},
		{http.MethodPost, "/api/agent/sessions/{id}/draft/update", true, s.updateAgentDraft},
	}
}

func (s *Server) writeAgentDraftError(w http.ResponseWriter, r *http.Request, err error) {
	var pe *publish.Error
	if errors.As(err, &pe) {
		switch pe.Code {
		case "draft.live_changed", "draft.closed":
			writeError(w, http.StatusConflict, pe.Code, pe.Params)
			return
		case "draft.not_found":
			writeError(w, http.StatusNotFound, pe.Code, pe.Params)
			return
		}
	}
	s.writeAgentError(w, r, err)
}

// postAgentUploads stores the files given with the next message, private to the session.
func (s *Server) postAgentUploads(w http.ResponseWriter, r *http.Request) {
	sess, err := s.agent.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	extendDeadlines(w)
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, "request.content_type", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
		return
	}
	out := []siteops.Upload{}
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
			part.Close()
			continue
		}
		if len(out) == agentUploadsPerRequest {
			part.Close()
			writeError(w, http.StatusUnprocessableEntity, "agent.too_many_files", map[string]any{"max": agentUploadsPerRequest})
			return
		}
		u, err := s.ops.AddUpload(r.Context(), adminPrincipal, sess.SiteID, sess.ID, part.FileName(), part)
		part.Close()
		if err != nil {
			s.writeAgentDraftError(w, r, err)
			return
		}
		out = append(out, u)
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploads": out})
}

// sessionDraft is the session and its draft id; ok is false (and the answer written) when the
// session has no draft yet.
func (s *Server) sessionDraft(w http.ResponseWriter, r *http.Request) (session.Session, bool) {
	sess, err := s.agent.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeAgentError(w, r, err)
		return sess, false
	}
	if sess.DraftID == "" {
		writeError(w, http.StatusNotFound, "draft.not_found", nil)
		return sess, false
	}
	return sess, true
}

func (s *Server) getAgentDraft(w http.ResponseWriter, r *http.Request) {
	sess, err := s.agent.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	if sess.DraftID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"draft": nil, "changes": []any{}})
		return
	}
	draft, err := s.ops.GetDraft(r.Context(), adminPrincipal, sess.DraftID)
	if err != nil {
		var pe *publish.Error
		if errors.As(err, &pe) && pe.Code == "draft.not_found" {
			writeJSON(w, http.StatusOK, map[string]any{"draft": nil, "changes": []any{}})
			return
		}
		s.writeAgentDraftError(w, r, err)
		return
	}
	changes := []siteops.DraftChange{}
	if draft.State == publish.DraftOpen {
		list, err := s.ops.Changes(r.Context(), adminPrincipal, sess.DraftID)
		if err != nil {
			s.writeAgentDraftError(w, r, err)
			return
		}
		changes = append(changes, list...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": draft, "changes": changes})
}

// getAgentDraftFile is the read-only view of one file of the draft.
func (s *Server) getAgentDraftFile(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.sessionDraft(w, r)
	if !ok {
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" || !strings.HasPrefix(path, "/") {
		writeError(w, http.StatusUnprocessableEntity, "files.invalid_path", nil)
		return
	}
	f, err := s.ops.Read(r.Context(), adminPrincipal, siteops.Target{SiteID: sess.SiteID, DraftID: sess.DraftID}, path, nil)
	if err != nil {
		s.writeAgentDraftError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) previewAgentDraft(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.sessionDraft(w, r)
	if !ok {
		return
	}
	link, exp, err := s.ops.PreviewLink(r.Context(), adminPrincipal, sess.DraftID)
	if err != nil {
		s.writeAgentDraftError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": link, "expires_at": exp})
}

// publishAgentDraft makes the draft live; it refuses when the live site changed meanwhile.
func (s *Server) publishAgentDraft(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.sessionDraft(w, r)
	if !ok {
		return
	}
	if sess.Running() {
		writeError(w, http.StatusConflict, "agent.busy", nil)
		return
	}
	rel, err := s.ops.Publish(r.Context(), adminPrincipal, sess.DraftID)
	if err != nil {
		s.writeAgentDraftError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

// updateAgentDraft moves the draft onto the current live release after Publish was refused
// because live changed; files both changed keep the live version and are listed.
func (s *Server) updateAgentDraft(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.sessionDraft(w, r)
	if !ok {
		return
	}
	if sess.Running() {
		writeError(w, http.StatusConflict, "agent.busy", nil)
		return
	}
	up, err := s.ops.UpdateDraft(r.Context(), adminPrincipal, sess.DraftID)
	if err != nil {
		s.writeAgentDraftError(w, r, err)
		return
	}
	// The agent learns it at its next turn (it would otherwise ask what happened).
	text := "The owner updated the draft from the live site; it now starts from the current live release."
	if len(up.Conflicts) > 0 {
		text += " These files were changed on the live site too, so the draft now has their live version and the earlier change to them is gone: " + strings.Join(up.Conflicts, ", ") + "."
	}
	if err := s.agent.AddNote(r.Context(), sess.ID, session.Note{Kind: "draft_updated", Text: text, Files: up.Conflicts}); err != nil {
		s.log.Error("cannot add the draft update to the agent session", "session", sess.ID, "error", err)
	}
	writeJSON(w, http.StatusOK, up)
}

func (s *Server) discardAgentDraft(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.sessionDraft(w, r)
	if !ok {
		return
	}
	if sess.Running() {
		writeError(w, http.StatusConflict, "agent.busy", nil)
		return
	}
	if err := s.ops.DiscardDraft(r.Context(), adminPrincipal, sess.DraftID); err != nil {
		s.writeAgentDraftError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
