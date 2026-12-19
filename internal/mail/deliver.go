package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	netmail "net/mail"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// Job kinds handled by the mail service.
const (
	JobReminders = "mail.reminders"
	JobDeliver   = "mail.deliver"
	JobRetention = "mail.retention"
)

// Retry delays for transient outcomes (and Resend's Unknown within its idempotency window).
// The first attempt is immediate; up to three retries follow at 1, 5 and 30 minutes.
var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

// resendIdempotencyWindow is how long Resend honours an Idempotency-Key.
const resendIdempotencyWindow = 24 * time.Hour

type messageRow struct {
	ID              int64
	EventID         int64
	Recipient       string
	Subject         string
	State           string
	LastError       string
	EventKey        string
	Threshold       string
	PeriodExpiresOn string
	Payload         string
	SiteID          sql.NullString
	SiteExists      bool
	SiteName        string
	SiteDomain      string
	SiteExpires     string
	SiteDeleted     bool
	OwnerEmail      string
	OwnerNotice     bool
}

type attemptRow struct {
	ID                int64
	MessageID         int64
	Provider          string
	AttemptNo         int
	StartedAt         int64
	FinishedAt        sql.NullInt64
	Outcome           sql.NullString
	ProviderFault     bool
	ProviderMessageID string
	Error             string
	FallbackOf        sql.NullInt64
}

func (s *Service) loadMessage(ctx context.Context, id int64) (messageRow, error) {
	var m messageRow
	var siteID sql.NullString
	var siteName, siteExpires sql.NullString
	var siteDeleted sql.NullInt64
	var ownerEmail sql.NullString
	var ownerNotice sql.NullInt64
	var siteDomain string
	err := s.db.R.QueryRowContext(ctx, `SELECT m.id, m.event_id, m.recipient, m.subject, m.state, m.last_error,
		e.key, e.threshold, e.period_expires_on, e.payload, e.site_id,
		s.id, s.name, s.expires_on, s.deleted_at, s.owner_email, s.owner_notice,
		coalesce((SELECT d.domain FROM site_domains d WHERE d.site_id = s.id ORDER BY d.is_primary DESC, d.domain LIMIT 1), '')
		FROM mail_messages m
		JOIN notification_events e ON e.id = m.event_id
		LEFT JOIN sites s ON s.id = e.site_id
		WHERE m.id = ?`, id).Scan(
		&m.ID, &m.EventID, &m.Recipient, &m.Subject, &m.State, &m.LastError,
		&m.EventKey, &m.Threshold, &m.PeriodExpiresOn, &m.Payload, &m.SiteID,
		&siteID, &siteName, &siteExpires, &siteDeleted, &ownerEmail, &ownerNotice, &siteDomain)
	if err != nil {
		return m, err
	}
	m.SiteExists = siteID.Valid
	m.SiteName = siteName.String
	m.SiteExpires = siteExpires.String
	m.SiteDeleted = siteDeleted.Valid
	m.OwnerEmail = ownerEmail.String
	m.OwnerNotice = ownerNotice.Int64 != 0
	m.SiteDomain = siteDomain
	return m, nil
}

