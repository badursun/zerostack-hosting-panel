package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// PlanResult summarizes one scheduler run.
type PlanResult struct {
	Events   int // active reminder events created
	Skipped  int // missed thresholds marked skipped
	Digested int // per-site events folded into a digest
	Digests  int // digest events created
	Messages int // queued messages
	Enqueued int // delivery jobs enqueued
}

type digestPayloadItem struct {
	SiteID    string `json:"site_id"`
	Site      string `json:"site"`
	Domain    string `json:"domain"`
	ExpiresOn string `json:"expires_on"`
	DaysLeft  int    `json:"days_left"`
}

// EventKey returns the idempotency key of an admin renewal event.
func EventKey(siteID, expiresOn, threshold string) string {
	return fmt.Sprintf("renewal:%s:%s:%s", siteID, expiresOn, threshold)
}

const ownerEventPrefix = "owner-renewal:"

// ownerExpiredDays is how long after the end an owner is still told. Whoever switches the notice on
// for a site that ended long ago does not want to surprise its owner with it.
const ownerExpiredDays = 7

// OwnerEventKey returns the idempotency key of the notice sent to the site owner.
func OwnerEventKey(siteID, expiresOn, threshold string) string {
	return fmt.Sprintf("%s%s:%s:%s", ownerEventPrefix, siteID, expiresOn, threshold)
}

func isOwnerEventKey(key string) bool { return strings.HasPrefix(key, ownerEventPrefix) }

