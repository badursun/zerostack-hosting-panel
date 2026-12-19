package forms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

// Counts are the numbers the panel shows for one site's forms.
type Counts struct {
	Waiting    int64 `json:"waiting"`
	Failed     int64 `json:"failed"`
	Quarantine int64 `json:"quarantine"`
	Sent30d    int64 `json:"sent_30d"`
	Trapped30d int64 `json:"trapped_30d"`
}

// MessageView is one message in the panel list, without its text.
type MessageView struct {
	ID         int64  `json:"id"`
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
	Page       string `json:"page,omitempty"`
	Size       int64  `json:"size"`
	ReceivedAt int64  `json:"received_at"`
	Attempts   int    `json:"attempts"`
	NextAt     int64  `json:"next_at,omitempty"`
	SentAt     *int64 `json:"sent_at,omitempty"`
	LastError  string `json:"last_error,omitempty"`
}

// MessageDetail is one message with its decrypted text for the panel.
type MessageDetail struct {
	MessageView
	Fields []Field `json:"fields"`
	Text   string  `json:"text"`
}

// SiteSummary is one site row of the forms summary for the panel site list.
type SiteSummary struct {
	SiteID             string `json:"site_id"`
	Failed             int64  `json:"failed"`
	Waiting            int64  `json:"waiting"`
	Quarantine         int64  `json:"quarantine"`
	QuarantineLastHour int64  `json:"quarantine_last_hour"`
	Filling            bool   `json:"filling"`
}

func (s *Service) requireStore() error {
	if s.store == nil {
		return refusal("forms.unavailable")
	}
	return nil
}

// UpdateSiteForms saves the forms switch and settings for a site.
func (s *Service) UpdateSiteForms(ctx context.Context, siteID string, enabled *bool, settings *Settings, turnstileSecret *string) (SiteInfo, error) {
	if err := s.requireStore(); err != nil {
		return SiteInfo{}, err
	}
	cur, err := s.SiteByID(ctx, siteID)
	if err != nil {
		return SiteInfo{}, err
	}
	nextEnabled := cur.FormsEnabled
	if enabled != nil {
		nextEnabled = *enabled
	}
	nextSettings := cur.Settings
	if settings != nil {
		norm, verr := ValidateSettings(*settings)
		if verr != nil {
			return SiteInfo{}, verr
		}
		nextSettings = norm
	}
	raw, err := json.Marshal(nextSettings)
	if err != nil {
		return SiteInfo{}, err
	}
	secretChanged := false
	if turnstileSecret != nil {
		if sec := strings.TrimSpace(*turnstileSecret); sec != "" {
			if s.secrets == nil {
				return SiteInfo{}, errors.New("forms: secrets box is not configured")
			}
			if err := s.secrets.Set(ctx, TurnstileSecretName(siteID), sec); err != nil {
				return SiteInfo{}, err
			}
			secretChanged = true
		}
	}
	enabledInt := 0
	if nextEnabled {
		enabledInt = 1
	}
	res, err := s.main.W.ExecContext(ctx, `UPDATE sites SET forms_enabled = ?, forms_settings = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, enabledInt, string(raw), s.now().UnixMilli(), siteID)
	if err != nil {
		return SiteInfo{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return SiteInfo{}, refusal("site.not_found")
	}
	s.InvalidateSite(siteID)
	if secretChanged || nextSettings.TurnstileSiteKey != cur.Settings.TurnstileSiteKey {
		s.clearTurnstileIssue(ctx, siteID)
	}
	return s.SiteByID(ctx, siteID)
}

// UpdateSiteFormsVersion saves the forms switch and settings only when the caller read the
// same version. The comparison and the update share one write transaction so two concurrent
// saves cannot both win; a missing or stale version is refused with a conflict.
func (s *Service) UpdateSiteFormsVersion(ctx context.Context, siteID, version string, enabled *bool, settings *Settings, turnstileSecret *string) (SiteInfo, error) {
	if err := s.requireStore(); err != nil {
		return SiteInfo{}, err
	}
	var nextSettings Settings
	var prevTurnstileKey string
	err := s.main.Tx(ctx, func(tx *sql.Tx) error {
		var curEnabled int
		var raw sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT forms_enabled, forms_settings FROM sites WHERE id = ? AND deleted_at IS NULL`, siteID).
			Scan(&curEnabled, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return refusal("site.not_found")
		}
		if err != nil {
			return err
		}
		curSettings := DefaultSettings()
		if raw.Valid {
			curSettings, err = ParseSettings(json.RawMessage(raw.String))
			if err != nil {
				return err
			}
		}
		curVersion := FormsVersion(curEnabled != 0, curSettings)
		if version == "" || version != curVersion {
			return refusal(revision.ConflictCode)
		}
		nextEnabled := curEnabled != 0
		if enabled != nil {
			nextEnabled = *enabled
		}
		nextSettings = curSettings
		if settings != nil {
			norm, verr := ValidateSettings(*settings)
			if verr != nil {
				return verr
			}
			nextSettings = norm
		}
		rawNext, err := json.Marshal(nextSettings)
		if err != nil {
			return err
		}
		enabledInt := 0
		if nextEnabled {
			enabledInt = 1
		}
		res, err := tx.ExecContext(ctx, `UPDATE sites SET forms_enabled = ?, forms_settings = ?, updated_at = ?
			WHERE id = ? AND deleted_at IS NULL`, enabledInt, string(rawNext), s.now().UnixMilli(), siteID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return refusal("site.not_found")
		}
		prevTurnstileKey = curSettings.TurnstileSiteKey
		return nil
	})
	if err != nil {
		return SiteInfo{}, err
	}
	secretChanged := false
	if turnstileSecret != nil {
		if sec := strings.TrimSpace(*turnstileSecret); sec != "" {
			if s.secrets == nil {
				return SiteInfo{}, errors.New("forms: secrets box is not configured")
			}
			if err := s.secrets.Set(ctx, TurnstileSecretName(siteID), sec); err != nil {
				return SiteInfo{}, err
			}
			secretChanged = true
		}
	}
	s.InvalidateSite(siteID)
	if secretChanged || nextSettings.TurnstileSiteKey != prevTurnstileKey {
		s.clearTurnstileIssue(ctx, siteID)
	}
	return s.SiteByID(ctx, siteID)
}