func (s *Service) loadAttempts(ctx context.Context, messageID int64) ([]attemptRow, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, message_id, provider, attempt_no, started_at, finished_at,
		outcome, provider_fault, provider_message_id, error_sanitized, fallback_of_attempt_id
		FROM mail_attempts WHERE message_id = ? ORDER BY attempt_no`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []attemptRow
	for rows.Next() {
		var a attemptRow
		var fault int
		if err := rows.Scan(&a.ID, &a.MessageID, &a.Provider, &a.AttemptNo, &a.StartedAt, &a.FinishedAt,
			&a.Outcome, &fault, &a.ProviderMessageID, &a.Error, &a.FallbackOf); err != nil {
			return nil, err
		}
		a.ProviderFault = fault != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

type nextAction struct {
	final      string // sent | failed | uncertain; empty when another attempt is needed
	provider   string
	fallbackOf sql.NullInt64
	delay      time.Duration
}

func hasUnknownOutcome(attempts []attemptRow) bool {
	for _, a := range attempts {
		if Outcome(a.Outcome.String) == Unknown {
			return true
		}
	}
	return false
}

// decideNext computes what follows an attempt outcome: finalize the message, retry the same
// provider, or switch to the fallback provider. Unknown SMTP outcomes are never retried or
// sent through the fallback; Resend Unknown is retried only within its 24-hour idempotency
// window and only on the same provider with the same key. If any earlier attempt of this
// message was Unknown, the fallback is never used and the final state is uncertain: the
// message may already have been accepted by the primary provider.
func decideNext(last attemptRow, attempts []attemptRow, st Settings, now time.Time) nextAction {
	if last.Outcome.String == string(Accepted) {
		return nextAction{final: "sent"}
	}
	hasUnknown := hasUnknownOutcome(attempts)
	phaseIsFallback := last.FallbackOf.Valid
	phaseAttempts := 0
	firstPhaseStart := last.StartedAt
	for _, a := range attempts {
		if a.Provider == last.Provider && a.FallbackOf.Valid == phaseIsFallback {
			phaseAttempts++
			if a.StartedAt < firstPhaseStart {
				firstPhaseStart = a.StartedAt
			}
		}
	}
	other := OtherProvider(last.Provider)
	fallbackAvailable := st.Primary != "" && st.FallbackEnabled && !phaseIsFallback && other != "" && st.IsConfigured(other)

	switch Outcome(last.Outcome.String) {
	case Rejected:
		if !last.ProviderFault {
			if hasUnknown {
				return nextAction{final: "uncertain"}
			}
			return nextAction{final: "failed"}
		}
		if fallbackAvailable && !hasUnknown {
			return nextAction{provider: other, fallbackOf: sql.NullInt64{Int64: last.ID, Valid: true}}
		}
		if hasUnknown {
			return nextAction{final: "uncertain"}
		}
		return nextAction{final: "failed"}

	case Unknown:
		if last.Provider == ProviderResend {
			withinWindow := now.Sub(time.UnixMilli(firstPhaseStart)) < resendIdempotencyWindow
			if withinWindow && phaseAttempts <= len(retryDelays) {
				return nextAction{provider: last.Provider, fallbackOf: last.FallbackOf, delay: retryDelays[phaseAttempts-1]}
			}
		}
		return nextAction{final: "uncertain"}

	case Transient:
		if phaseAttempts <= len(retryDelays) {
			return nextAction{provider: last.Provider, fallbackOf: last.FallbackOf, delay: retryDelays[phaseAttempts-1]}
		}
		if fallbackAvailable && !hasUnknown {
			return nextAction{provider: other, fallbackOf: sql.NullInt64{Int64: last.ID, Valid: true}}
		}
		if hasUnknown {
			return nextAction{final: "uncertain"}
		}
		return nextAction{final: "failed"}
	}
	return nextAction{final: "failed"}
}

func (s *Service) finalize(ctx context.Context, messageID int64, state, lastErr string) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE mail_messages SET state = ?, last_error = ?, updated_at = ?
		WHERE id = ? AND state NOT IN ('sent', 'failed', 'uncertain')`, state, lastErr, s.clock().UnixMilli(), messageID)
	return err
}

// cancelWithoutAttempt marks a message failed without contacting a provider (site deleted
// or expiry changed since the reminder was queued).
func (s *Service) cancelWithoutAttempt(ctx context.Context, messageID int64, reason string) error {
	return s.finalize(ctx, messageID, "failed", SanitizeError(reason))
}

