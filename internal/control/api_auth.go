package control

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
)

type sessionInfo struct {
	Authenticated bool   `json:"authenticated"`
	SetupRequired bool   `json:"setup_required,omitempty"`
	Username      string `json:"username,omitempty"`
	CSRFToken     string `json:"csrf_token,omitempty"`
	// BusinessTimezone is the IANA zone the server uses for calendar days (filters, expiry,
	// schedules). The panel computes "today" and range presets in this zone, not the browser's.
	BusinessTimezone string `json:"business_timezone,omitempty"`
	// Onboarding: the first steps after the installation are not done yet.
	Onboarding bool `json:"onboarding,omitempty"`
	// Version is the running version; WhatsNewSeen the release whose "What's new" the
	// administrator closed last (empty before the first one).
	Version      string `json:"version,omitempty"`
	WhatsNewSeen string `json:"whats_new_seen,omitempty"`
}

func (s *Server) signedIn(ctx context.Context, username, csrf string) sessionInfo {
	return sessionInfo{Authenticated: true, Username: username, CSRFToken: csrf, BusinessTimezone: s.businessTimezone(),
		Onboarding: s.onboardingOpen(ctx), Version: s.updateVersion, WhatsNewSeen: s.whatsNewSeen(ctx)}
}

func (s *Server) businessTimezone() string {
	if s.cfg.BusinessTZ != "" {
		return s.cfg.BusinessTZ
	}
	if s.cfg.Location != nil {
		return s.cfg.Location.String()
	}
	return "UTC"
}

// auditActorKey carries the actor of a request that has no session yet: the user a successful
// sign-in is for.
type auditActorKey struct{}

func (s *Server) record(r *http.Request, action, target, result string, details map[string]any) {
	actor := "admin"
	if name, ok := r.Context().Value(auditActorKey{}).(string); ok && name != "" {
		actor = name
	} else if p := mcpPrincipalFrom(r.Context()); p != nil {
		// A handler called through /mcp: the token is the actor (ADR-0027).
		actor = "mcp:" + p.Name
		if details == nil {
			details = map[string]any{}
		}
		details["via"], details["token"] = "mcp", p.ID
	} else if sessionID(r) == "" && action != "auth.logout" {
		actor = "anonymous"
	}
	e := audit.Entry{At: s.nowTime(), Actor: actor, IP: s.clientIP(r), Action: action, Target: target, Result: result, Details: details}
	if actor == "anonymous" && (result == audit.Failed || result == audit.Denied) {
		if err := s.recordThrottledAudit(r.Context(), e, true); err != nil {
			s.log.Error("audit write failed", "action", action, "error", err)
		}
		return
	}
	if err := s.audit.Record(r.Context(), e); err != nil {
		s.log.Error("audit write failed", "action", action, "error", err)
	}
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieName()); err == nil && s.auth.Touch(r.Context(), c.Value) == nil {
		a, err := s.auth.GetAdmin(r.Context())
		if err == nil {
			writeJSON(w, http.StatusOK, s.signedIn(r.Context(), a.Username, s.auth.CSRFToken(c.Value)))
			return
		}
	}
	has, err := s.auth.HasAdmin(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionInfo{SetupRequired: !has})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// The second step, when it is on: a code from the app or one of the recovery codes.
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, username string) {
	id, err := s.auth.NewSession(r.Context(), s.clientIP(r), r.UserAgent())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.setSessionCookie(w, id)
	writeJSON(w, http.StatusOK, s.signedIn(r.Context(), username, s.auth.CSRFToken(id)))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	attempt, wait, ok := s.beginAuthAttempt(r.Context(), s.attemptAddress(r))
	if !ok {
		writeRateLimited(w, wait)
		s.record(r, "auth.login", "", audit.Denied, map[string]any{"reason": "rate_limited"})
		return
	}
	if err := s.auth.Authenticate(r.Context(), c.Username, c.Password); err != nil {
		if !errors.Is(err, auth.ErrBadCredentials) {
			s.log.Error("authentication error", "error", err)
		}
		attempt.Fail()
		s.record(r, "auth.login", "", audit.Failed, nil)
		writeError(w, http.StatusUnauthorized, "auth.invalid_credentials", nil)
		return
	}
	tf, err := s.auth.GetTwoFactor(r.Context())
	if err != nil {
		attempt.Cancel()
		s.writeInternal(w, r, err)
		return
	}
	via := ""
	if tf.Enabled {
		reason, err := s.secondFactor(r.Context(), c.Code, c.RecoveryCode)
		switch {
		case err != nil:
			attempt.Cancel()
			s.writeInternal(w, r, err)
			return
		case reason == "missing":
			// The password was right; the panel now asks for the code. Not a failure.
			attempt.Cancel()
			writeError(w, http.StatusUnauthorized, "auth.code_required", nil)
			return
		case reason != "":
			attempt.Fail()
			s.record(r, "auth.login", "", audit.Failed, map[string]any{"reason": reason})
			writeError(w, http.StatusUnauthorized, "auth.invalid_code", nil)
			return
		}
		via = "totp"
		if c.RecoveryCode != "" {
			via = "recovery_code"
		}
	}
	attempt.Succeed()
	s.syncLimiterPassword(r.Context())
	done := s.recoverySpace()
	defer done()
	var details map[string]any
	if via != "" {
		details = map[string]any{"second_factor": via}
	}
	// A sign-in that succeeded is the user's own; a failed one stays anonymous and never records
	// the name that was typed.
	s.record(r.WithContext(context.WithValue(r.Context(), auditActorKey{}, c.Username)), "auth.login", "", audit.OK, details)
	s.startSession(w, r, c.Username)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	_ = s.auth.EndSession(r.Context(), sessionID(r))
	s.clearSessionCookie(w)
	s.record(r, "auth.logout", "", audit.OK, nil)
	writeJSON(w, http.StatusOK, sessionInfo{})
}

