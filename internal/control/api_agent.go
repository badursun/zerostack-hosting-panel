package control

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/agent/session"
	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// The site agent's sessions (ADR-0028, contract 3). Turns run in the background in
// internal/agent/session; these routes create, read, follow and stop them.

const agentSessionsMax = 200

// agentSystemPrompt is fixed per release: it comes first in every model call, so the provider
// can cache it.
const agentSystemPrompt = `You change one static website on request of its owner. You work in a draft copy of the site: ` +
	`nothing you change is live until the owner publishes the draft. Use the tools to look at the files before you change them, ` +
	`change only what the request needs, and keep the site's existing style. Never invent content the owner did not give you. ` +
	`When you are done, say in a few plain sentences what you changed.`

// agentProviderResolver finds a configured provider by id, read at each call (tests set
// s.agentProviders). Provider settings come with G1 part 4; until then every turn ends with
// agent.no_provider.
func (s *Server) agentProviderResolver() func(context.Context, string) (provider.Provider, error) {
	return func(ctx context.Context, id string) (provider.Provider, error) {
		if s.agentProviders == nil {
			return nil, agentCodeError("agent.no_provider")
		}
		return s.agentProviders(ctx, id)
	}
}

type agentCodeError string

func (e agentCodeError) Error() string     { return string(e) }
func (e agentCodeError) AgentCode() string { return string(e) }

func (s *Server) newAgentRuntime(ctx context.Context) (*session.Runtime, error) {
	cfg := session.DefaultConfig()
	cfg.System = agentSystemPrompt
	rt := session.New(s.db, providerModel{resolve: s.agentProviderResolver()}, opsTools{s.ops}, opsDrafts{s.ops}, cfg, s.log)
	rt.OnTurnEnd = func(rep session.TurnReport) {
		result := audit.OK
		if rep.Result == "error" {
			result = audit.Failed
		}
		details := map[string]any{"session": rep.Session.ID, "turn": rep.Turn, "model": rep.Session.Model, "provider": rep.Session.Provider,
			"calls": rep.Calls, "finish": rep.Result, "input_tokens": rep.Usage.Input, "output_tokens": rep.Usage.Output,
			"cache_read_tokens": rep.Usage.CacheRead, "ms": rep.Duration.Milliseconds()}
		if rep.Reason != "" {
			details["reason"] = rep.Reason
		}
		if rep.Usage.Cost != nil {
			details["cost"], details["cost_source"] = *rep.Usage.Cost, rep.Usage.CostSource
		}
		_ = s.audit.Record(context.Background(), audit.Entry{At: s.nowTime(), Actor: "agent:" + rep.Session.ID, Action: "agent.turn",
			Target: rep.Session.SiteID, Result: result, Details: details})
	}
	if err := rt.Recover(ctx); err != nil {
		return nil, err
	}
	return rt, nil
}

func (s *Server) agentRoutes() []route {
	return []route{
		{http.MethodGet, "/api/agent/sessions", true, s.listAgentSessions},
		{http.MethodPost, "/api/agent/sessions", true, s.createAgentSession},
		{http.MethodGet, "/api/agent/sessions/{id}", true, s.getAgentSession},
		{http.MethodDelete, "/api/agent/sessions/{id}", true, s.deleteAgentSession},
		{http.MethodPost, "/api/agent/sessions/{id}/messages", true, s.postAgentMessage},
		{http.MethodGet, "/api/agent/sessions/{id}/stream", true, s.streamAgentSession},
		{http.MethodPost, "/api/agent/sessions/{id}/stop", true, s.stopAgentSession},
		{http.MethodPut, "/api/agent/sessions/{id}/model", true, s.setAgentSessionModel},
	}
}

func (s *Server) writeAgentError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, session.ErrNotFound):
		writeError(w, http.StatusNotFound, "agent.session_not_found", nil)
	case errors.Is(err, session.ErrBusy):
		writeError(w, http.StatusConflict, "agent.busy", nil)
	case errors.Is(err, session.ErrFull):
		writeError(w, http.StatusTooManyRequests, "agent.too_many_running", nil)
	case errors.Is(err, session.ErrEmpty):
		writeError(w, http.StatusUnprocessableEntity, "agent.empty_message", nil)
	default:
		s.writeDomainError(w, r, err)
	}
}

