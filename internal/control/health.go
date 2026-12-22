package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// Site health (P13 §3). Everything is computed from stored rows: domain checks, the last
// analysis, the forms summary and the last successful backup. Nothing here contacts a site.
const (
	JobHealthCheck = "health.check"
	JobHealthDaily = "health.daily"

	healthOK     = "ok"
	healthYellow = "yellow"
	healthRed    = "red"
	healthGrey   = "grey"

	healthReasonDomainUnreachable   = "domain_unreachable"
	healthReasonCertificateMissing  = "certificate_missing"
	healthReasonCertificateExpired  = "certificate_expired"
	healthReasonFormsFailed         = "forms_failed"
	healthReasonCertificateExpiring = "certificate_expiring"
	healthReasonBrokenLinks         = "broken_links"
	healthReasonQuarantineFilling   = "quarantine_filling"
	healthReasonBackupOld           = "backup_old"
	healthReasonNoBackup            = "no_backup"
	healthReasonSuspended           = "suspended"
	healthReasonMaintenance         = "maintenance"
	healthReasonNotChecked          = "not_checked"
	healthReasonCheckFailed         = "check_failed"
	healthReasonCloudflareEdge      = "cloudflare_edge"
	healthReasonDNSPropagating      = "dns_propagating"
	healthDailyDayKey               = "health.daily_day"
	healthCertWarning               = 14 * 24 * time.Hour
	healthBackupMaxAge              = 48 * time.Hour
	healthBackupMaxAgeMs            = int64(healthBackupMaxAge / time.Millisecond)
	healthCertWarningMs             = int64(healthCertWarning / time.Millisecond)
)

// healthSummary is the strip over the list of sites. Grey sites do not count as problems.
type healthSummary struct {
	Total     int `json:"total"`
	Fine      int `json:"fine"`
	Attention int `json:"attention"`
	Neutral   int `json:"neutral"`
	Paused    int `json:"paused"`
	Unchecked int `json:"unchecked"`
	Red       int `json:"red"`
	Yellow    int `json:"yellow"`
}

// siteHealth is one site's sign and one short reason code.
type siteHealth struct {
	SiteID string `json:"site_id"`
	Name   string `json:"name"`
	Domain string `json:"domain,omitempty"`
	Status string `json:"status"` // ok | yellow | red | grey
	Reason string `json:"reason,omitempty"`
}

type healthDomain struct {
	ProxyState string
	DNSState   string
	TLSState   string
	EdgeState  string
	LastError  string
	TLSExpires *int64
	CheckedAt  *int64
	Primary    bool
	Domain     string
}

type healthFact struct {
	SiteID       string
	Name         string
	Domain       string
	State        string // effective state: active, suspended or maintenance
	Domains      []healthDomain
	BrokenLinks  int
	FormsFailed  int64
	FormsFilling bool
	BackupOld    bool
	NoBackup     bool
}

func (s *Server) healthClock() time.Time {
	if s.healthNow != nil {
		return s.healthNow()
	}
	return time.Now()
}

