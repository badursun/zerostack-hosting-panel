package forms

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

const (
	batchMaxMessages = 20
	batchMaxBytes    = 100 << 10
	reservedPercent  = 20
	// The last part of the day's form mails is kept for quiet sites: once busy sites (busySiteMails
	// mails today) reach the day's form share minus quietSharePercent of it, only sites below
	// busySiteMails still send. A few sites flooded with messages cannot silence the others.
	quietSharePercent = 20
	busySiteMails     = 2
)

// Almost two days. The steps stay short enough that a message does not wait much longer once a service that
// was down for hours works again.
var retryDelays = []time.Duration{
	time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 4 * time.Hour, 4 * time.Hour, 4 * time.Hour,
	8 * time.Hour, 8 * time.Hour, 12 * time.Hour,
}

type siteMailBucket struct {
	tokens float64
	last   time.Time
}

// wakeDelivery wakes the delivery loop when new messages exist (best effort).
func (s *Service) wakeDelivery() {
	if s.deliverWake == nil {
		return
	}
	select {
	case s.deliverWake <- struct{}{}:
	default:
	}
}

// Run is the forms delivery loop. It runs in the control process and checks the trial gate
// on every pass: while an update is on trial nothing is sent and messages wait.
func (s *Service) Run(ctx context.Context) {
	if s.store == nil {
		return
	}
	if _, err := s.RecoverSending(ctx); err != nil && ctx.Err() == nil {
		s.log.Error("could not recover interrupted form deliveries", "error", err)
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if _, err := s.DeliverDue(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("forms delivery pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.deliverWake:
		}
	}
}

// RecoverSending resolves rows left in sending by a crash: their outcome is unknown, so they
// are marked failed and never repeated automatically.
func (s *Service) RecoverSending(ctx context.Context) (int64, error) {
	if s.store == nil {
		return 0, nil
	}
	res, err := s.store.W.ExecContext(ctx, `UPDATE form_messages
		SET state = 'failed', next_at = 0, last_error = 'outcome unknown: process stopped while sending'
		WHERE state = 'sending'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Recipients returns the valid recipients for a site: the extra addresses when set, else
// the owner's address. Settings are the only source of recipients.
func (s *Service) Recipients(site SiteInfo) []string {
	var raw []string
	if len(site.Settings.Recipients) > 0 {
		raw = site.Settings.Recipients
	} else if strings.TrimSpace(site.OwnerEmail) != "" {
		raw = []string{strings.TrimSpace(site.OwnerEmail)}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if !validEmail(r) || seen[strings.ToLower(r)] {
			continue
		}
		seen[strings.ToLower(r)] = true
		out = append(out, r)
	}
	return out
}

func (s *Service) takeSiteMailToken(site string, mailsPerHour int, now time.Time) bool {
	if mailsPerHour < 1 {
		mailsPerHour = DefaultMailsPerHour
	}
	s.siteMailMu.Lock()
	defer s.siteMailMu.Unlock()
	burst := float64(min(3, mailsPerHour))
	b := s.siteMailState[site]
	if b == nil {
		b = &siteMailBucket{tokens: burst, last: now}
		s.siteMailState[site] = b
	}
	if b.tokens > burst {
		b.tokens = burst
	}
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = min(burst, b.tokens+elapsed*float64(mailsPerHour)/3600)
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	return false
}

func (s *Service) formMailCounts(ctx context.Context, now time.Time) (hour, day int, err error) {
	hourStart := now.Add(-time.Hour).UnixMilli()
	dayStartMs := dayStart(now, s.loc).UnixMilli()
	if err := s.store.R.QueryRowContext(ctx, `SELECT count(*) FROM form_mail_log WHERE sent_at >= ?`, hourStart).Scan(&hour); err != nil {
		return 0, 0, err
	}
	if err := s.store.R.QueryRowContext(ctx, `SELECT count(*) FROM form_mail_log WHERE sent_at >= ?`, dayStartMs).Scan(&day); err != nil {
		return 0, 0, err
	}
	return hour, day, nil
}

// reminderMailCounts counts accepted reminder/notice mails in the panel database for the
// same windows, so form mails leave the reserved share for them.
func (s *Service) reminderMailCounts(ctx context.Context, now time.Time) (hour, day int) {
	hourStart := now.Add(-time.Hour).UnixMilli()
	dayStartMs := dayStart(now, s.loc).UnixMilli()
	q := `SELECT count(*) FROM mail_attempts WHERE outcome = 'accepted' AND coalesce(finished_at, started_at) >= ?`
	if err := s.main.R.QueryRowContext(ctx, q, hourStart).Scan(&hour); err != nil {
		s.log.Warn("could not count reminder mails", "error", err)
		return 0, 0
	}
	if err := s.main.R.QueryRowContext(ctx, q, dayStartMs).Scan(&day); err != nil {
		s.log.Warn("could not count reminder mails", "error", err)
		return hour, 0
	}
	return hour, day
}

// siteMailAllowed keeps the quiet sites' part of the day: a site that already sent busySiteMails
// form mails today stops once the form mails of the day reach their share minus that part.
func siteMailAllowed(st mail.Settings, formDay, siteDay int) bool {
	capDay := st.FormMailsPerDay - st.FormMailsPerDay*reservedPercent/100
	return siteDay < busySiteMails || formDay < capDay-capDay*quietSharePercent/100
}

func (s *Service) siteMailsToday(ctx context.Context, site string, now time.Time) (int, error) {
	var n int
	err := s.store.R.QueryRowContext(ctx, `SELECT count(*) FROM form_mail_log WHERE sent_at >= ? AND site_id = ?`,
		dayStart(now, s.loc).UnixMilli(), site).Scan(&n)
	return n, err
}

func formMailAllowed(st mail.Settings, formHour, formDay, remHour, remDay int) bool {
	// Rounded down: with a limit of one mail that one is still for a message.
	capHour := st.FormMailsPerHour - st.FormMailsPerHour*reservedPercent/100
	capDay := st.FormMailsPerDay - st.FormMailsPerDay*reservedPercent/100
	return formHour < capHour && remHour+formHour < st.FormMailsPerHour &&
		formDay < capDay && remDay+formDay < st.FormMailsPerDay
}

// Stop waits for a mail that is on its way and sends nothing after it.
func (s *Service) Stop() {
	s.deliverMu.Lock()
	s.stopped = true
	s.deliverMu.Unlock()
}

// batchKey names one mail. The same messages with the same text always get the same name, so a service
// that knows it does not send it twice; anything else is another mail.
func batchKey(site string, batch []Message, recipients []string, subject, text string) string {
	h := sha256.New()
	for _, m := range batch {
		fmt.Fprintf(h, "%d,", m.ID)
	}
	fmt.Fprintf(h, "\x00%s\x00%s\x00%s", strings.Join(recipients, ","), subject, text)
	return "forms." + site + "." + hex.EncodeToString(h.Sum(nil)[:16])
}

// DeliverDue sends due waiting messages, batching them per site into one mail (up to 20
// messages or 100 KB). It returns how many messages were marked sent.
func (s *Service) DeliverDue(ctx context.Context) (int, error) {
	if s.store == nil || s.mailer == nil {
		return 0, nil
	}
	if s.onTrial != nil && s.onTrial() {
		return 0, nil
	}
	s.deliverMu.Lock()
	defer s.deliverMu.Unlock()
	if s.stopped {
		return 0, nil
	}
	now := s.now()
	// The due index walks waiting messages in next_at order; group by site in Go instead of
	// asking SQLite for a temp GROUP BY/ORDER BY B-tree over all due rows.
	rows, err := s.store.R.QueryContext(ctx, `SELECT site_id, received_at FROM form_messages
		WHERE state = 'waiting' AND next_at <= ?`, now.UnixMilli())
	if err != nil {
		return 0, err
	}
	firstDue := map[string]int64{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return 0, err
		}
		if cur, ok := firstDue[id]; !ok || at < cur {
			firstDue[id] = at
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(firstDue) == 0 {
		return 0, nil
	}
	siteIDs := make([]string, 0, len(firstDue))
	for id := range firstDue {
		siteIDs = append(siteIDs, id)
	}
	slices.SortFunc(siteIDs, func(a, b string) int {
		if firstDue[a] != firstDue[b] {
			if firstDue[a] < firstDue[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	st, err := s.mailer.LoadSettings(ctx)
	if err != nil {
		return 0, err
	}
	if st.Primary == "" || !st.IsConfigured(st.Primary) {
		return 0, nil
	}
	formHour, formDay, err := s.formMailCounts(ctx, now)
	if err != nil {
		return 0, err
	}
	remHour, remDay := s.reminderMailCounts(ctx, now)
	sentMessages := 0

siteLoop:
	for _, siteID := range siteIDs {
		if ctx.Err() != nil {
			return sentMessages, ctx.Err()
		}
		for {
			if !formMailAllowed(st, formHour, formDay, remHour, remDay) {
				return sentMessages, nil
			}
			site, err := s.SiteByID(ctx, siteID)
			if err != nil || !site.FormsEnabled || site.State != manifest.StateActive {
				break
			}
			siteDay, err := s.siteMailsToday(ctx, siteID, s.now())
			if err != nil {
				return sentMessages, err
			}
			if !siteMailAllowed(st, formDay, siteDay) {
				break
			}
			recipients := s.Recipients(site)
			if len(recipients) == 0 {
				break
			}
			batch, err := s.dueBatch(ctx, siteID, s.now().UnixMilli())
			if err != nil {
				return sentMessages, err
			}
			if len(batch) == 0 {
				break
			}
			if !s.takeSiteMailToken(siteID, site.Settings.MailsPerHour, s.now()) {
				break
			}
			// From here to the stored result nothing may be cut off: a mail that was accepted would look lost.
			ctx := context.WithoutCancel(ctx)
			if err := s.markSending(ctx, batch); err != nil {
				return sentMessages, err
			}
			for i := range batch {
				batch[i].Attempts++
			}
			lang := mail.ResolveLanguage(st.Language, s.publicLang(), s.cats)
			subject, text, htmlBody, err := s.composeFormMail(ctx, lang, site, batch)
			if err != nil {
				// Composing is local and cannot be fixed by retrying the provider; mark
				// failed without logging any content.
				if uerr := s.updateBatch(ctx, site, batch, "failed", 0, "cannot compose message", false); uerr != nil {
					return sentMessages, uerr
				}
				break
			}
			msg := mail.Message{
				Key: batchKey(site.ID, batch, recipients, subject, text), FromName: site.Name, To: recipients[0], ToAll: recipients,
				Subject: subject, Text: text, HTML: htmlBody,
			}
			res, sendErr := s.mailer.SendNow(ctx, msg)
			nowAfter := s.now()
			if sendErr != nil {
				res = mail.SendNowResult{Outcome: mail.Transient, Error: sendErr.Error()}
			}
			if res.Provider != "" {
				if _, lerr := s.store.W.ExecContext(ctx, `INSERT INTO form_mail_log (site_id, sent_at, recipients) VALUES (?, ?, ?)`,
					siteID, nowAfter.UnixMilli(), len(recipients)); lerr != nil {
					s.log.Warn("could not log form mail", "site", siteID, "error", lerr)
				}
				formHour++
				formDay++
			}
			switch res.Outcome {
			case mail.Accepted:
				if err := s.updateBatch(ctx, site, batch, "sent", nowAfter.UnixMilli(), res.Error, site.Settings.RetentionDays == 0); err != nil {
					return sentMessages, err
				}
				sentMessages += len(batch)
			case mail.Unknown:
				// Unknown outcome is never repeated by itself.
				errText := "outcome unknown"
				if res.Error != "" {
					errText = "outcome unknown: " + res.Error
				}
				if err := s.updateBatch(ctx, site, batch, "failed", 0, errText, false); err != nil {
					return sentMessages, err
				}
				continue siteLoop
			default:
				errText := res.Error
				if errText == "" {
					errText = "delivery failed"
				}
				// A combined mail rejected as a whole for its content must not hold back the
				// other messages in it: retry each message on its own. A provider or account
				// fault says nothing about the messages, so the group stays together.
				if len(batch) > 1 && res.Outcome == mail.Rejected && !res.ProviderFault {
					if err := s.splitBatch(ctx, batch, nowAfter, errText); err != nil {
						return sentMessages, err
					}
					continue siteLoop
				}
				// Schedule the next attempt per message using the newest attempt count.
				if err := s.retryBatch(ctx, site, batch, nowAfter, errText); err != nil {
					return sentMessages, err
				}
				continue siteLoop
			}
		}
	}
	return sentMessages, nil
}

func (s *Service) publicLang() string {
	if m, err := s.loadManifest(); err == nil {
		return m.PublicLang
	}
	return i18n.Source
}

// dueBatch returns the messages of the next mail. Messages that failed together are tried again together
// and without newer ones, so that the mail is the same one.
func (s *Service) dueBatch(ctx context.Context, siteID string, nowMs int64) ([]Message, error) {
	// next_at has no index prefix matching received_at order; use the site/state/received_at
	// index so the oldest due messages come out without a temporary sort.
	rows, err := s.store.R.QueryContext(ctx, `SELECT id, site_id, received_at, state, reason, page, fields_enc, size, ip_hash, attempts, next_at, sent_at, last_error, text_hash
		FROM form_messages INDEXED BY form_messages_site_state_received
		WHERE site_id = ? AND state = 'waiting' AND next_at <= ?
		ORDER BY received_at, id LIMIT 200`, siteID, nowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	totalSize := int64(0)
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SiteID, &m.ReceivedAt, &m.State, &m.Reason, &m.Page, &m.FieldsEnc, &m.Size,
			&m.IPHash, &m.Attempts, &m.NextAt, &m.SentAt, &m.LastError, &m.TextHash); err != nil {
			return nil, err
		}
		if len(out) > 0 && (m.Attempts != out[0].Attempts || (m.Attempts > 0 && m.NextAt != out[0].NextAt)) {
			continue
		}
		if len(out) >= batchMaxMessages {
			break
		}
		if len(out) > 0 && totalSize+m.Size > batchMaxBytes {
			break
		}
		out = append(out, m)
		totalSize += m.Size
	}
	return out, rows.Err()
}

func (s *Service) markSending(ctx context.Context, batch []Message) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		for _, m := range batch {
			res, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'sending', attempts = attempts + 1, next_at = 0
				WHERE id = ? AND state = 'waiting'`, m.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return fmt.Errorf("forms: message %d is no longer waiting", m.ID)
			}
		}
		return nil
	})
}

