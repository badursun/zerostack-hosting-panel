package control

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

func (s *Server) mailRoutes() []route {
	return []route{
		{http.MethodGet, "/api/mail/settings", true, s.getMailSettings},
		{http.MethodPut, "/api/mail/settings", true, s.putMailSettings},
		{http.MethodDelete, "/api/mail/services/{service}", true, s.removeMailService},
		{http.MethodPost, "/api/mail/test", true, s.sendTestMail},
		{http.MethodGet, "/api/mail/log", true, s.mailLog},
		{http.MethodGet, "/api/sites/{id}/notifications", true, s.siteNotifications},
	}
}

// windowLimiter allows at most limit events per window (used for test e-mails: 5/min).
type windowLimiter struct {
	mu     sync.Mutex
	times  []time.Time
	limit  int
	window time.Duration
	now    func() time.Time
}

func (l *windowLimiter) allow() (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	keep := l.times[:0]
	for _, t := range l.times {
		if now.Sub(t) < l.window {
			keep = append(keep, t)
		}
	}
	l.times = keep
	if len(l.times) >= l.limit {
		return false, l.times[0].Add(l.window).Sub(now)
	}
	l.times = append(l.times, now)
	return true, 0
}

type mailSMTPView struct {
	Configured   bool   `json:"configured"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	TLS          string `json:"tls"`
	From         string `json:"from"`
	PasswordSet  bool   `json:"password_set"`
	PasswordHint string `json:"password_hint"`
}

type mailResendView struct {
	Configured bool   `json:"configured"`
	From       string `json:"from"`
	APIKeySet  bool   `json:"api_key_set"`
	APIKeyHint string `json:"api_key_hint"`
}

type mailSettingsView struct {
	Primary            string         `json:"primary"`
	FallbackEnabled    bool           `json:"fallback_enabled"`
	DigestEnabled      bool           `json:"digest_enabled"`
	HealthDaily        bool           `json:"health_daily_enabled"`
	Recipients         []string       `json:"recipients"`
	RetentionDays      int            `json:"retention_days"`
	Language           string         `json:"language"`
	FormMailsPerHour   int            `json:"form_mails_per_hour"`
	FormMailsPerDay    int            `json:"form_mails_per_day"`
	AvailableLanguages []string       `json:"available_languages"`
	SMTP               mailSMTPView   `json:"smtp"`
	Resend             mailResendView `json:"resend"`
	Version            string         `json:"version"`
}

func (s *Server) mailView(st mail.Settings) mailSettingsView {
	recipients := st.Recipients
	if recipients == nil {
		recipients = []string{}
	}
	return mailSettingsView{
		Primary: st.Primary, FallbackEnabled: st.FallbackEnabled, DigestEnabled: st.DigestEnabled, HealthDaily: st.HealthDaily,
		Recipients: recipients, RetentionDays: st.RetentionDays, Language: st.Language,
		FormMailsPerHour: st.FormMailsPerHour, FormMailsPerDay: st.FormMailsPerDay,
		AvailableLanguages: s.mailer.AvailableLanguages(),
		SMTP: mailSMTPView{
			Configured: st.SMTP.Configured(),
			Host:       st.SMTP.Host, Port: st.SMTP.Port, Username: st.SMTP.Username, TLS: st.SMTP.TLS, From: st.SMTP.From,
			PasswordSet: st.SMTP.PasswordSet, PasswordHint: st.SMTP.PasswordHint,
		},
		Resend:  mailResendView{Configured: st.Resend.Configured(), From: st.Resend.From, APIKeySet: st.Resend.APIKeySet, APIKeyHint: st.Resend.APIKeyHint},
		Version: mail.SettingsVersion(st),
	}
}

func (s *Server) getMailSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.mailer.LoadSettings(r.Context())
	if err != nil {
		s.writeMailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.mailView(st))
}

type mailSettingsInput struct {
	Primary          string   `json:"primary"`
	FallbackEnabled  bool     `json:"fallback_enabled"`
	DigestEnabled    bool     `json:"digest_enabled"`
	HealthDaily      bool     `json:"health_daily_enabled"`
	Recipients       []string `json:"recipients"`
	RetentionDays    int      `json:"retention_days"`
	Language         string   `json:"language"`
	FormMailsPerHour int      `json:"form_mails_per_hour"`
	FormMailsPerDay  int      `json:"form_mails_per_day"`
	SMTP             struct {
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Username string `json:"username"`
		TLS      string `json:"tls"`
		From     string `json:"from"`
		Password string `json:"password"`
	} `json:"smtp"`
	Resend struct {
		From   string `json:"from"`
		APIKey string `json:"api_key"`
	} `json:"resend"`
	Version string `json:"version"`
}

func (s *Server) putMailSettings(w http.ResponseWriter, r *http.Request) {
	var in mailSettingsInput
	if !readJSON(w, r, &in) {
		return
	}
	settings := mail.Settings{
		Primary: in.Primary, FallbackEnabled: in.FallbackEnabled, DigestEnabled: in.DigestEnabled, HealthDaily: in.HealthDaily,
		Recipients: in.Recipients, RetentionDays: in.RetentionDays, Language: in.Language,
		FormMailsPerHour: in.FormMailsPerHour, FormMailsPerDay: in.FormMailsPerDay,
		SMTP: mail.SMTPConfig{
			Host: in.SMTP.Host, Port: in.SMTP.Port, Username: in.SMTP.Username, TLS: in.SMTP.TLS,
			From: in.SMTP.From, Password: in.SMTP.Password,
		},
		Resend: mail.ResendConfig{From: in.Resend.From, APIKey: in.Resend.APIKey},
	}
	saved, err := s.mailer.UpdateSettingsVersion(r.Context(), in.Version, settings)
	details := map[string]any{
		"mail": true, "primary": saved.Primary, "fallback_enabled": saved.FallbackEnabled,
		"digest_enabled": saved.DigestEnabled, "health_daily_enabled": saved.HealthDaily, "recipients": len(saved.Recipients),
		"smtp_password_changed": in.SMTP.Password != "", "resend_key_changed": in.Resend.APIKey != "",
	}
	s.audited(r, "settings.update", "", err, details)
	if err != nil {
		if s.mailConflict(w, r, err) {
			return
		}
		s.writeMailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.mailView(saved))
}

// mailConflict answers a stale mail save with the current settings; false when err is not a conflict.
func (s *Server) mailConflict(w http.ResponseWriter, r *http.Request, err error) bool {
	var me *mail.Error
	if !errors.As(err, &me) || me.Code != revision.ConflictCode {
		return false
	}
	cur, lerr := s.mailer.LoadSettings(r.Context())
	if lerr != nil {
		s.writeMailError(w, r, lerr)
		return true
	}
	writeConflict(w, s.mailView(cur))
	return true
}

func (s *Server) removeMailService(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("service")
	version := ""
	if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" {
		var in struct {
			Version string `json:"version"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		version = in.Version
	}
	saved, err := s.mailer.RemoveProviderVersion(r.Context(), version, name)
	s.audited(r, "settings.update", "", err, map[string]any{"mail": true, "removed": name, "primary": saved.Primary})
	if err != nil {
		if s.mailConflict(w, r, err) {
			return
		}
		s.writeMailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.mailView(saved))
}