// computeHealth evaluates one site or all non-deleted sites from stored rows. siteID is empty
// for every site.
func (s *Server) computeHealth(ctx context.Context, now time.Time, siteID string) ([]siteHealth, error) {
	nowMs := now.UnixMilli()
	siteWhere, siteArgs := "", []any{}
	if siteID != "" {
		siteWhere, siteArgs = " AND id = ?", []any{siteID}
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, name, state, maintenance, maintenance_until FROM sites WHERE deleted_at IS NULL`+siteWhere, siteArgs...)
	if err != nil {
		return nil, err
	}
	type siteRow struct {
		id, name, state string
		maintenance     int
		until           int64
	}
	var sites []siteRow
	for rows.Next() {
		var r siteRow
		if err := rows.Scan(&r.id, &r.name, &r.state, &r.maintenance, &r.until); err != nil {
			rows.Close()
			return nil, err
		}
		sites = append(sites, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if len(sites) == 0 {
		return []siteHealth{}, nil
	}

	domainsBySite := map[string][]healthDomain{}
	drows, err := s.db.R.QueryContext(ctx, `SELECT site_id, domain, is_primary, proxy_state, dns_state, tls_state, tls_edge_state, tls_expires_at, last_error, checked_at FROM site_domains ORDER BY site_id, is_primary DESC, domain`)
	if err != nil {
		return nil, err
	}
	for drows.Next() {
		var siteIDRow string
		var d healthDomain
		var primary int
		var expires, checked sql.NullInt64
		if err := drows.Scan(&siteIDRow, &d.Domain, &primary, &d.ProxyState, &d.DNSState, &d.TLSState, &d.EdgeState, &expires, &d.LastError, &checked); err != nil {
			drows.Close()
			return nil, err
		}
		d.Primary = primary != 0
		if expires.Valid {
			v := expires.Int64
			d.TLSExpires = &v
		}
		if checked.Valid {
			v := checked.Int64
			d.CheckedAt = &v
		}
		domainsBySite[siteIDRow] = append(domainsBySite[siteIDRow], d)
	}
	if err := errors.Join(drows.Err(), drows.Close()); err != nil {
		return nil, err
	}

	brokenBySite := map[string]int{}
	analysisWhere, analysisArgs := "", []any{}
	if siteID != "" {
		analysisWhere, analysisArgs = " WHERE site_id = ?", []any{siteID}
	}
	arows, err := s.db.R.QueryContext(ctx, `SELECT site_id, CASE WHEN json_valid(result) THEN coalesce(json_array_length(json_extract(result, '$.missing_references')), 0) ELSE 0 END FROM site_analysis`+analysisWhere, analysisArgs...)
	if err != nil {
		return nil, err
	}
	for arows.Next() {
		var id string
		var n int
		if err := arows.Scan(&id, &n); err != nil {
			arows.Close()
			return nil, err
		}
		brokenBySite[id] = n
	}
	if err := errors.Join(arows.Err(), arows.Close()); err != nil {
		return nil, err
	}

	formsBySite := map[string]forms.SiteSummary{}
	if s.forms != nil && s.forms.Store() != nil {
		if list, ferr := s.forms.Summary(ctx); ferr == nil {
			for _, f := range list {
				formsBySite[f.SiteID] = f
			}
		} else {
			s.log.Warn("health: forms summary unavailable", "error", ferr)
		}
	}

	var lastBackup int64
	if berr := s.db.R.QueryRowContext(ctx, `SELECT coalesce(max(finished_at), 0) FROM backup_runs WHERE state = 'done' AND finished_at IS NOT NULL`).Scan(&lastBackup); berr != nil && !errors.Is(berr, sql.ErrNoRows) {
		return nil, berr
	}
	backupConfigured := s.backups.Load() != nil
	backupOld := lastBackup > 0 && nowMs-lastBackup > healthBackupMaxAgeMs
	noBackup := false
	if backupConfigured && lastBackup == 0 {
		since, serr := s.backupStorageConnectedAt(ctx)
		if serr != nil {
			return nil, serr
		}
		noBackup = since > 0 && nowMs-since > healthBackupMaxAgeMs
	}

	out := make([]siteHealth, 0, len(sites))
	for _, sr := range sites {
		domains := domainsBySite[sr.id]
		primary := ""
		for _, d := range domains {
			if d.Primary {
				primary = d.Domain
				break
			}
		}
		if primary == "" && len(domains) > 0 {
			primary = domains[0].Domain
		}
		f := healthFact{
			SiteID: sr.id, Name: sr.name, Domain: primary,
			State: publish.EffectiveState(sr.state, sr.maintenance, sr.until, nowMs), Domains: domains,
			BrokenLinks: brokenBySite[sr.id], BackupOld: backupOld, NoBackup: noBackup,
		}
		if fm, ok := formsBySite[sr.id]; ok {
			f.FormsFailed, f.FormsFilling = fm.Failed, fm.Filling
		}
		status, reason := evaluateSiteHealth(f, nowMs)
		out = append(out, siteHealth{SiteID: sr.id, Name: sr.name, Domain: primary, Status: status, Reason: reason})
	}
	return out, nil
}

// backupStorageConnectedAt is when the current backup storage was connected. Panel-managed
// storage records it on its settings row. For environment-configured storage there is no
// connection event, so the installation's age is the closest honest bound.
func (s *Server) backupStorageConnectedAt(ctx context.Context) (int64, error) {
	if s.cfg.Backups() {
		var at int64
		err := s.db.R.QueryRowContext(ctx, `SELECT created_at FROM admin WHERE id = 1`).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return at, err
	}
	var at int64
	err := s.db.R.QueryRowContext(ctx, `SELECT updated_at FROM settings WHERE key = ?`, storageSetting).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return at, err
}

// evaluateSiteHealth picks the worst stored problem: red before yellow before fine, while
// suspended, maintenance and never-checked sites stay grey and do not count as problems.
func evaluateSiteHealth(f healthFact, nowMs int64) (string, string) {
	switch f.State {
	case "suspended":
		return healthGrey, healthReasonSuspended
	case "maintenance":
		return healthGrey, healthReasonMaintenance
	}
	redRank, redReason := 0, ""
	yellowRank, yellowReason := 0, ""
	addRed := func(rank int, reason string) {
		if redRank == 0 || rank < redRank {
			redRank, redReason = rank, reason
		}
	}
	addYellow := func(rank int, reason string) {
		if yellowRank == 0 || rank < yellowRank {
			yellowRank, yellowReason = rank, reason
		}
	}
	checkedAny, checkFailed, tlsUnknown := false, false, false
	if len(f.Domains) == 0 {
		tlsUnknown = true
	}
	for _, d := range f.Domains {
		observed := (d.CheckedAt != nil && *d.CheckedAt > 0) ||
			(d.ProxyState != "" && d.ProxyState != "pending") ||
			(d.DNSState != "" && d.DNSState != "unknown") ||
			(d.TLSState != "" && d.TLSState != "unknown")
		if observed {
			checkedAny = true
		}
		if d.DNSState == "error" {
			checkFailed = true
		}
		if d.DNSState == "propagating" || d.DNSState == "propagating_stale" {
			addYellow(1, healthReasonDNSPropagating)
		}
		if d.DNSState == "proxied" && d.EdgeState == "error" {
			addRed(1, healthReasonCloudflareEdge)
		}
		lastErr := strings.TrimSpace(d.LastError)
		if d.ProxyState == "error" || d.DNSState == "mismatch" || d.DNSState == "nxdomain" ||
			(d.TLSState == "ready" && lastErr != "") || strings.HasPrefix(lastErr, "proxy does not forward") {
			addRed(2, healthReasonDomainUnreachable)
		}
		switch d.TLSState {
		case "error":
			if d.TLSExpires != nil {
				switch {
				case *d.TLSExpires <= nowMs:
					addRed(2, healthReasonCertificateExpired)
				case *d.TLSExpires <= nowMs+healthCertWarningMs:
					addYellow(1, healthReasonCertificateExpiring)
				default:
					addRed(3, healthReasonCertificateMissing)
				}
			} else {
				addRed(3, healthReasonCertificateMissing)
			}
		case "pending":
			addRed(3, healthReasonCertificateMissing)
		case "ready":
			if d.TLSExpires != nil {
				switch {
				case *d.TLSExpires <= nowMs:
					addRed(2, healthReasonCertificateExpired)
				case *d.TLSExpires <= nowMs+healthCertWarningMs:
					addYellow(1, healthReasonCertificateExpiring)
				}
			}
		default:
			tlsUnknown = true
		}
	}
	if f.FormsFailed > 0 {
		addRed(4, healthReasonFormsFailed)
	}
	if f.BrokenLinks > 0 {
		addYellow(2, healthReasonBrokenLinks)
	}
	if f.FormsFilling {
		addYellow(3, healthReasonQuarantineFilling)
	}
	if f.BackupOld {
		addYellow(4, healthReasonBackupOld)
	}
	if f.NoBackup {
		addYellow(4, healthReasonNoBackup)
	}
	if redRank != 0 {
		return healthRed, redReason
	}
	if yellowRank != 0 {
		return healthYellow, yellowReason
	}
	if checkFailed {
		return healthGrey, healthReasonCheckFailed
	}
	if !checkedAny || tlsUnknown {
		return healthGrey, healthReasonNotChecked
	}
	return healthOK, ""
}

func (s *Server) healthCheckPause(ctx context.Context) error {
	if s.healthCheckSpacing <= 0 {
		return nil
	}
	t := time.NewTimer(s.healthCheckSpacing)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// healthCheckJob is "Check now": it applies routes once, then looks at the domains of active
// sites one after another, spaced and with a time limit each, without blocking the panel.
// Existing analysis jobs for sites whose files changed are queued through the job runner.
func (s *Server) healthCheckJob(ctx context.Context, _ json.RawMessage) error {
	routes, applyErr, err := s.applyRoutes(ctx)
	if err != nil {
		return err
	}
	nowMs := s.healthClock().UnixMilli()
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, state, maintenance, maintenance_until FROM sites WHERE deleted_at IS NULL`)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	for rows.Next() {
		var id, state string
		var maintenance int
		var until int64
		if err := rows.Scan(&id, &state, &maintenance, &until); err != nil {
			rows.Close()
			return err
		}
		if publish.EffectiveState(state, maintenance, until, nowMs) == "active" {
			active[id] = true
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	timeout := s.healthCheckTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	for _, r := range routes {
		if r.Site == proxy.PreviewSite || !active[r.Site] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		scoped, cancel := context.WithTimeout(ctx, timeout)
		if oerr := s.observe(scoped, r, r.Domains, applyErr); oerr != nil {
			s.log.Warn("health check: domain check failed", "site", r.Site, "error", oerr)
		}
		cancel()
		if perr := s.healthCheckPause(ctx); perr != nil {
			return perr
		}
	}
	// The existing analysis job is the check for broken links. Queue the sites whose files
	// have changed since their last result, letting the runner run them one at a time.
	arows, err := s.db.R.QueryContext(ctx, `SELECT s.id FROM sites s LEFT JOIN site_analysis a ON a.site_id = s.id
		WHERE s.deleted_at IS NULL AND s.current_generation > 0
		  AND (a.result IS NULL OR coalesce(json_extract(a.result, '$.generation'), 0) <> s.current_generation)
		  AND NOT EXISTS (SELECT 1 FROM job_quarantine q WHERE q.kind = 'analyze' AND q.site_id = s.id
			AND q.quarantined_at IS NOT NULL AND q.generation = s.current_generation)
		ORDER BY s.updated_at DESC`)
	if err == nil {
		var due []string
		for arows.Next() {
			var id string
			if err := arows.Scan(&id); err != nil {
				break
			}
			if active[id] && len(due) < 20 {
				due = append(due, id)
			}
		}
		_ = errors.Join(arows.Err(), arows.Close())
		for _, id := range due {
			if _, qerr := s.jobs.Enqueue(ctx, JobAnalyze, "analyze:"+id, perfPayload{SiteID: id}, time.Time{}); qerr != nil && !errors.Is(qerr, jobs.ErrDuplicate) {
				s.log.Warn("health check: cannot queue analysis", "site", id, "error", qerr)
			}
		}
	} else {
		s.log.Warn("health check: cannot list stale analyses", "error", err)
	}
	return nil
}

func healthSeverity(status string) int {
	switch status {
	case healthRed:
		return 2
	case healthYellow:
		return 1
	}
	return 0
}

func (s *Server) saveHealthBaseline(ctx context.Context, rows []siteHealth) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		for _, h := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT INTO site_health_baseline (site_id, status) VALUES (?, ?)
				ON CONFLICT(site_id) DO UPDATE SET status = excluded.status`, h.SiteID, h.Status); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM site_health_baseline WHERE site_id NOT IN (SELECT id FROM sites WHERE deleted_at IS NULL)`)
		return err
	})
}