func (s *Service) updateSubject(ctx context.Context, m *messageRow, subject string) {
	if subject == "" || subject == m.Subject {
		return
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE mail_messages SET subject = ?, updated_at = ? WHERE id = ?`,
		subject, s.clock().UnixMilli(), m.ID); err == nil {
		m.Subject = subject
	}
}

func (s *Service) validDigestItems(ctx context.Context, msg *messageRow) ([]digestPayloadItem, error) {
	var items []digestPayloadItem
	if msg.Payload == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(msg.Payload), &items); err != nil {
		return nil, err
	}
	today := sites.Today(s.clock(), s.loc)
	out := make([]digestPayloadItem, 0, len(items))
	for _, it := range items {
		var name, expires, domain string
		var deleted sql.NullInt64
		err := s.db.R.QueryRowContext(ctx, `SELECT s.name, s.expires_on, s.deleted_at,
			coalesce((SELECT d.domain FROM site_domains d WHERE d.site_id = s.id ORDER BY d.is_primary DESC, d.domain LIMIT 1), '')
			FROM sites s WHERE s.id = ?`, it.SiteID).Scan(&name, &expires, &deleted, &domain)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if deleted.Valid || expires != it.ExpiresOn {
			continue
		}
		exp, err := sites.ParseDate(expires)
		if err != nil {
			continue
		}
		it.Site, it.Domain, it.DaysLeft = name, domain, today.DaysUntil(exp)
		out = append(out, it)
	}
	return out, nil
}

// renderForMessage renders the current subject and bodies for a message. Site data is read
// fresh so a renamed or moved site (or a digest whose sites changed) is reflected; deleted
// sites or a changed expiry date skip the message.
func (s *Service) renderForMessage(ctx context.Context, msg *messageRow, st Settings) (subject, text, html, skip string, err error) {
	publicLang, err := s.store.PublicPagesLanguage(ctx)
	if err != nil {
		return "", "", "", "", err
	}
	lang := ResolveLanguage(st.Language, publicLang, s.cats)
	if msg.Threshold == "digest" {
		items, err := s.validDigestItems(ctx, msg)
		if err != nil {
			return "", "", "", "", err
		}
		if len(items) == 0 {
			return "", "", "", "all sites in the digest were deleted or changed expiry", nil
		}
		data := DigestData{Count: len(items), PanelURL: s.panelBase}
		for _, it := range items {
			data.Sites = append(data.Sites, DigestItem{Site: it.Site, Domain: it.Domain, Expires: formatDateLocalized(lang, it.ExpiresOn),
				DaysLeft: it.DaysLeft, DaysAgo: max(0, -it.DaysLeft)})
		}
		subject, text, html, err = RenderTemplate(lang, tplRenewalDigest, data)
		return subject, text, html, "", err
	}
	if !msg.SiteID.Valid {
		return "", "", "", "reminder has no site", nil
	}
	if !msg.SiteExists || msg.SiteDeleted {
		return "", "", "", "site was deleted", nil
	}
	if msg.SiteExpires != msg.PeriodExpiresOn {
		return "", "", "", "site expiry date changed", nil
	}
	exp, err := sites.ParseDate(msg.PeriodExpiresOn)
	if err != nil {
		return "", "", "", "", err
	}
	days := sites.Today(s.clock(), s.loc).DaysUntil(exp)
	if isOwnerEventKey(msg.EventKey) {
		if !msg.OwnerNotice || !strings.EqualFold(strings.TrimSpace(msg.OwnerEmail), strings.TrimSpace(msg.Recipient)) {
			return "", "", "", "site owner notice is off or address changed", nil
		}
		contact, err := s.ownerContact(ctx)
		if err != nil {
			return "", "", "", "", err
		}
		data := OwnerRenewalData{
			Site: msg.SiteName, Domain: msg.SiteDomain, Expires: formatDateLocalized(lang, msg.PeriodExpiresOn),
			DaysLeft: days, DaysAgo: max(0, -days), Contact: contact,
		}
		name := OwnerTemplateName(msg.Threshold)
		if name == "" {
			return "", "", "", "unknown owner notice template", nil
		}
		if msg.Threshold != "expired" && days < 0 {
			name = tplOwnerExpired
			data.DaysLeft, data.DaysAgo = days, -days
		}
		subject, text, html, err = RenderTemplate(lang, name, data)
		return subject, text, html, "", err
	}
	data := RenewalData{
		Site: msg.SiteName, Domain: msg.SiteDomain, Expires: formatDateLocalized(lang, msg.PeriodExpiresOn),
		DaysLeft: days, DaysAgo: max(0, -days), PanelURL: s.panelBase,
	}
	name := TemplateName(msg.Threshold)
	if name == "" {
		return "", "", "", "unknown reminder template", nil
	}
	// A reminder whose delivery was delayed past the expiry date should say it expired, not
	// "tomorrow": use the expired wording when the date has already passed.
	if msg.Threshold != "expired" && days < 0 {
		name = tplRenewalExpired
		data.DaysLeft, data.DaysAgo = days, -days
	}
	subject, text, html, err = RenderTemplate(lang, name, data)
	return subject, text, html, "", err
}

// beginAttempt inserts an in-flight attempt row (outcome NULL) and marks the message as
// sending, inside one transaction. It returns zero when another attempt is already in
// flight or the attempt number already exists.
func (s *Service) beginAttempt(ctx context.Context, messageID int64, provider string, attemptNo int, fallbackOf sql.NullInt64, startedAt int64) (int64, error) {
	now := startedAt
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT state FROM mail_messages WHERE id = ?`, messageID).Scan(&state); err != nil {
			return err
		}
		if state == "sent" || state == "failed" || state == "uncertain" {
			return nil
		}
		var inFlight int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM mail_attempts WHERE message_id = ? AND outcome IS NULL`, messageID).Scan(&inFlight); err != nil {
			return err
		}
		if inFlight > 0 {
			return nil
		}
		var existing int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM mail_attempts WHERE message_id = ? AND attempt_no = ?`, messageID, attemptNo).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return nil
		}
		var fb any
		if fallbackOf.Valid {
			fb = fallbackOf.Int64
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO mail_attempts (message_id, provider, attempt_no, started_at, fallback_of_attempt_id)
			VALUES (?, ?, ?, ?, ?)`, messageID, provider, attemptNo, now, fb)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		_, err = tx.ExecContext(ctx, `UPDATE mail_messages SET state = 'sending', updated_at = ? WHERE id = ?`, now, messageID)
		return err
	})
	return id, err
}

// recordSyntheticAttempt stores a rejected (provider-fault) attempt without calling a
// provider, for example when the selected provider lost its configuration.
func (s *Service) recordSyntheticAttempt(ctx context.Context, msg *messageRow, provider string, attemptNo int, fallbackOf sql.NullInt64, reason string) (attemptRow, bool, error) {
	now := s.clock().UnixMilli()
	var id int64
	var ok bool
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT state FROM mail_messages WHERE id = ?`, msg.ID).Scan(&state); err != nil {
			return err
		}
		if state == "sent" || state == "failed" || state == "uncertain" {
			return nil
		}
		var existing int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM mail_attempts WHERE message_id = ? AND attempt_no = ?`, msg.ID, attemptNo).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return nil
		}
		var fb any
		if fallbackOf.Valid {
			fb = fallbackOf.Int64
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO mail_attempts
			(message_id, provider, attempt_no, started_at, finished_at, outcome, provider_fault, error_sanitized, fallback_of_attempt_id)
			VALUES (?, ?, ?, ?, ?, 'rejected', 1, ?, ?)`, msg.ID, provider, attemptNo, now, now, SanitizeError(reason), fb)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		ok = true
		return nil
	})
	if err != nil || !ok {
		return attemptRow{}, false, err
	}
	return attemptRow{ID: id, MessageID: msg.ID, Provider: provider, AttemptNo: attemptNo, StartedAt: now,
		FinishedAt: sql.NullInt64{Int64: now, Valid: true}, Outcome: sql.NullString{String: string(Rejected), Valid: true},
		ProviderFault: true, Error: SanitizeError(reason), FallbackOf: fallbackOf}, true, nil
}

