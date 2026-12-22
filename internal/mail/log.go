package mail

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// ErrNotFound is returned when a site does not exist.
var ErrNotFound = &Error{Code: "site.not_found"}

// LogFilter selects mail log rows.
type LogFilter struct {
	Before   int64
	Limit    int
	SiteID   string
	Outcome  string // an Outcome, or OutcomeSending for attempts without a result yet
	Provider string
	FromMs   int64  // inclusive, 0 = open
	ToMs     int64  // exclusive, 0 = open
	Query    string // part of the recipient or subject
}

// OutcomeSending selects attempts that have no result yet.
const OutcomeSending = "sending"

const maxLogPage = 100

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// LogEntry is one delivery attempt as the mail log shows it.
type LogEntry struct {
	ID                  int64  `json:"id"`
	StartedAt           int64  `json:"started_at"`
	FinishedAt          *int64 `json:"finished_at,omitempty"`
	Provider            string `json:"provider"`
	AttemptNo           int    `json:"attempt_no"`
	Outcome             string `json:"outcome,omitempty"`
	ProviderFault       bool   `json:"provider_fault,omitempty"`
	ProviderMessageID   string `json:"provider_message_id,omitempty"`
	Error               string `json:"error,omitempty"`
	FallbackOfAttemptID *int64 `json:"fallback_of_attempt_id,omitempty"`
	MessageID           int64  `json:"message_id"`
	MessageState        string `json:"message_state"`
	Recipient           string `json:"recipient"`
	Subject             string `json:"subject"`
	EventID             int64  `json:"event_id"`
	EventKey            string `json:"event_key"`
	Threshold           string `json:"threshold"`
	PeriodExpiresOn     string `json:"period_expires_on,omitempty"`
	SiteID              string `json:"site_id,omitempty"`
	SiteName            string `json:"site_name,omitempty"`
	SiteDeleted         bool   `json:"site_deleted,omitempty"`
}

// LogPage is a page of mail log entries plus the retention setting.
type LogPage struct {
	Entries       []LogEntry `json:"entries"`
	NextCursor    string     `json:"next_cursor"` // empty on the last page
	RetentionDays int        `json:"retention_days"`
}

// Log returns delivery attempts, newest first, with optional filters.
func (s *Service) Log(ctx context.Context, f LogFilter) (LogPage, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	f.Limit = min(f.Limit, maxLogPage)
	var where []string
	var args []any
	if f.Before > 0 {
		where = append(where, "a.id < ?")
		args = append(args, f.Before)
	}
	if f.SiteID != "" {
		where = append(where, "e.site_id = ?")
		args = append(args, f.SiteID)
	}
	if f.Outcome == OutcomeSending {
		where = append(where, "a.outcome IS NULL")
	} else if f.Outcome != "" {
		where = append(where, "a.outcome = ?")
		args = append(args, f.Outcome)
	}
	if f.Provider != "" {
		where = append(where, "a.provider = ?")
		args = append(args, f.Provider)
	}
	if f.FromMs > 0 {
		where = append(where, "a.started_at >= ?")
		args = append(args, f.FromMs)
	}
	if f.ToMs > 0 {
		where = append(where, "a.started_at < ?")
		args = append(args, f.ToMs)
	}
	if f.Query != "" {
		where = append(where, `(m.recipient LIKE ? ESCAPE '\' OR m.subject LIKE ? ESCAPE '\')`)
		like := "%" + likeEscaper.Replace(f.Query) + "%"
		args = append(args, like, like)
	}
	// mail_attempts is read in primary-key order. NOT INDEXED stops the planner from choosing
	// a filter index and then sorting the whole filtered set by id in memory when a time or
	// site filter is present; the keyset page stays a bounded rowid walk.
	q := `SELECT a.id, a.started_at, a.finished_at, a.provider, a.attempt_no, a.outcome, a.provider_fault,
		a.provider_message_id, a.error_sanitized, a.fallback_of_attempt_id,
		m.id, m.state, m.recipient, m.subject,
		e.id, e.key, e.threshold, e.period_expires_on, e.site_id,
		s.name, s.deleted_at
		FROM mail_attempts a NOT INDEXED
		JOIN mail_messages m ON m.id = a.message_id
		JOIN notification_events e ON e.id = m.event_id
		LEFT JOIN sites s ON s.id = e.site_id`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY a.id DESC LIMIT ?"
	args = append(args, f.Limit+1)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return LogPage{}, err
	}
	defer rows.Close()
	page := LogPage{Entries: []LogEntry{}}
	for rows.Next() {
		var e LogEntry
		var finished, fallback, siteDeleted sql.NullInt64
		var outcome, siteID, siteName sql.NullString
		var fault int
		if err := rows.Scan(&e.ID, &e.StartedAt, &finished, &e.Provider, &e.AttemptNo, &outcome, &fault,
			&e.ProviderMessageID, &e.Error, &fallback,
			&e.MessageID, &e.MessageState, &e.Recipient, &e.Subject,
			&e.EventID, &e.EventKey, &e.Threshold, &e.PeriodExpiresOn, &siteID,
			&siteName, &siteDeleted); err != nil {
			return LogPage{}, err
		}
		if finished.Valid {
			v := finished.Int64
			e.FinishedAt = &v
		}
		if fallback.Valid {
			v := fallback.Int64
			e.FallbackOfAttemptID = &v
		}
		e.Outcome = outcome.String
		e.ProviderFault = fault != 0
		e.SiteID = siteID.String
		e.SiteName = siteName.String
		e.SiteDeleted = siteDeleted.Valid
		page.Entries = append(page.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return LogPage{}, err
	}
	if len(page.Entries) > f.Limit {
		page.Entries = page.Entries[:f.Limit]
		page.NextCursor = strconv.FormatInt(page.Entries[f.Limit-1].ID, 10)
	}
	st, err := s.store.Load(ctx)
	if err != nil {
		return LogPage{}, err
	}
	page.RetentionDays = st.RetentionDays
	return page, nil
}

