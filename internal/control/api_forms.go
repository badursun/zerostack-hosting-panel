package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

// JobFormsPrune removes old message text and rows in portions every night.
// JobFormsReport mails the admin about a filling quarantine at most once a day.
const (
	JobFormsPrune  = "forms.prune"
	JobFormsReport = "forms.report"
)

func (s *Server) formsRoutes() []route {
	return []route{
		{http.MethodGet, "/api/sites/{id}/forms", true, s.getSiteForms},
		{http.MethodPut, "/api/sites/{id}/forms", true, s.putSiteForms},
		{http.MethodGet, "/api/sites/{id}/forms/messages", true, s.listFormMessages},
		{http.MethodGet, "/api/sites/{id}/forms/messages/{mid}", true, s.getFormMessage},
		{http.MethodPost, "/api/sites/{id}/forms/messages/{mid}/send", true, s.sendFormMessage},
		{http.MethodDelete, "/api/sites/{id}/forms/messages/{mid}", true, s.deleteFormMessage},
		{http.MethodPost, "/api/sites/{id}/forms/messages/delete", true, s.deleteFormMessages},
		{http.MethodPost, "/api/sites/{id}/forms/test", true, s.testFormMessage},
		{http.MethodGet, "/api/forms/summary", true, s.formsSummary},
	}
}

func (s *Server) formsUnavailable(w http.ResponseWriter, r *http.Request) bool {
	if s.forms == nil {
		writeError(w, http.StatusServiceUnavailable, "forms.unavailable", nil)
		return true
	}
	if err := s.forms.Unavailable(); err != nil {
		writeError(w, http.StatusServiceUnavailable, "forms.unavailable", map[string]any{"reason": err.Error()})
		return true
	}
	return false
}

func (s *Server) writeFormsError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *forms.Error
	if errors.As(err, &fe) {
		status := http.StatusUnprocessableEntity
		switch fe.Code {
		case "site.not_found", "forms.message_not_found":
			status = http.StatusNotFound
		case "forms.invalid_state", "forms.turnstile_changed", revision.ConflictCode:
			status = http.StatusConflict
		case "forms.unavailable":
			status = http.StatusServiceUnavailable
		case "forms.turnstile_unreachable":
			status = http.StatusBadGateway
		}
		writeError(w, status, fe.Code, fe.Params)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "forms.message_not_found", nil)
		return
	}
	s.log.Error("forms request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal", nil)
}

func (s *Server) mailReady(r *http.Request) bool {
	if s.mailer == nil {
		return false
	}
	st, err := s.mailer.LoadSettings(r.Context())
	if err != nil {
		return false
	}
	return st.Primary != "" && st.IsConfigured(st.Primary)
}

type formsSettingsView struct {
	Recipients         []string `json:"recipients"`
	Subject            string   `json:"subject"`
	ThanksPath         string   `json:"thanks_path"`
	RetentionDays      int      `json:"retention_days"`
	MailsPerHour       int      `json:"mails_per_hour"`
	TurnstileSiteKey   string   `json:"turnstile_site_key"`
	TurnstileSecretSet bool     `json:"turnstile_secret_set"`
}

func (s *Server) formsView(r *http.Request, siteID string) (map[string]any, error) {
	site, err := s.forms.SiteByID(r.Context(), siteID)
	if err != nil {
		return nil, err
	}
	counts, err := s.forms.FormCounts(r.Context(), siteID)
	if err != nil {
		return nil, err
	}
	recipients := site.Settings.Recipients
	if recipients == nil {
		recipients = []string{}
	}
	secretSet := s.forms.TurnstileSecretSet(r.Context(), siteID)
	problem, err := s.turnstileProblem(r.Context(), siteID, site.Settings.TurnstileSiteKey, secretSet)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"enabled": site.FormsEnabled,
		"settings": formsSettingsView{
			Recipients: recipients, Subject: site.Settings.Subject, ThanksPath: site.Settings.ThanksPath,
			RetentionDays: site.Settings.RetentionDays, MailsPerHour: site.Settings.MailsPerHour,
			TurnstileSiteKey:   site.Settings.TurnstileSiteKey,
			TurnstileSecretSet: secretSet,
		},
		"state":                s.forms.FormState(site, s.mailReady(r)),
		"counts":               counts,
		"owner_email":          site.OwnerEmail,
		"recipients_effective": s.forms.Recipients(site),
		"turnstile_problem":    problem,
		"version":              forms.FormsVersion(site.FormsEnabled, site.Settings),
	}, nil
}