// advance finalizes the message or schedules the next attempt after an outcome.
func (s *Service) advance(ctx context.Context, msg *messageRow, last attemptRow, attempts []attemptRow) error {
	if last.Outcome.String == string(Accepted) {
		return s.finalize(ctx, msg.ID, "sent", "")
	}
	st, err := s.store.Load(ctx)
	if err != nil {
		return err
	}
	act := decideNext(last, attempts, st, s.clock())
	if act.final != "" {
		return s.finalize(ctx, msg.ID, act.final, last.Error)
	}
	nextNo := last.AttemptNo + 1
	runAfter := s.clock().Add(act.delay)
	if _, err := s.enqueueAttempt(ctx, msg.ID, nextNo, runAfter); err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `UPDATE mail_messages SET state = 'queued', last_error = ?, updated_at = ?
		WHERE id = ? AND state NOT IN ('sent', 'failed', 'uncertain')`, last.Error, s.clock().UnixMilli(), msg.ID)
	return err
}

// finishInterrupted resolves an attempt row left in flight by a crash: its outcome is
// unknown, so the message becomes uncertain and is never resent.
func (s *Service) finishInterrupted(ctx context.Context, msg *messageRow, a attemptRow) error {
	now := s.clock().UnixMilli()
	reason := "outcome unknown: process stopped while sending"
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE mail_attempts SET finished_at = ?, outcome = 'timeout', error_sanitized = ?
			WHERE id = ? AND outcome IS NULL`, now, reason, a.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE mail_messages SET state = 'uncertain', last_error = ?, updated_at = ?
			WHERE id = ? AND state NOT IN ('sent', 'failed', 'uncertain')`, reason, now, msg.ID)
		return err
	})
}