// TurnstileSecretSet reports whether a Turnstile secret is stored for the site.
func (s *Service) TurnstileSecretSet(ctx context.Context, siteID string) bool {
	if s.secrets == nil {
		return false
	}
	_, err := s.secrets.Get(ctx, TurnstileSecretName(siteID))
	return err == nil
}

// FormCounts returns the panel counters for a site.
func (s *Service) FormCounts(ctx context.Context, siteID string) (Counts, error) {
	if err := s.requireStore(); err != nil {
		return Counts{}, err
	}
	now := s.now()
	sentCut := now.AddDate(0, 0, -30).UnixMilli()
	trapCut := dayKey(now.AddDate(0, 0, -29), s.loc)
	var c Counts
	err := s.store.R.QueryRowContext(ctx, `SELECT
		coalesce(sum(CASE WHEN state = 'waiting' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN state = 'failed' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN state = 'quarantine' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN state = 'sent' AND sent_at >= ? THEN 1 ELSE 0 END), 0)
		FROM form_messages WHERE site_id = ?`, sentCut, siteID).Scan(&c.Waiting, &c.Failed, &c.Quarantine, &c.Sent30d)
	if err != nil {
		return Counts{}, err
	}
	if err := s.store.R.QueryRowContext(ctx, `SELECT coalesce(sum(count), 0) FROM form_trap_counts
		WHERE site_id = ? AND day >= ?`, siteID, trapCut).Scan(&c.Trapped30d); err != nil {
		return Counts{}, err
	}
	return c, nil
}

// FormState returns off | ready | no_mail | no_recipient | no_route.
func (s *Service) FormState(site SiteInfo, mailReady bool) string {
	if !site.FormsEnabled {
		return "off"
	}
	if site.State != manifest.StateActive || site.Generation <= 0 || site.Domains == 0 {
		return "no_route"
	}
	if !mailReady {
		return "no_mail"
	}
	if len(s.Recipients(site)) == 0 {
		return "no_recipient"
	}
	return "ready"
}