func (s *Service) updateBatch(ctx context.Context, site SiteInfo, batch []Message, state string, sentAt int64, lastErr string, wipe bool) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		for _, m := range batch {
			switch state {
			case "sent":
				if wipe {
					_, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'sent', sent_at = ?, next_at = 0,
						last_error = ?, fields_enc = x'', size = 0, text_hash = '' WHERE id = ? AND state = 'sending'`,
						sentAt, lastErr, m.ID)
					if err != nil {
						return err
					}
				} else {
					if _, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'sent', sent_at = ?, next_at = 0,
						last_error = ? WHERE id = ? AND state = 'sending'`, sentAt, lastErr, m.ID); err != nil {
						return err
					}
				}
			case "failed":
				if _, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'failed', next_at = 0,
					last_error = ? WHERE id = ? AND state = 'sending'`, lastErr, m.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// splitBatch puts the messages of a rejected combined mail back in the queue as separate
// groups: each gets its own next_at (so dueBatch takes one at a time) and a fresh attempt
// budget, because the combined mail's rejection says nothing about each message alone.
func (s *Service) splitBatch(ctx context.Context, batch []Message, now time.Time, lastErr string) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		for i, m := range batch {
			attempts := m.Attempts
			if attempts < 1 || attempts > len(retryDelays) {
				attempts = 1
			}
			nextAt := now.Add(retryDelays[attempts-1]).UnixMilli() + int64(i)
			if _, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'waiting', attempts = ?, next_at = ?, last_error = ?
				WHERE id = ? AND state = 'sending'`, attempts, nextAt, lastErr, m.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) retryBatch(ctx context.Context, site SiteInfo, batch []Message, now time.Time, lastErr string) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		for _, m := range batch {
			if m.Attempts <= len(retryDelays) {
				delay := retryDelays[m.Attempts-1]
				nextAt := now.Add(delay).UnixMilli()
				if _, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'waiting', next_at = ?, last_error = ?
					WHERE id = ? AND state = 'sending'`, nextAt, lastErr, m.ID); err != nil {
					return err
				}
			} else {
				if _, err := tx.ExecContext(ctx, `UPDATE form_messages SET state = 'failed', next_at = 0, last_error = ?
					WHERE id = ? AND state = 'sending'`, lastErr, m.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Service) composeFormMail(ctx context.Context, lang string, site SiteInfo, batch []Message) (subject, text, htmlBody string, err error) {
	subject = site.Settings.Subject
	// The stored default is English. When the owner has not written a subject of their own,
	// the subject follows the language of the e-mail; a subject they wrote stays as it is.
	if subject == "" || subject == DefaultSubject {
		subject = s.cats.T(lang, "forms.mail.subject")
	}
	subject = strings.ReplaceAll(subject, "{site}", site.Name)
	data := mail.FormData{Subject: subject, Site: site.Name, Messages: make([]mail.FormMessage, 0, len(batch))}
	for i, m := range batch {
		fields, ferr := s.Fields(m)
		if ferr != nil {
			return "", "", "", ferr
		}
		msg := mail.FormMessage{Page: m.Page, Received: formatFormReceived(lang, time.UnixMilli(m.ReceivedAt).In(s.loc))}
		if len(batch) > 1 {
			msg.Title = strings.NewReplacer(
				"{index}", fmt.Sprintf("%d", i+1),
				"{count}", fmt.Sprintf("%d", len(batch)),
			).Replace(s.cats.T(lang, "forms.mail.messageOf"))
		}
		for _, f := range fields {
			value := f.Value
			if strings.TrimSpace(value) == "" {
				value = ""
			}
			msg.Fields = append(msg.Fields, mail.FormField{Name: f.Name, Value: value})
		}
		data.Messages = append(data.Messages, msg)
	}
	subject, text, htmlBody, err = mail.RenderTemplate(lang, mail.TemplateForm, data)
	if err != nil {
		return "", "", "", err
	}
	return subject, text, htmlBody, nil
}

// formatFormReceived shows a message time in the business time zone, with the month name of
// the language the mail is written in.
func formatFormReceived(lang string, t time.Time) string {
	return i18n.FormatDate(lang, t.Year(), int(t.Month()), t.Day()) + " " + t.Format("15:04")
}