// Deliver performs one attempt of a queued message. It is idempotent per attempt number.
func (s *Service) Deliver(ctx context.Context, messageID int64, attemptNo int) error {
	if attemptNo < 1 {
		attemptNo = 1
	}
	if _, loaded := s.active.LoadOrStore(messageID, struct{}{}); loaded {
		return nil // another delivery of this message is running in this process
	}
	defer s.active.Delete(messageID)
	bg := context.WithoutCancel(ctx)
	msg, err := s.loadMessage(ctx, messageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if msg.State == "sent" || msg.State == "failed" || msg.State == "uncertain" {
		return nil
	}
	attempts, err := s.loadAttempts(ctx, messageID)
	if err != nil {
		return err
	}
	var existing *attemptRow
	for i := range attempts {
		if attempts[i].AttemptNo == attemptNo {
			existing = &attempts[i]
			break
		}
	}
	if existing != nil {
		if !existing.Outcome.Valid {
			return s.finishInterrupted(bg, &msg, *existing)
		}
		return s.advance(bg, &msg, *existing, attempts)
	}
	if attemptNo > len(attempts)+1 {
		return nil
	}

	st, err := s.store.Load(ctx)
	if err != nil {
		return err
	}
	var providerName string
	var fallbackOf sql.NullInt64
	if len(attempts) == 0 {
		if attemptNo != 1 {
			return nil
		}
		if st.Primary == "" {
			return s.cancelWithoutAttempt(bg, msg.ID, "mail provider is not configured")
		}
		providerName = st.Primary
	} else {
		last := attempts[len(attempts)-1]
		if last.AttemptNo != attemptNo-1 {
			return nil
		}
		act := decideNext(last, attempts, st, s.clock())
		if act.final != "" {
			return s.finalize(bg, msg.ID, act.final, last.Error)
		}
		providerName, fallbackOf = act.provider, act.fallbackOf
	}

	subject, text, html, skip, renderErr := s.renderForMessage(ctx, &msg, st)
	if renderErr == nil && skip != "" {
		return s.cancelWithoutAttempt(bg, msg.ID, skip)
	}
	if renderErr != nil {
		s.logf(slog.LevelError, "mail template rendering failed", "message", msg.ID, "error", SanitizeError(renderErr.Error()))
		return s.cancelWithoutAttempt(bg, msg.ID, "template rendering failed")
	}
	s.updateSubject(bg, &msg, subject)

	provider, err := s.providerFor(ctx, st, providerName)
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			att, ok, rerr := s.recordSyntheticAttempt(bg, &msg, providerName, attemptNo, fallbackOf, "provider is not configured")
			if rerr != nil {
				return rerr
			}
			if !ok {
				return nil
			}
			attempts = append(attempts, att)
			return s.advance(bg, &msg, att, attempts)
		}
		return err
	}

	startMs := s.clock().UnixMilli()
	attemptID, err := s.beginAttempt(ctx, msg.ID, provider.Name(), attemptNo, fallbackOf, startMs)
	if err != nil {
		return err
	}
	if attemptID == 0 {
		return nil
	}

	key := MessageKey(msg.EventKey, msg.Recipient)
	from := s.senderFor(st, provider.Name())
	if isOwnerEventKey(msg.EventKey) {
		from = senderWithSiteName(from, msg.SiteName)
	}
	message := Message{
		Key: key, MessageID: s.messageID(key), From: from,
		To: msg.Recipient, Subject: subject, Text: text, HTML: html, Helo: s.panelHost,
	}
	priorUnknown := hasUnknownOutcome(attempts)
	sendCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	res, sendErr := provider.Send(sendCtx, message, key)
	cancel()
	if sendErr != nil {
		res = Result{Outcome: Transient, Error: sendErr.Error()}
	}
	if res.Outcome == "" {
		res.Outcome = Transient
	}
	conflictUncertain := false
	if res.Conflict {
		if priorUnknown {
			// The earlier attempt with this idempotency key may already have been accepted
			// and the payload changed since (days, site name, midnight). Neither resend nor
			// fail blindly: the message is uncertain.
			res.Outcome = Unknown
			res.Error = "idempotency key conflict after an uncertain attempt (the message may have been delivered)"
			conflictUncertain = true
		} else {
			res.Outcome = Transient // a concurrent request used the same key; retry later
		}
	}
	providerFault := res.Outcome == Rejected && res.ProviderFault
	errText := ""
	if res.Outcome != Accepted {
		errText = SanitizeError(res.Error, s.secretValues(bg, st)...)
	}
	finish := s.clock().UnixMilli()
	if _, err := s.db.W.ExecContext(bg, `UPDATE mail_attempts SET finished_at = ?, outcome = ?, provider_fault = ?,
		provider_message_id = ?, error_sanitized = ? WHERE id = ?`,
		finish, string(res.Outcome), boolInt(providerFault), res.ProviderMessageID, errText, attemptID); err != nil {
		return err
	}
	att := attemptRow{
		ID: attemptID, MessageID: msg.ID, Provider: provider.Name(), AttemptNo: attemptNo, StartedAt: startMs,
		FinishedAt: sql.NullInt64{Int64: finish, Valid: true}, Outcome: sql.NullString{String: string(res.Outcome), Valid: true},
		ProviderFault: providerFault, ProviderMessageID: res.ProviderMessageID, Error: errText, FallbackOf: fallbackOf,
	}
	attempts = append(attempts, att)
	if conflictUncertain {
		return s.finalize(bg, msg.ID, "uncertain", errText)
	}
	return s.advance(bg, &msg, att, attempts)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// RunDeliver is the jobs handler for mail.deliver.