// PlanReminders creates due renewal events and messages for the current business day. It is
// idempotent per (site, expiry date, threshold): running it twice never sends two mails.
func (s *Service) PlanReminders(ctx context.Context) (PlanResult, error) {
	var result PlanResult
	st, err := s.store.Load(ctx)
	if err != nil {
		return result, err
	}
	// Mail must be configured for either kind of notice. Admin reminders also need at least one
	// admin recipient; owner notices go to each site's own owner address.
	mailReady := st.Primary != "" && st.IsConfigured(st.Primary)
	adminReady := len(st.Recipients) > 0
	if !mailReady {
		return result, nil
	}
	publicLang, err := s.store.PublicPagesLanguage(ctx)
	if err != nil {
		return result, err
	}
	lang := ResolveLanguage(st.Language, publicLang, s.cats)
	ownerContact, err := s.ownerContact(ctx)
	if err != nil {
		return result, err
	}
	now := s.clock()
	today := sites.Today(now, s.loc)
	nowMs := now.UnixMilli()
	panelURL := s.panelBase

	type siteRow struct {
		ID, Name, Expires, Domain string
		OwnerEmail                string
		OwnerNotice               bool
	}
	type candidate struct {
		site       siteRow
		days       int
		threshold  string
		key        string
		subject    string
		owner      bool
		ownerEmail string
	}

	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT s.id, s.name, s.expires_on, s.owner_email, s.owner_notice,
			coalesce((SELECT d.domain FROM site_domains d WHERE d.site_id = s.id ORDER BY d.is_primary DESC, d.domain LIMIT 1), '')
			FROM sites s WHERE s.deleted_at IS NULL ORDER BY s.created_at, s.id`)
		if err != nil {
			return err
		}
		var siteList []siteRow
		for rows.Next() {
			var sr siteRow
			var ownerNotice int
			if err := rows.Scan(&sr.ID, &sr.Name, &sr.Expires, &sr.OwnerEmail, &ownerNotice, &sr.Domain); err != nil {
				rows.Close()
				return err
			}
			sr.OwnerNotice = ownerNotice != 0
			siteList = append(siteList, sr)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		insertEvent := func(siteID any, expires, threshold, key, state, payload string) (int64, bool, error) {
			r, err := tx.ExecContext(ctx, `INSERT INTO notification_events
				(site_id, period_expires_on, threshold, key, state, payload, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(key) DO NOTHING`,
				siteID, expires, threshold, key, state, payload, nowMs)
			if err != nil {
				return 0, false, err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				return 0, false, nil
			}
			id, _ := r.LastInsertId()
			return id, true, nil
		}
		createMessagesFor := func(eventID int64, subject string, recipients []string) error {
			for _, recipient := range recipients {
				r, err := tx.ExecContext(ctx, `INSERT INTO mail_messages
					(event_id, recipient, subject, state, created_at, updated_at)
					VALUES (?, ?, ?, 'queued', ?, ?) ON CONFLICT(event_id, recipient) DO NOTHING`,
					eventID, recipient, subject, nowMs, nowMs)
				if err != nil {
					return err
				}
				if n, _ := r.RowsAffected(); n > 0 {
					result.Messages++
				}
			}
			return nil
		}
		createMessages := func(eventID int64, subject string) error {
			return createMessagesFor(eventID, subject, st.Recipients)
		}
		type threshold struct {
			label string
			days  int
		}
		thresholds := []threshold{{"1", 1}, {"7", 7}, {"30", 30}}

		var active []candidate
		var ownerActive []candidate
		for _, sr := range siteList {
			exp, err := sites.ParseDate(sr.Expires)
			if err != nil {
				continue
			}
			days := today.DaysUntil(exp)
			existing := map[string]bool{}
			krows, err := tx.QueryContext(ctx, `SELECT key FROM notification_events WHERE site_id = ?`, sr.ID)
			if err != nil {
				return err
			}
			for krows.Next() {
				var k string
				if err := krows.Scan(&k); err != nil {
					krows.Close()
					return err
				}
				existing[k] = true
			}
			if err := krows.Err(); err != nil {
				krows.Close()
				return err
			}
			krows.Close()

			// Admin reminders keep their exact behaviour: skipped, digested and per-site keys.
			if adminReady {
				if days < 0 {
					// The site expired: one expired notice; thresholds that were missed while the
					// scheduler was not running are recorded as skipped instead of sent late.
					for _, th := range []string{"30", "7", "1"} {
						k := EventKey(sr.ID, sr.Expires, th)
						if existing[k] {
							continue
						}
						if _, inserted, err := insertEvent(sr.ID, sr.Expires, th, k, "skipped", ""); err != nil {
							return err
						} else if inserted {
							result.Skipped++
						}
					}
					k := EventKey(sr.ID, sr.Expires, "expired")
					if !existing[k] {
						data := RenewalData{Site: sr.Name, Domain: sr.Domain, Expires: formatDateLocalized(lang, sr.Expires),
							DaysAgo: -days, PanelURL: panelURL}
						subject, _, _, err := RenderTemplate(lang, tplRenewalExpired, data)
						if err != nil {
							return err
						}
						active = append(active, candidate{site: sr, days: days, threshold: "expired", key: k, subject: subject})
					}
				} else {
					// Catch-up: only the most urgent missing threshold is sent; longer missed
					// thresholds are recorded as skipped.
					var missing []threshold
					for _, p := range thresholds {
						if days <= p.days && !existing[EventKey(sr.ID, sr.Expires, p.label)] {
							missing = append(missing, p)
						}
					}
					if len(missing) > 0 {
						chosen := missing[0]
						for _, skip := range missing[1:] {
							k := EventKey(sr.ID, sr.Expires, skip.label)
							if _, inserted, err := insertEvent(sr.ID, sr.Expires, skip.label, k, "skipped", ""); err != nil {
								return err
							} else if inserted {
								result.Skipped++
							}
						}
						data := RenewalData{Site: sr.Name, Domain: sr.Domain, Expires: formatDateLocalized(lang, sr.Expires),
							DaysLeft: days, PanelURL: panelURL}
						subject, _, _, err := RenderTemplate(lang, TemplateName(chosen.label), data)
						if err != nil {
							return err
						}
						active = append(active, candidate{site: sr, days: days, threshold: chosen.label,
							key: EventKey(sr.ID, sr.Expires, chosen.label), subject: subject})
					}
				}
			}

			// Owner notice: a separate event per site, so it never joins the admin digest and
			// the same threshold for the same expiry date can never be sent twice.
			ownerEmail := strings.TrimSpace(sr.OwnerEmail)
			if !sr.OwnerNotice || ownerEmail == "" {
				continue
			}
			ownerData := OwnerRenewalData{Site: sr.Name, Domain: sr.Domain, Expires: formatDateLocalized(lang, sr.Expires), Contact: ownerContact}
			if days < 0 {
				k := OwnerEventKey(sr.ID, sr.Expires, "expired")
				if existing[k] || -days > ownerExpiredDays {
					continue
				}
				ownerData.DaysAgo = -days
				subject, _, _, err := RenderTemplate(lang, tplOwnerExpired, ownerData)
				if err != nil {
					return err
				}
				ownerActive = append(ownerActive, candidate{site: sr, days: days, threshold: "expired", key: k,
					subject: subject, owner: true, ownerEmail: ownerEmail})
				continue
			}
			var missing []threshold
			for _, p := range thresholds {
				if days <= p.days && !existing[OwnerEventKey(sr.ID, sr.Expires, p.label)] {
					missing = append(missing, p)
				}
			}
			if len(missing) == 0 {
				continue
			}
			chosen := missing[0]
			for _, skip := range missing[1:] {
				k := OwnerEventKey(sr.ID, sr.Expires, skip.label)
				if _, inserted, err := insertEvent(sr.ID, sr.Expires, skip.label, k, "skipped", ""); err != nil {
					return err
				} else if inserted {
					result.Skipped++
				}
			}
			ownerData.DaysLeft = days
			subject, _, _, err := RenderTemplate(lang, OwnerTemplateName(chosen.label), ownerData)
			if err != nil {
				return err
			}
			ownerActive = append(ownerActive, candidate{site: sr, days: days, threshold: chosen.label,
				key: OwnerEventKey(sr.ID, sr.Expires, chosen.label), subject: subject, owner: true, ownerEmail: ownerEmail})
		}
		if len(active) == 0 && len(ownerActive) == 0 {
			return nil
		}

		// Daily digest when at least three sites hit a threshold in the same run. Only admin
		// reminders take part; an owner notice is always its own message.
		siteCount := map[string]bool{}
		for _, c := range active {
			siteCount[c.site.ID] = true
		}
		digestKey := "digest:" + today.String()
		useDigest := len(active) > 0 && st.DigestEnabled && len(siteCount) >= 3
		if useDigest {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM notification_events WHERE key = ?`, digestKey).Scan(&exists); err != nil {
				return err
			}
			if exists > 0 {
				useDigest = false
			}
		}
		if useDigest {
			items := make([]digestPayloadItem, 0, len(active))
			var digestData DigestData
			for _, c := range active {
				items = append(items, digestPayloadItem{SiteID: c.site.ID, Site: c.site.Name, Domain: c.site.Domain, ExpiresOn: c.site.Expires, DaysLeft: c.days})
				digestData.Sites = append(digestData.Sites, DigestItem{Site: c.site.Name, Domain: c.site.Domain,
					Expires: formatDateLocalized(lang, c.site.Expires), DaysLeft: c.days, DaysAgo: max(0, -c.days)})
			}
			digestData.Count, digestData.PanelURL = len(items), panelURL
			payload, err := json.Marshal(items)
			if err != nil {
				return err
			}
			subject, _, _, err := RenderTemplate(lang, tplRenewalDigest, digestData)
			if err != nil {
				return err
			}
			// Digest event, its messages and the per-site "digested" markers are written in
			// this same transaction so a crash can never drop a reminder.
			r, err := tx.ExecContext(ctx, `INSERT INTO notification_events
				(site_id, period_expires_on, threshold, key, state, payload, created_at)
				VALUES (NULL, ?, 'digest', ?, 'pending', ?, ?) ON CONFLICT(key) DO NOTHING`,
				today.String(), digestKey, string(payload), nowMs)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				digestID, _ := r.LastInsertId()
				if err := createMessages(digestID, subject); err != nil {
					return err
				}
				result.Digests++
				for _, c := range active {
					if _, inserted, err := insertEvent(c.site.ID, c.site.Expires, c.threshold, c.key, "digested", ""); err != nil {
						return err
					} else if inserted {
						result.Digested++
					}
				}
			}
		} else {
			for _, c := range active {
				eventID, inserted, err := insertEvent(c.site.ID, c.site.Expires, c.threshold, c.key, "pending", "")
				if err != nil {
					return err
				}
				if !inserted {
					continue
				}
				if err := createMessages(eventID, c.subject); err != nil {
					return err
				}
				result.Events++
			}
		}
		for _, c := range ownerActive {
			eventID, inserted, err := insertEvent(c.site.ID, c.site.Expires, c.threshold, c.key, "pending", "")
			if err != nil {
				return err
			}
			if !inserted {
				continue
			}
			if err := createMessagesFor(eventID, c.subject, []string{c.ownerEmail}); err != nil {
				return err
			}
			result.Events++
		}
		return nil
	})
	if err != nil {
		return result, err
	}

	// Enqueue delivery jobs after the commit. The recovery pass also picks up messages an
	// earlier crash committed but never enqueued, and repairs messages left without jobs.
	enqueued, err := s.RecoverPending(ctx)
	result.Enqueued = enqueued
	return result, err
}