func (s *Server) sendTestMail(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	var in struct {
		Service   string `json:"service"`
		Recipient string `json:"recipient"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if ok, wait := s.mailTest.allow(); !ok {
		writeError(w, http.StatusTooManyRequests, "mail.test_rate_limited",
			map[string]any{"retry_after_seconds": int(wait.Seconds()) + 1})
		return
	}
	res, err := s.mailer.SendTest(r.Context(), in.Service, in.Recipient)
	details := map[string]any{"provider": res.Provider, "outcome": res.Outcome}
	s.audited(r, "mail.test", "", err, details)
	if err != nil {
		s.writeMailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) mailLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	invalid := func(field string) {
		writeError(w, http.StatusUnprocessableEntity, "mail.invalid_filter", map[string]any{"field": field})
	}
	cursor := q.Get("cursor")
	if cursor == "" {
		cursor = q.Get("before")
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	filter := mail.LogFilter{
		Limit: limit, SiteID: q.Get("site"),
		Outcome: q.Get("outcome"), Provider: q.Get("provider"), Query: strings.TrimSpace(q.Get("q")),
	}
	var err error
	if cursor != "" {
		if filter.Before, err = strconv.ParseInt(cursor, 10, 64); err != nil || filter.Before < 0 {
			invalid("cursor")
			return
		}
	}
	if filter.FromMs, err = parseDateFilter(q.Get("from"), s.cfg.Location, false); err != nil {
		invalid("from")
		return
	}
	if filter.ToMs, err = parseDateFilter(q.Get("to"), s.cfg.Location, true); err != nil {
		invalid("to")
		return
	}
	if len(filter.Query) > 200 {
		invalid("q")
		return
	}
	switch filter.Outcome {
	case "", string(mail.Accepted), string(mail.Rejected), string(mail.Transient), string(mail.Unknown), mail.OutcomeSending:
	default:
		invalid("outcome")
		return
	}
	switch filter.Provider {
	case "", mail.ProviderSMTP, mail.ProviderResend:
	default:
		invalid("provider")
		return
	}
	page, err := s.mailer.Log(r.Context(), filter)
	if err != nil {
		s.writeMailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) siteNotifications(w http.ResponseWriter, r *http.Request) {
	data, err := s.mailer.SiteNotifications(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeMailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) writeMailError(w http.ResponseWriter, r *http.Request, err error) {
	var me *mail.Error
	if errors.As(err, &me) {
		status := http.StatusUnprocessableEntity
		if me.Code == "site.not_found" {
			status = http.StatusNotFound
		}
		writeError(w, status, me.Code, me.Params)
		return
	}
	s.writeDomainError(w, r, err)
}