func (s *Server) listAgentSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.agent.List(r.Context(), agentSessionsMax)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	// A session whose draft waits with changes says so in the list (QA #14).
	type item struct {
		session.Session
		DraftChanges int `json:"draft_changes"`
	}
	out := make([]item, len(list))
	for i, sess := range list {
		out[i] = item{Session: sess}
		if sess.DraftID == "" || sess.Running() {
			continue
		}
		if d, err := s.ops.GetDraft(r.Context(), adminPrincipal, sess.DraftID); err == nil && d.State == publish.DraftOpen {
			if changes, err := s.ops.Changes(r.Context(), adminPrincipal, sess.DraftID); err == nil {
				out[i].DraftChanges = len(changes)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *Server) createAgentSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SiteID   string `json:"site_id"`
		Provider string `json:"provider_id"`
		Model    string `json:"model"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.SiteID == "" || len(in.Provider) > 100 || len(in.Model) > 200 {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	if _, err := s.pub.Get(r.Context(), in.SiteID); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	sess, err := s.agent.Create(r.Context(), in.SiteID, in.Provider, in.Model)
	s.audited(r, "agent.session_created", in.SiteID, err, map[string]any{"session": sess.ID, "provider": in.Provider, "model": in.Model})
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) getAgentSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.agent.Get(r.Context(), id)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	msgs, err := s.agent.Messages(r.Context(), id)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	// The newest event id lets the chat follow from here: a turn started on another device shows
	// up without opening the session again (QA #10).
	last, err := s.agent.LastEvent(r.Context(), id)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "messages": session.UIMessages(id, msgs), "last_event_id": last})
}

func (s *Server) deleteAgentSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.agent.Get(r.Context(), id)
	if err == nil {
		err = s.agent.Delete(r.Context(), id)
	}
	if err == nil {
		// Its draft and uploads go with it; the live site does not change.
		if derr := s.ops.DeleteSessionData(r.Context(), id); derr != nil {
			s.log.Error("cannot delete an agent session's draft and uploads", "session", id, "error", derr)
		}
	}
	s.audited(r, "agent.session_deleted", sess.SiteID, err, map[string]any{"session": id})
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// postAgentMessage starts a turn and answers with its live stream (the AI SDK sends a message and
// reads the answer from the same request).
func (s *Server) postAgentMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Text    string   `json:"text"`
		Uploads []string `json:"upload_ids"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Text) > 32<<10 || len(in.Uploads) > 20 {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	before, err := s.agent.LastEvent(r.Context(), id)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	turn, err := s.agent.Send(r.Context(), id, in.Text, in.Uploads)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	s.audited(r, "agent.message", "", nil, map[string]any{"session": id, "turn": turn})
	s.agent.ServeStream(w, r, id, before)
}

// streamAgentSession follows a session: after Last-Event-ID (or ?after=), or from the start of the
// running turn; 204 when nothing runs and no id was given.
func (s *Server) streamAgentSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	raw := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if raw == "" {
		raw = r.URL.Query().Get("after")
	}
	if raw != "" {
		after, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || after < 0 {
			writeError(w, http.StatusBadRequest, "request.invalid_form", nil)
			return
		}
		if _, err := s.agent.Get(r.Context(), id); err != nil {
			s.writeAgentError(w, r, err)
			return
		}
		s.agent.ServeStream(w, r, id, after)
		return
	}
	after, ok, err := s.agent.StreamStart(r.Context(), id)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.agent.ServeStream(w, r, id, after)
}

func (s *Server) stopAgentSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.agent.Stop(r.Context(), id)
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	s.audited(r, "agent.stopped", "", nil, map[string]any{"session": id})
	w.WriteHeader(http.StatusNoContent)
}

// setAgentSessionModel changes the provider and model of a session from its next turn on (QA #15).
func (s *Server) setAgentSessionModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Provider string `json:"provider_id"`
		Model    string `json:"model"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Provider == "" || in.Model == "" || len(in.Provider) > 100 || len(in.Model) > 200 {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	sess, err := s.agent.Get(r.Context(), id)
	if err == nil && sess.Running() {
		err = session.ErrBusy
	}
	if err == nil {
		err = s.agent.SetModel(r.Context(), id, in.Provider, in.Model)
	}
	s.audited(r, "agent.model_changed", sess.SiteID, err, map[string]any{"session": id, "provider": in.Provider, "model": in.Model})
	if err != nil {
		s.writeAgentError(w, r, err)
		return
	}
	sess, _ = s.agent.Get(r.Context(), id)
	writeJSON(w, http.StatusOK, sess)
}