func (s *Server) getSiteForms(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	view, err := s.formsView(r, r.PathValue("id"))
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func decodeSettingsInput(raw json.RawMessage, outerSecret **string) (*forms.Settings, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, &forms.Error{Code: "forms.invalid_settings"}
	}
	if v, ok := probe["turnstile_secret"]; ok {
		var sec string
		if err := json.Unmarshal(v, &sec); err != nil {
			return nil, &forms.Error{Code: "forms.invalid_settings"}
		}
		if outerSecret != nil && strings.TrimSpace(sec) != "" {
			*outerSecret = &sec
		}
		delete(probe, "turnstile_secret")
	}
	b, err := json.Marshal(probe)
	if err != nil {
		return nil, err
	}
	st, err := forms.ParseSettings(b)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Server) putSiteForms(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	id := r.PathValue("id")
	var raw map[string]json.RawMessage
	if !readJSON(w, r, &raw) {
		return
	}
	version := ""
	if v, ok := raw["version"]; ok {
		if err := json.Unmarshal(v, &version); err != nil {
			writeError(w, http.StatusBadRequest, "request.invalid_json", nil)
			return
		}
		delete(raw, "version")
	}
	var enabled *bool
	for _, key := range []string{"enabled", "forms_enabled"} {
		if v, ok := raw[key]; ok {
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				writeError(w, http.StatusBadRequest, "request.invalid_json", nil)
				return
			}
			enabled = &b
			delete(raw, key)
		}
	}
	var secret *string
	if v, ok := raw["turnstile_secret"]; ok {
		var sec string
		if err := json.Unmarshal(v, &sec); err != nil {
			writeError(w, http.StatusBadRequest, "request.invalid_json", nil)
			return
		}
		secret = &sec
		delete(raw, "turnstile_secret")
	}
	var settings *forms.Settings
	if nested, ok := raw["settings"]; ok {
		st, err := decodeSettingsInput(nested, &secret)
		if err != nil {
			s.writeFormsError(w, r, err)
			return
		}
		settings = st
		for k := range raw {
			if k != "settings" {
				writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", map[string]any{"field": k})
				return
			}
		}
	} else if len(raw) > 0 {
		b, _ := json.Marshal(raw)
		st, err := decodeSettingsInput(b, &secret)
		if err != nil {
			s.writeFormsError(w, r, err)
			return
		}
		settings = st
	}
	site, err := s.forms.UpdateSiteFormsVersion(r.Context(), id, version, enabled, settings, secret)
	details := map[string]any{}
	if enabled != nil {
		details["enabled"] = *enabled
	}
	if settings != nil {
		details["recipients"] = len(settings.Recipients)
		details["mails_per_hour"] = settings.MailsPerHour
	}
	if secret != nil && strings.TrimSpace(*secret) != "" {
		details["turnstile_secret_changed"] = true
	}
	s.audited(r, "forms.update", id, err, details)
	if err != nil {
		var fe *forms.Error
		if errors.As(err, &fe) && fe.Code == revision.ConflictCode {
			current, verr := s.formsView(r, id)
			if verr == nil {
				writeConflict(w, current)
				return
			}
		}
		s.writeFormsError(w, r, err)
		return
	}
	// Turning the forms switch changes whether the proxy sends /_zerostack/* to the forms
	// listener for this site's domains.
	s.requestReconcile()
	s.syncTurnstileAfterFormsChange(context.WithoutCancel(r.Context()), id, site.Settings.TurnstileSiteKey)
	view, err := s.formsView(r, id)
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func parseMessageID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusUnprocessableEntity, "forms.invalid_filter", map[string]any{"field": "id"})
		return 0, false
	}
	return id, true
}

func (s *Server) listFormMessages(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	siteID := r.PathValue("id")
	if _, err := s.forms.SiteByID(r.Context(), siteID); err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	q := r.URL.Query()
	before := int64(0)
	if raw := firstNonEmptyStr(q.Get("before"), q.Get("cursor")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusUnprocessableEntity, "forms.invalid_filter", map[string]any{"field": "before"})
			return
		}
		before = n
	}
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeError(w, http.StatusUnprocessableEntity, "forms.invalid_filter", map[string]any{"field": "limit"})
			return
		}
		limit = n
	}
	msgs, next, err := s.forms.ListMessages(r.Context(), siteID, q.Get("state"), before, limit)
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs, "next_cursor": next, "next_before": next})
}

func firstNonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) getFormMessage(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	siteID := r.PathValue("id")
	mid, ok := parseMessageID(w, r)
	if !ok {
		return
	}
	detail, err := s.forms.GetMessage(r.Context(), siteID, mid)
	s.audited(r, "forms.message.open", siteID, err, map[string]any{"message": mid})
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": detail})
}

func (s *Server) sendFormMessage(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	siteID := r.PathValue("id")
	mid, ok := parseMessageID(w, r)
	if !ok {
		return
	}
	msg, err := s.forms.ResendMessage(r.Context(), siteID, mid)
	s.audited(r, "forms.message.send", siteID, err, map[string]any{"message": mid})
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg})
}

func (s *Server) deleteFormMessage(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	siteID := r.PathValue("id")
	mid, ok := parseMessageID(w, r)
	if !ok {
		return
	}
	err := s.forms.DeleteMessage(r.Context(), siteID, mid)
	s.audited(r, "forms.message.delete", siteID, err, map[string]any{"message": mid})
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) deleteFormMessages(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	siteID := r.PathValue("id")
	var in struct {
		State string `json:"state"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, err := s.forms.DeleteMessagesByState(r.Context(), siteID, in.State)
	s.audited(r, "forms.message.delete", siteID, err, map[string]any{"state": in.State, "count": n})
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (s *Server) testFormMessage(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	siteID := r.PathValue("id")
	site, err := s.forms.SiteByID(r.Context(), siteID)
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	ok, wait := s.allowFormsTest(siteID)
	if !ok {
		writeError(w, http.StatusTooManyRequests, "forms.test_rate_limited",
			map[string]any{"retry_after_seconds": int(wait.Seconds()) + 1})
		return
	}
	if state := s.forms.FormState(site, s.mailReady(r)); state != "ready" {
		s.audited(r, "forms.test", siteID, &forms.Error{Code: "forms.not_ready", Params: map[string]any{"state": state}},
			map[string]any{"state": state})
		writeError(w, http.StatusUnprocessableEntity, "forms.not_ready", map[string]any{"state": state})
		return
	}
	testMsg, err := s.forms.CreateTestMessage(r.Context(), siteID)
	if err != nil {
		s.audited(r, "forms.test", siteID, err, nil)
		s.writeFormsError(w, r, err)
		return
	}
	// Waits for the mail, but not for a slow service or the messages of other sites: then it is "waiting".
	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		if _, derr := s.forms.DeliverDue(context.WithoutCancel(r.Context())); derr != nil {
			s.log.Warn("forms test delivery pass failed", "site", siteID, "error", derr)
		}
	}()
	select {
	case <-delivered:
	case <-time.After(15 * time.Second):
	case <-r.Context().Done():
	}
	// Report the state of the test message as the panel toast needs it.
	status := "waiting"
	if detail, gerr := s.forms.GetMessage(r.Context(), siteID, testMsg.ID); gerr == nil {
		status = detail.State
	}
	var aerr error
	if status != "sent" {
		aerr = errors.New("test message not sent")
	}
	s.audited(r, "forms.test", siteID, aerr, map[string]any{"status": status})
	writeJSON(w, http.StatusOK, map[string]any{"status": status})
}

func (s *Server) allowFormsTest(siteID string) (bool, time.Duration) {
	s.formsTestMu.Lock()
	if s.formsTest == nil {
		s.formsTest = map[string]*windowLimiter{}
	}
	l := s.formsTest[siteID]
	if l == nil {
		l = &windowLimiter{limit: 5, window: time.Minute, now: time.Now}
		s.formsTest[siteID] = l
	}
	s.formsTestMu.Unlock()
	return l.allow()
}

func (s *Server) formsSummary(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	list, err := s.forms.Summary(r.Context())
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": list})
}

func (s *Server) formsReportJob(ctx context.Context, _ json.RawMessage) error {
	sent, err := s.forms.SendQuarantineReport(ctx)
	if err != nil {
		return err
	}
	if sent {
		s.log.Info("form quarantine report sent")
	}
	return nil
}

func (s *Server) formsPruneJob(ctx context.Context, _ json.RawMessage) error {
	st, err := s.forms.Prune(ctx)
	if err != nil {
		return err
	}
	if st.Wiped > 0 || st.Deleted > 0 {
		s.log.Info("forms pruned", "wiped", st.Wiped, "deleted", st.Deleted)
	}
	return nil
}