func (s *Server) publicPagesLanguage(ctx context.Context) string {
	var lang string
	_ = s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&lang)
	return lang
}

// healthDailyJob sends the admin one mail a day, and only when at least one site's stored
// health became worse than the previous run. The setting is off by default.
func (s *Server) healthDailyJob(ctx context.Context, _ json.RawMessage) error {
	if s.onTrial() {
		return nil
	}
	now := s.healthClock()
	nowMs := now.UnixMilli()
	rows, err := s.computeHealth(ctx, now, "")
	if err != nil {
		return err
	}
	baseline := map[string]string{}
	brows, err := s.db.R.QueryContext(ctx, `SELECT site_id, status FROM site_health_baseline`)
	if err != nil {
		return err
	}
	for brows.Next() {
		var id, status string
		if err := brows.Scan(&id, &status); err != nil {
			brows.Close()
			return err
		}
		baseline[id] = status
	}
	if err := errors.Join(brows.Err(), brows.Close()); err != nil {
		return err
	}
	var worsened []siteHealth
	for _, h := range rows {
		if prev, ok := baseline[h.SiteID]; ok && healthSeverity(h.Status) > healthSeverity(prev) {
			worsened = append(worsened, h)
		}
	}

	st, err := s.mailer.LoadSettings(ctx)
	if err != nil {
		return err
	}
	mailReady := st.HealthDaily && st.Primary != "" && st.IsConfigured(st.Primary) && len(st.Recipients) > 0
	if !mailReady || len(worsened) == 0 {
		return s.saveHealthBaseline(ctx, rows)
	}
	loc := s.cfg.Location
	if loc == nil {
		loc = time.UTC
	}
	day := now.In(loc).Format("2006-01-02")
	var marker string
	err = s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, healthDailyDayKey).Scan(&marker)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if marker == day {
		return nil
	}
	lang := mail.ResolveLanguage(st.Language, s.publicPagesLanguage(ctx), s.cats)
	lineTpl := s.cats.T(lang, "health.mail.site")
	reasonText := func(h siteHealth) string {
		if h.Reason == "" {
			return s.cats.T(lang, "health.reason."+healthOK)
		}
		return s.cats.T(lang, "health.reason."+h.Reason)
	}
	recipients := make([]string, 0, len(st.Recipients))
	for _, r := range st.Recipients {
		if r = strings.TrimSpace(r); r != "" {
			recipients = append(recipients, r)
		}
	}
	if len(recipients) == 0 {
		return s.saveHealthBaseline(ctx, rows)
	}
	sites := make([]mail.HealthDailySite, 0, len(worsened))
	lines := make([]string, 0, len(worsened))
	for _, h := range worsened {
		reason := reasonText(h)
		lines = append(lines, strings.NewReplacer("{site}", h.Name, "{domain}", h.Domain, "{reason}", reason).Replace(lineTpl))
		sites = append(sites, mail.HealthDailySite{Site: h.Name, Domain: h.Domain, Reason: reason})
	}
	subject, text, htmlBody, err := mail.RenderTemplate(lang, mail.TemplateHealthDaily, mail.HealthDailyData{Sites: sites, Lines: lines})
	if err != nil {
		return err
	}
	res, err := s.mailer.SendNow(ctx, mail.Message{
		Key: "health-daily." + day, FromName: "ZeroStack", To: recipients[0], ToAll: recipients,
		Subject: subject, Text: strings.TrimSpace(text), HTML: htmlBody,
	})
	if err != nil {
		s.log.Warn("health daily mail failed", "error", err)
		return s.saveHealthBaseline(ctx, rows)
	}
	switch res.Outcome {
	case mail.Accepted, mail.Unknown:
		if err := s.saveHealthBaseline(ctx, rows); err != nil {
			return err
		}
		_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, healthDailyDayKey, day, nowMs)
		return err
	default:
		return errors.New("health daily mail was not accepted")
	}
}