type setupRequest struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
	Language string `json:"language"` // panel language at first setup; becomes the public pages language
}

func (s *Server) createAdmin(w http.ResponseWriter, r *http.Request) {
	var req setupRequest
	if !readJSON(w, r, &req) {
		return
	}
	if has, _ := s.auth.HasAdmin(r.Context()); has || s.setup == nil {
		writeError(w, http.StatusConflict, "setup.already_done", nil)
		return
	}
	if !auth.ValidUsername(req.Username) {
		writeError(w, http.StatusUnprocessableEntity, "setup.invalid_username", nil)
		return
	}
	if err := auth.CheckPasswordPolicy(req.Password); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "auth.weak_password", map[string]any{"min": auth.MinPasswordLength, "max": auth.MaxPasswordLength})
		return
	}
	// Missing language keeps the previous default for older clients; a supported language
	// becomes the language of public pages and e-mails from the start.
	if req.Language != "" && !slices.Contains(s.cats.Languages(), req.Language) {
		writeError(w, http.StatusUnprocessableEntity, "setup.invalid_language", nil)
		return
	}
	attempt, _, ok := s.beginAuthAttempt(r.Context(), s.attemptAddress(r))
	if !ok || !s.setup.Consume(req.Token) {
		if attempt != nil {
			attempt.Fail()
		}
		s.record(r, "auth.setup", "", audit.Denied, nil)
		writeError(w, http.StatusForbidden, "setup.invalid_token", nil)
		return
	}
	done := s.recoverySpace()
	defer done()
	if err := s.auth.CreateAdmin(r.Context(), req.Username, req.Password); err != nil {
		attempt.Cancel()
		s.writeAdminCreateError(w, r, err)
		return
	}
	attempt.Succeed()
	if req.Language != "" {
		if _, err := s.db.W.ExecContext(r.Context(), `INSERT INTO settings (key, value, updated_at) VALUES ('public_pages_language', ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, req.Language, time.Now().UnixMilli()); err != nil {
			s.log.Error("cannot save the public pages language", "error", err)
		} else if err := s.pub.WriteManifest(r.Context(), ""); err != nil {
			s.log.Error("cannot write the manifest after the setup", "error", err)
		}
	}
	s.record(r, "auth.setup", req.Username, audit.OK, nil)
	if err := s.setOnboarding(r.Context(), true); err != nil {
		s.log.Error("cannot open the first steps", "error", err)
	}
	if err := s.markWhatsNewSeen(r.Context()); err != nil {
		s.log.Error("cannot store the version as seen", "error", err)
	}
	s.startSession(w, r, req.Username)
}

type passwordChange struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (s *Server) writeAdminCreateError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrAdminExists) {
		writeError(w, http.StatusConflict, "setup.already_done", nil)
		return
	}
	s.writeInternal(w, r, err)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordChange
	if !readJSON(w, r, &req) {
		return
	}
	a, err := s.auth.GetAdmin(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	attempt, wait, ok := s.beginAuthAttempt(r.Context(), s.attemptAddress(r))
	if !ok {
		writeRateLimited(w, wait)
		return
	}
	if s.auth.Authenticate(r.Context(), a.Username, req.Current) != nil {
		attempt.Fail()
		s.record(r, "auth.password_change", "", audit.Failed, nil)
		// Not 401: 401 means "no session or it ended" to the panel client, which signs out.
		writeError(w, http.StatusUnprocessableEntity, "auth.invalid_current_password", nil)
		return
	}
	attempt.Succeed()
	done := s.recoverySpace()
	defer done()
	if err := s.auth.SetPassword(r.Context(), req.New); err != nil {
		if errors.Is(err, auth.ErrWeakPassword) {
			writeError(w, http.StatusUnprocessableEntity, "auth.weak_password", map[string]any{"min": auth.MinPasswordLength, "max": auth.MaxPasswordLength})
			return
		}
		s.writeInternal(w, r, err)
		return
	}
	s.syncLimiterPassword(r.Context())
	s.record(r, "auth.password_change", "", audit.OK, nil)
	s.startSession(w, r, a.Username) // every old session, including this one, has ended
}

type sessionView struct {
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
	ExpiresAt time.Time `json:"expires_at"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"user_agent"`
	Current   bool      `json:"current"`
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.auth.Sessions(r.Context(), sessionID(r))
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	out := make([]sessionView, 0, len(list))
	for _, x := range list {
		out = append(out, sessionView{x.CreatedAt, x.LastSeen, x.ExpiresAt, x.IP, x.UserAgent, x.Current})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *Server) endOtherSessions(w http.ResponseWriter, r *http.Request) {
	n, err := s.auth.EndOtherSessions(r.Context(), sessionID(r))
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.record(r, "auth.sessions_revoked", "", audit.OK, map[string]any{"count": n})
	writeJSON(w, http.StatusOK, map[string]any{"ended": n})
}