func (s *Service) RunDeliver(ctx context.Context, payload json.RawMessage) error {
	var p deliverPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf("mail.deliver payload: %w", err)
	}
	return s.Deliver(ctx, p.MessageID, p.AttemptNo)
}

// RecoverPending brings the mail queue back in line with the messages table. It runs at
// startup (and with each reminder run): attempts left in flight by a crash or by a restored
// job queue become uncertain and are never resent; messages that still need work get their
// next delivery job again. Queued messages that already have a scheduled job are left alone
// (the job key is unique).
func (s *Service) RecoverPending(ctx context.Context) (int, error) {
	// 1. Attempts with no outcome that are not being sent by this process right now.
	rows, err := s.db.R.QueryContext(ctx, `SELECT a.message_id FROM mail_attempts a
		JOIN mail_messages m ON m.id = a.message_id
		WHERE a.outcome IS NULL AND m.state IN ('queued', 'sending')`)
	if err != nil {
		return 0, err
	}
	var inFlight []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		inFlight = append(inFlight, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	changed := 0
	for _, id := range inFlight {
		if _, active := s.active.Load(id); active {
			continue
		}
		msg, err := s.loadMessage(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return changed, err
		}
		attempts, err := s.loadAttempts(ctx, id)
		if err != nil {
			return changed, err
		}
		for _, a := range attempts {
			if !a.Outcome.Valid {
				if err := s.finishInterrupted(ctx, &msg, a); err != nil {
					return changed, err
				}
				changed++
				break
			}
		}
	}

	// 2. Messages that still need a job or a final state. Each state is read in id order
	// from its own index range; the small merged list is sorted in Go, avoiding a temp sort.
	var pending []int64
	for _, state := range []string{"queued", "sending"} {
		rows, err = s.db.R.QueryContext(ctx, `SELECT id FROM mail_messages WHERE state = ? ORDER BY id`, state)
		if err != nil {
			return changed, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return changed, err
			}
			pending = append(pending, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return changed, err
		}
		rows.Close()
	}
	slices.Sort(pending)
	for _, id := range pending {
		if _, active := s.active.Load(id); active {
			continue
		}
		did, err := s.recoverMessage(ctx, id)
		if err != nil {
			return changed, err
		}
		if did {
			changed++
		}
	}
	return changed, nil
}

func (s *Service) recoverMessage(ctx context.Context, messageID int64) (bool, error) {
	msg, err := s.loadMessage(ctx, messageID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if msg.State == "sent" || msg.State == "failed" || msg.State == "uncertain" {
		return false, nil
	}
	attempts, err := s.loadAttempts(ctx, messageID)
	if err != nil {
		return false, err
	}
	for _, a := range attempts {
		if !a.Outcome.Valid {
			return false, nil // an in-flight attempt is handled by the caller or is active
		}
	}
	st, err := s.store.Load(ctx)
	if err != nil {
		return false, err
	}
	if len(attempts) == 0 {
		if st.Primary == "" || !st.IsConfigured(st.Primary) {
			if msg.State == "sending" {
				return true, s.cancelWithoutAttempt(ctx, msg.ID, "mail provider is not configured")
			}
			return false, nil
		}
		ok, err := s.enqueueAttempt(ctx, msg.ID, 1, time.Time{})
		if err != nil {
			return false, err
		}
		if msg.State == "sending" {
			if _, err := s.db.W.ExecContext(ctx, `UPDATE mail_messages SET state = 'queued', updated_at = ? WHERE id = ? AND state = 'sending'`,
				s.clock().UnixMilli(), msg.ID); err != nil {
				return false, err
			}
		}
		return ok, nil
	}
	last := attempts[len(attempts)-1]
	act := decideNext(last, attempts, st, s.clock())
	if act.final != "" {
		if err := s.finalize(ctx, msg.ID, act.final, last.Error); err != nil {
			return false, err
		}
		return true, nil
	}
	nextNo := last.AttemptNo + 1
	var due time.Time
	if act.delay > 0 {
		finished := last.StartedAt
		if last.FinishedAt.Valid && last.FinishedAt.Int64 > 0 {
			finished = last.FinishedAt.Int64
		}
		at := time.UnixMilli(finished).Add(act.delay)
		if at.After(s.clock()) {
			due = at
		}
	}
	ok, err := s.enqueueAttempt(ctx, msg.ID, nextNo, due)
	if err != nil {
		return false, err
	}
	if msg.State == "sending" {
		if _, err := s.db.W.ExecContext(ctx, `UPDATE mail_messages SET state = 'queued', last_error = ?, updated_at = ?
			WHERE id = ? AND state = 'sending'`, last.Error, s.clock().UnixMilli(), msg.ID); err != nil {
			return false, err
		}
		ok = true
	}
	return ok, nil
}

// RunReminders is the jobs handler for mail.reminders. It also repairs the queue left by a
// crash or by a restored database whose jobs table was cleared (P7 recovery).
func (s *Service) RunReminders(ctx context.Context, _ json.RawMessage) error {
	recovered, err := s.RecoverPending(ctx)
	if err != nil {
		return err
	}
	res, err := s.PlanReminders(ctx)
	if err != nil {
		return err
	}
	if recovered > 0 || res.Events+res.Skipped+res.Digested+res.Digests+res.Messages > 0 {
		s.logf(slog.LevelInfo, "renewal reminders planned", "recovered", recovered, "events", res.Events,
			"skipped", res.Skipped, "digested", res.Digested, "digests", res.Digests, "messages", res.Messages)
	}
	return nil
}

// RunRetention is the jobs handler for mail.retention.
func (s *Service) RunRetention(ctx context.Context, _ json.RawMessage) error {
	st, err := s.store.Load(ctx)
	if err != nil {
		return err
	}
	n, err := s.Prune(ctx, st.RetentionDays)
	if err == nil && n > 0 {
		s.logf(slog.LevelInfo, "mail log retention pruned events", "events", n, "retention_days", st.RetentionDays)
	}
	return err
}

// senderWithSiteName keeps the panel's sender address and shows the site name instead of any
// configured panel display name, for messages sent to the owner of a site.
func senderWithSiteName(from, site string) string {
	site = strings.TrimSpace(site)
	if site == "" {
		return from
	}
	a, err := netmail.ParseAddress(from)
	if err != nil || a.Address == "" {
		return from
	}
	return (&netmail.Address{Name: site, Address: a.Address}).String()
}