func (s *Server) healthRoutes() []route {
	return []route{
		{http.MethodGet, "/api/health/sites", true, s.listSiteHealth},
		{http.MethodPost, "/api/health/check", true, s.checkSiteHealth},
	}
}

func (s *Server) listSiteHealth(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	statusFilter := strings.ToLower(strings.TrimSpace(q.Get("status")))
	switch statusFilter {
	case "", "all", "ok", "fine", "yellow", "red", "grey", "neutral", "attention", "paused", "unchecked":
	default:
		writeError(w, http.StatusUnprocessableEntity, "health.invalid_filter", map[string]any{"field": "status"})
		return
	}
	reasonFilter := strings.TrimSpace(q.Get("reason"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 0 {
		writeError(w, http.StatusUnprocessableEntity, "health.invalid_filter", map[string]any{"field": "limit"})
		return
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if c := strings.TrimSpace(q.Get("cursor")); c != "" {
		n, err := strconv.Atoi(c)
		if err != nil || n < 0 {
			writeError(w, http.StatusUnprocessableEntity, "health.invalid_filter", map[string]any{"field": "cursor"})
			return
		}
		offset = n
	} else if p := strings.TrimSpace(q.Get("page")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			writeError(w, http.StatusUnprocessableEntity, "health.invalid_filter", map[string]any{"field": "page"})
			return
		}
		if limit > 0 {
			offset = (n - 1) * limit
		}
	}
	now := s.healthClock()
	rows, err := s.computeHealth(r.Context(), now, "")
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Stable order for paging and tests: by name, then id.
	slices.SortFunc(rows, func(a, b siteHealth) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.SiteID, b.SiteID)
	})
	summary := healthSummary{Total: len(rows)}
	for _, h := range rows {
		switch h.Status {
		case healthOK:
			summary.Fine++
		case healthRed:
			summary.Red++
			summary.Attention++
		case healthYellow:
			summary.Yellow++
			summary.Attention++
		case healthGrey:
			summary.Neutral++
			if h.Reason == healthReasonSuspended || h.Reason == healthReasonMaintenance {
				summary.Paused++
			} else {
				summary.Unchecked++
			}
		}
	}
	filtered := make([]siteHealth, 0, len(rows))
	for _, h := range rows {
		if !healthMatches(h, statusFilter, reasonFilter) {
			continue
		}
		filtered = append(filtered, h)
	}
	page := filtered
	next := ""
	if limit > 0 {
		if offset > len(filtered) {
			offset = len(filtered)
		}
		end := offset + limit
		if end > len(filtered) {
			end = len(filtered)
		}
		page = filtered[offset:end]
		if end < len(filtered) {
			next = strconv.Itoa(end)
		}
	}
	if page == nil {
		page = []siteHealth{}
	}
	checking := false
	var running int
	if err := s.db.R.QueryRowContext(r.Context(), `SELECT count(*) FROM jobs WHERE kind = ? AND state IN ('queued', 'running')`, JobHealthCheck).Scan(&running); err == nil {
		checking = running > 0
	}
	out := map[string]any{"summary": summary, "sites": page, "checking": checking}
	if next != "" {
		out["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, out)
}

func healthMatches(h siteHealth, status, reason string) bool {
	if reason != "" && h.Reason != reason {
		return false
	}
	switch status {
	case "", "all":
		return true
	case "ok", "fine":
		return h.Status == healthOK
	case "attention":
		return h.Status == healthRed || h.Status == healthYellow
	case "neutral":
		return h.Status == healthGrey
	case "paused":
		return h.Status == healthGrey && (h.Reason == healthReasonSuspended || h.Reason == healthReasonMaintenance)
	case "unchecked":
		return h.Status == healthGrey && h.Reason != healthReasonSuspended && h.Reason != healthReasonMaintenance
	default:
		return h.Status == status
	}
}

func (s *Server) checkSiteHealth(w http.ResponseWriter, r *http.Request) {
	_, err := s.jobs.Enqueue(r.Context(), JobHealthCheck, "health-check", struct{}{}, time.Time{})
	if err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.audited(r, "health.check", "", err, nil)
		s.writeDomainError(w, r, err)
		return
	}
	s.audited(r, "health.check", "", nil, nil)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}