type deliverPayload struct {
	MessageID int64 `json:"message_id"`
	AttemptNo int   `json:"attempt_no"`
}

// enqueueAttempt schedules attempt attemptNo of a message. Duplicate keys are not an error.
func (s *Service) enqueueAttempt(ctx context.Context, messageID int64, attemptNo int, runAfter time.Time) (bool, error) {
	if s.jobs == nil {
		return false, nil
	}
	key := fmt.Sprintf("mail.deliver:%d:%d", messageID, attemptNo)
	_, err := s.jobs.EnqueueExclusive(ctx, JobDeliver, key, deliverPayload{MessageID: messageID, AttemptNo: attemptNo}, runAfter)
	if errors.Is(err, jobs.ErrDuplicate) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Prune applies the log retention. Event markers for the current expiry period of a live
// site are kept forever (only their old finished messages and attempts are deleted), so a
// reminder can never be created and sent a second time after retention. Events of old
// periods, deleted sites and digests are removed with their messages and attempts.
func (s *Service) Prune(ctx context.Context, days int) (int64, error) {
	if days < 1 {
		days = DefaultRetentionDays
	}
	cutoff := s.clock().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	var deleted int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mail_messages
			WHERE created_at < ? AND state IN ('sent', 'failed', 'uncertain')
			  AND event_id IN (SELECT e.id FROM notification_events e JOIN sites s ON s.id = e.site_id
			      WHERE s.deleted_at IS NULL AND e.period_expires_on = s.expires_on)`, cutoff); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM notification_events
			WHERE created_at < ?
			  AND id NOT IN (SELECT e.id FROM notification_events e JOIN sites s ON s.id = e.site_id
			      WHERE s.deleted_at IS NULL AND e.period_expires_on = s.expires_on)`, cutoff)
		if err != nil {
			return err
		}
		deleted, _ = res.RowsAffected()
		return nil
	})
	return deleted, err
}