func scanMessageView(rows interface{ Scan(...any) error }) (MessageView, error) {
	var v MessageView
	var sentAt sql.NullInt64
	err := rows.Scan(&v.ID, &v.State, &v.Reason, &v.Page, &v.Size, &v.ReceivedAt, &v.Attempts, &v.NextAt, &sentAt, &v.LastError)
	if sentAt.Valid {
		x := sentAt.Int64
		v.SentAt = &x
	}
	return v, err
}

// ListMessages returns a cursor page of messages without their text. before is the last ID
// of the previous page (0 for the first page); state filters by message state.
func (s *Service) ListMessages(ctx context.Context, siteID, state string, before int64, limit int) ([]MessageView, string, error) {
	if err := s.requireStore(); err != nil {
		return nil, "", err
	}
	switch state {
	case "", StateWaiting, StateSending, StateSent, StateFailed, StateQuarantine:
	default:
		return nil, "", refusal("forms.invalid_filter", map[string]any{"field": "state"})
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT id, state, reason, page, size, received_at, attempts, next_at, sent_at, last_error
		FROM form_messages WHERE site_id = ?`
	args := []any{siteID}
	if state != "" {
		q += ` AND state = ?`
		args = append(args, state)
	}
	if before > 0 {
		q += ` AND id < ?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.store.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []MessageView{}
	for rows.Next() {
		v, err := scanMessageView(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = strconv.FormatInt(out[len(out)-1].ID, 10)
	}
	return out, next, nil
}

// GetMessage returns one message with its decrypted text.
func (s *Service) GetMessage(ctx context.Context, siteID string, id int64) (MessageDetail, error) {
	if err := s.requireStore(); err != nil {
		return MessageDetail{}, err
	}
	var m Message
	err := s.store.R.QueryRowContext(ctx, `SELECT id, site_id, received_at, state, reason, page, fields_enc, size,
		ip_hash, attempts, next_at, sent_at, last_error, text_hash FROM form_messages WHERE id = ? AND site_id = ?`, id, siteID).
		Scan(&m.ID, &m.SiteID, &m.ReceivedAt, &m.State, &m.Reason, &m.Page, &m.FieldsEnc, &m.Size,
			&m.IPHash, &m.Attempts, &m.NextAt, &m.SentAt, &m.LastError, &m.TextHash)
	if errors.Is(err, sql.ErrNoRows) {
		return MessageDetail{}, refusal("forms.message_not_found")
	}
	if err != nil {
		return MessageDetail{}, err
	}
	fields, err := s.Fields(m)
	if err != nil {
		fields = []Field{}
	}
	detail := MessageDetail{
		MessageView: MessageView{
			ID: m.ID, State: m.State, Reason: m.Reason, Page: m.Page, Size: m.Size,
			ReceivedAt: m.ReceivedAt, Attempts: m.Attempts, NextAt: m.NextAt,
			SentAt: m.SentAt, LastError: m.LastError,
		},
		Fields: fields,
	}
	var lines []string
	for _, f := range fields {
		lines = append(lines, f.Name+": "+f.Value)
	}
	detail.Text = strings.Join(lines, "\n")
	return detail, nil
}

// ResendMessage puts a failed or quarantined message back in the delivery queue.
func (s *Service) ResendMessage(ctx context.Context, siteID string, id int64) (MessageView, error) {
	if err := s.requireStore(); err != nil {
		return MessageView{}, err
	}
	var state string
	err := s.store.R.QueryRowContext(ctx, `SELECT state FROM form_messages WHERE id = ? AND site_id = ?`, id, siteID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return MessageView{}, refusal("forms.message_not_found")
	}
	if err != nil {
		return MessageView{}, err
	}
	if state != StateFailed && state != StateQuarantine {
		return MessageView{}, refusal("forms.invalid_state", map[string]any{"state": state})
	}
	// The state is asked for again: with two clicks the first may already be on its way.
	res, err := s.store.W.ExecContext(ctx, `UPDATE form_messages SET state = 'waiting', reason = '', attempts = 0,
		next_at = ?, sent_at = NULL, last_error = '' WHERE id = ? AND site_id = ? AND state IN ('failed', 'quarantine')`,
		s.now().UnixMilli(), id, siteID)
	if err != nil {
		return MessageView{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return MessageView{}, refusal("forms.invalid_state", map[string]any{"state": StateWaiting})
	}
	s.wakeDelivery()
	v, err := scanMessageView(s.store.R.QueryRowContext(ctx, `SELECT id, state, reason, page, size, received_at, attempts, next_at, sent_at, last_error
		FROM form_messages WHERE id = ? AND site_id = ?`, id, siteID))
	return v, err
}

// DeleteMessage removes one message.
func (s *Service) DeleteMessage(ctx context.Context, siteID string, id int64) error {
	if err := s.requireStore(); err != nil {
		return err
	}
	res, err := s.store.W.ExecContext(ctx, `DELETE FROM form_messages WHERE id = ? AND site_id = ?`, id, siteID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return refusal("forms.message_not_found")
	}
	return nil
}

// DeleteMessagesByState removes every message of one state for a site.
func (s *Service) DeleteMessagesByState(ctx context.Context, siteID, state string) (int64, error) {
	if err := s.requireStore(); err != nil {
		return 0, err
	}
	switch state {
	case StateWaiting, StateSending, StateSent, StateFailed, StateQuarantine:
	default:
		return 0, refusal("forms.invalid_filter", map[string]any{"field": "state"})
	}
	res, err := s.store.W.ExecContext(ctx, `DELETE FROM form_messages WHERE site_id = ? AND state = ?`, siteID, state)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CreateTestMessage inserts a waiting test message for a site; the delivery pass sends it
// seen by the same engine as real messages.
func (s *Service) CreateTestMessage(ctx context.Context, siteID string) (MessageView, error) {
	if err := s.requireStore(); err != nil {
		return MessageView{}, err
	}
	if _, err := s.SiteByID(ctx, siteID); err != nil {
		return MessageView{}, err
	}
	lang := s.publicLang()
	fields := []Field{
		{Name: "name", Value: s.cats.T(lang, "forms.test.name")},
		{Name: "message", Value: s.cats.T(lang, "forms.test.message")},
	}
	fieldsEnc, size, err := s.encryptFields(siteID, fields)
	if err != nil {
		return MessageView{}, err
	}
	now := s.now()
	msg := Message{
		SiteID: siteID, ReceivedAt: now.UnixMilli(), State: StateWaiting, NextAt: now.UnixMilli(),
		Size: int64(size), TextHash: s.hashText(fieldText(fields)),
	}
	id, err := s.store.insertMessage(ctx, &msg, fieldsEnc)
	if err != nil {
		return MessageView{}, err
	}
	s.wakeDelivery()
	return scanMessageView(s.store.R.QueryRowContext(ctx, `SELECT id, state, reason, page, size, received_at, attempts, next_at, sent_at, last_error
		FROM form_messages WHERE id = ?`, id))
}

// Summary returns sites with failed messages or a filling quarantine (20 in an hour).
func (s *Service) Summary(ctx context.Context) ([]SiteSummary, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	hourAgo := s.now().Add(-time.Hour).UnixMilli()
	rows, err := s.store.R.QueryContext(ctx, `SELECT site_id,
		coalesce(sum(CASE WHEN state = 'failed' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN state = 'waiting' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN state = 'quarantine' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN state = 'quarantine' AND received_at >= ? THEN 1 ELSE 0 END), 0)
		FROM form_messages GROUP BY site_id
		HAVING sum(CASE WHEN state = 'failed' THEN 1 ELSE 0 END) > 0
			OR sum(CASE WHEN state = 'quarantine' AND received_at >= ? THEN 1 ELSE 0 END) >= ?
		ORDER BY site_id`, hourAgo, hourAgo, quarantineFillPerHour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteSummary{}
	for rows.Next() {
		var v SiteSummary
		if err := rows.Scan(&v.SiteID, &v.Failed, &v.Waiting, &v.Quarantine, &v.QuarantineLastHour); err != nil {
			return nil, err
		}
		v.Filling = v.QuarantineLastHour >= quarantineFillPerHour
		out = append(out, v)
	}
	return out, rows.Err()
}
