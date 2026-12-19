package forms

import (
	"context"
	"database/sql"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/mail"
)

const quarantineReportSetting = "forms.quarantine_report_day"

// SendQuarantineReport mails the admin at most once a day about sites whose quarantine
// filled (20 messages in one hour) in the last 24 hours. It returns whether a mail was sent.
func (s *Service) SendQuarantineReport(ctx context.Context) (bool, error) {
	if s.store == nil || s.mailer == nil {
		return false, nil
	}
	if s.onTrial != nil && s.onTrial() {
		return false, nil
	}
	st, err := s.mailer.LoadSettings(ctx)
	if err != nil {
		return false, err
	}
	if st.Primary == "" || !st.IsConfigured(st.Primary) {
		return false, nil
	}
	var recipients []string
	seen := map[string]bool{}
	for _, r := range st.Recipients {
		r = strings.TrimSpace(r)
		if validEmail(r) && !seen[strings.ToLower(r)] {
			seen[strings.ToLower(r)] = true
			recipients = append(recipients, r)
		}
	}
	if len(recipients) == 0 {
		return false, nil
	}
	now := s.now()
	day := dayKey(now, s.loc)
	var marker string
	err = s.main.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, quarantineReportSetting).Scan(&marker)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if marker == day {
		return false, nil
	}
	since := now.Add(-24 * time.Hour).UnixMilli()
	// Walk the quarantine rows in received_at order and count their hourly buckets in Go.
	// The old double GROUP BY built temp B-trees over every quarantine row of the day.
	rows, err := s.store.R.QueryContext(ctx, `SELECT site_id, received_at FROM form_messages
		WHERE state = 'quarantine' AND received_at >= ? ORDER BY received_at`, since)
	if err != nil {
		return false, err
	}
	type quarantineSite struct {
		buckets map[int64]int
		max     int
	}
	bySite := map[string]*quarantineSite{}
	for rows.Next() {
		var siteID string
		var at int64
		if err := rows.Scan(&siteID, &at); err != nil {
			rows.Close()
			return false, err
		}
		qs := bySite[siteID]
		if qs == nil {
			qs = &quarantineSite{buckets: map[int64]int{}}
			bySite[siteID] = qs
		}
		bucket := at / 3600000
		qs.buckets[bucket]++
		if qs.buckets[bucket] > qs.max {
			qs.max = qs.buckets[bucket]
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	type filled struct {
		site  string
		count int
	}
	var sites []filled
	for siteID, qs := range bySite {
		if qs.max >= quarantineFillPerHour {
			sites = append(sites, filled{site: siteID, count: qs.max})
		}
	}
	slices.SortFunc(sites, func(a, b filled) int { return strings.Compare(a.site, b.site) })
	if len(sites) == 0 {
		return false, nil
	}
	lang := mail.ResolveLanguage(st.Language, s.publicLang(), s.cats)
	subject := s.cats.T(lang, "forms.report.subject")
	heading := s.cats.T(lang, "forms.report.heading")
	lineTpl := s.cats.T(lang, "forms.report.site")
	var tb, hb strings.Builder
	tb.WriteString(heading + "\n\n")
	hb.WriteString("<p>" + html.EscapeString(heading) + "</p><ul>")
	for _, f := range sites {
		name := f.site
		var n string
		if err := s.main.R.QueryRowContext(ctx, `SELECT name FROM sites WHERE id = ?`, f.site).Scan(&n); err == nil && strings.TrimSpace(n) != "" {
			name = n
		}
		line := strings.NewReplacer("{site}", name, "{count}", strconv.Itoa(f.count)).Replace(lineTpl)
		tb.WriteString(line + "\n")
		hb.WriteString("<li>" + html.EscapeString(line) + "</li>")
	}
	hb.WriteString("</ul>")
	htmlBody := `<!doctype html><html lang="` + html.EscapeString(lang) + `"><head><meta charset="utf-8"></head><body>` + hb.String() + `</body></html>`
	key := "forms.quarantine-report." + day
	res, err := s.mailer.SendNow(ctx, mail.Message{
		Key: key, FromName: "ZeroStack", To: recipients[0], ToAll: recipients,
		Subject: subject, Text: strings.TrimSpace(tb.String()), HTML: htmlBody,
	})
	if err != nil {
		return false, err
	}
	switch res.Outcome {
	case mail.Accepted:
	case mail.Transient, mail.Rejected:
		return false, errors.New("quarantine report mail was not accepted")
	default:
		// Unknown outcome is not repeated by itself; mark the day so it is not sent twice.
	}
	_, err = s.main.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		quarantineReportSetting, day, now.UnixMilli())
	return res.Outcome == mail.Accepted, err
}