// NotificationAttempt is one attempt inside the site notification view.
type NotificationAttempt struct {
	ID                  int64  `json:"id"`
	Provider            string `json:"provider"`
	AttemptNo           int    `json:"attempt_no"`
	Outcome             string `json:"outcome,omitempty"`
	ProviderMessageID   string `json:"provider_message_id,omitempty"`
	Error               string `json:"error,omitempty"`
	StartedAt           int64  `json:"started_at"`
	FinishedAt          *int64 `json:"finished_at,omitempty"`
	FallbackOfAttemptID *int64 `json:"fallback_of_attempt_id,omitempty"`
}

// NotificationMessage is one recipient's message inside an event.
type NotificationMessage struct {
	ID        int64                 `json:"id"`
	Recipient string                `json:"recipient"`
	Subject   string                `json:"subject"`
	State     string                `json:"state"`
	LastError string                `json:"last_error,omitempty"`
	CreatedAt int64                 `json:"created_at"`
	UpdatedAt int64                 `json:"updated_at"`
	Attempts  []NotificationAttempt `json:"attempts"`
}

// NotificationEvent is one renewal event of a site.
type NotificationEvent struct {
	ID              int64                 `json:"id"`
	Threshold       string                `json:"threshold"`
	PeriodExpiresOn string                `json:"period_expires_on"`
	Key             string                `json:"key"`
	State           string                `json:"state"`
	CreatedAt       int64                 `json:"created_at"`
	Messages        []NotificationMessage `json:"messages"`
}

// SiteNotifications is a site's reminder history for the subscription sheet.
type SiteNotifications struct {
	SiteID    string              `json:"site_id"`
	ExpiresOn string              `json:"expires_on"`
	DaysLeft  int                 `json:"days_left"`
	Events    []NotificationEvent `json:"events"`
}

// SiteNotifications returns the reminder events and messages of one non-deleted site.
func (s *Service) SiteNotifications(ctx context.Context, siteID string) (SiteNotifications, error) {
	out := SiteNotifications{SiteID: siteID, Events: []NotificationEvent{}}
	err := s.db.R.QueryRowContext(ctx, `SELECT expires_on FROM sites WHERE id = ? AND deleted_at IS NULL`, siteID).Scan(&out.ExpiresOn)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if exp, err := sites.ParseDate(out.ExpiresOn); err == nil {
		out.DaysLeft = sites.Today(s.clock(), s.loc).DaysUntil(exp)
	}
	erows, err := s.db.R.QueryContext(ctx, `SELECT id, threshold, period_expires_on, key, state, created_at
		FROM notification_events WHERE site_id = ? ORDER BY created_at DESC, id DESC LIMIT 50`, siteID)
	if err != nil {
		return out, err
	}
	for erows.Next() {
		var ev NotificationEvent
		if err := erows.Scan(&ev.ID, &ev.Threshold, &ev.PeriodExpiresOn, &ev.Key, &ev.State, &ev.CreatedAt); err != nil {
			erows.Close()
			return out, err
		}
		ev.Messages = []NotificationMessage{}
		out.Events = append(out.Events, ev)
	}
	if err := erows.Err(); err != nil {
		erows.Close()
		return out, err
	}
	erows.Close()

	for i := range out.Events {
		mrows, err := s.db.R.QueryContext(ctx, `SELECT id, recipient, subject, state, last_error, created_at, updated_at
			FROM mail_messages WHERE event_id = ? ORDER BY id`, out.Events[i].ID)
		if err != nil {
			return out, err
		}
		for mrows.Next() {
			m := NotificationMessage{Attempts: []NotificationAttempt{}}
			if err := mrows.Scan(&m.ID, &m.Recipient, &m.Subject, &m.State, &m.LastError, &m.CreatedAt, &m.UpdatedAt); err != nil {
				mrows.Close()
				return out, err
			}
			out.Events[i].Messages = append(out.Events[i].Messages, m)
		}
		if err := mrows.Err(); err != nil {
			mrows.Close()
			return out, err
		}
		mrows.Close()
		for j := range out.Events[i].Messages {
			mid := out.Events[i].Messages[j].ID
			arows, err := s.db.R.QueryContext(ctx, `SELECT id, provider, attempt_no, outcome, provider_message_id,
				error_sanitized, started_at, finished_at, fallback_of_attempt_id
				FROM mail_attempts WHERE message_id = ? ORDER BY attempt_no`, mid)
			if err != nil {
				return out, err
			}
			for arows.Next() {
				var a NotificationAttempt
				var outcome sql.NullString
				var finished, fallback sql.NullInt64
				if err := arows.Scan(&a.ID, &a.Provider, &a.AttemptNo, &outcome, &a.ProviderMessageID,
					&a.Error, &a.StartedAt, &finished, &fallback); err != nil {
					arows.Close()
					return out, err
				}
				a.Outcome = outcome.String
				if finished.Valid {
					v := finished.Int64
					a.FinishedAt = &v
				}
				if fallback.Valid {
					v := fallback.Int64
					a.FallbackOfAttemptID = &v
				}
				out.Events[i].Messages[j].Attempts = append(out.Events[i].Messages[j].Attempts, a)
			}
			if err := arows.Err(); err != nil {
				arows.Close()
				return out, err
			}
			arows.Close()
		}
	}
	return out, nil
}
