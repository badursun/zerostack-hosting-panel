package control

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
)

const (
	dashboardEnding  = 5
	dashboardBusiest = 5
	dashboardEvents  = 5
)

type trafficPoint struct {
	At       int64 `json:"at"` // start of the hour or day, in milliseconds
	Requests int64 `json:"requests"`
	Bytes    int64 `json:"bytes"`
}

type busySite struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Requests int64  `json:"requests"`
	Bytes    int64  `json:"bytes"`
	// Requests of each day, for the week only.
	Days []int64 `json:"days,omitempty"`
}

// trafficView is one period: every hour or day of it, also those without a request.
type trafficView struct {
	Requests int64          `json:"requests"`
	Bytes    int64          `json:"bytes"`
	Errors   int64          `json:"errors"` // answers 4xx and 5xx
	Failures int64          `json:"failures"`
	Points   []trafficPoint `json:"points"`
	Busiest  []busySite     `json:"busiest"`
}

type loadPoint struct {
	At        int64   `json:"at"`
	CPU       float64 `json:"cpu"`
	MemUsed   int64   `json:"mem_used"`
	MemTotal  int64   `json:"mem_total"`
	DiskUsed  int64   `json:"disk_used"`
	DiskTotal int64   `json:"disk_total"`
}

type endingSite struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	ExpiresOn string `json:"expires_on"`
	DaysLeft  int    `json:"days_left"`
	OwnerTold bool   `json:"owner_told"`
}

// dashboardEvent is something that needs a look. Kind: backup_failed, update_failed, deploy_failed, forms_failed.
type dashboardEvent struct {
	Kind   string `json:"kind"`
	At     int64  `json:"at,omitempty"`
	SiteID string `json:"site_id,omitempty"`
	Name   string `json:"name,omitempty"`
	Count  int64  `json:"count,omitempty"`
}

// connection is a service that the panel works with. State: ok, problem, off.
type connection struct {
	Kind  string `json:"kind"` // cloudflare, backups, mail
	State string `json:"state"`
}

func (s *Server) dashboardRoutes() []route {
	return []route{{http.MethodGet, "/api/dashboard", true, s.getDashboard}}
}

// getDashboard answers the start page from stored data only: it asks no other server.
func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), s.nowTime()
	list, err := s.pub.List(ctx)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	counts := map[string]int{"total": len(list), "active": 0, "suspended": 0, "maintenance": 0}
	renewals := map[string]int{"ok": 0, "due_soon": 0, "expired": 0}
	names := map[string]string{}
	ending := []endingSite{}
	for _, site := range list {
		counts[site.State]++
		renewals[site.Renewal]++
		names[site.ID] = site.Name
		ending = append(ending, endingSite{ID: site.ID, Name: site.Name, Domain: site.PrimaryDomain(), ExpiresOn: site.ExpiresOn, DaysLeft: site.DaysLeft})
	}
	slices.SortFunc(ending, func(a, b endingSite) int {
		if a.DaysLeft != b.DaysLeft {
			return a.DaysLeft - b.DaysLeft
		}
		return strings.Compare(a.Name, b.Name)
	})
	ending = ending[:min(len(ending), dashboardEnding)]

	fail := func(err error) { s.writeDomainError(w, r, err) }
	for i := range ending {
		if err := s.db.R.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notification_events e JOIN mail_messages m ON m.event_id = e.id
			WHERE e.site_id = ? AND e.period_expires_on = ? AND e.key LIKE 'owner%' AND m.state = 'sent')`,
			ending[i].ID, ending[i].ExpiresOn).Scan(&ending[i].OwnerTold); err != nil {
			fail(err)
			return
		}
	}
	hours, err := s.trafficHours(ctx, now, names)
	if err != nil {
		fail(err)
		return
	}
	week, err := s.trafficDays(ctx, now, 7, names)
	if err != nil {
		fail(err)
		return
	}
	if err := s.busiestDays(ctx, &week); err != nil {
		fail(err)
		return
	}
	heat, err := s.trafficHeat(ctx, now)
	if err != nil {
		fail(err)
		return
	}
	connections, err := s.connections(ctx, now)
	if err != nil {
		fail(err)
		return
	}
	month, err := s.trafficDays(ctx, now, 30, names)
	if err != nil {
		fail(err)
		return
	}
	load, err := s.loadPoints(ctx, now)
	if err != nil {
		fail(err)
		return
	}
	var waiting int
	if err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM jobs WHERE state IN ('queued', 'running') AND run_after <= ?`, now.UnixMilli()).Scan(&waiting); err != nil {
		fail(err)
		return
	}
	events, err := s.dashboardEvents(ctx, now, names)
	if err != nil {
		fail(err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sites": counts, "renewals": renewals, "ending": ending, "events": events, "heat": heat, "connections": connections,
		"traffic": map[string]any{"day": hours, "week": week, "month": month},
		"server":  map[string]any{"points": load, "jobs": waiting, "sites_bytes": s.sitesBytes.Load()},
	})
}

const trafficSums = `sum(requests), sum(bytes), sum(s4xx + s5xx), sum(s5xx)`

// fillTraffic puts the sums into the points; index tells which point a row belongs to.
func (s *Server) fillTraffic(ctx context.Context, v *trafficView, table, column string, from any, index func(string) int, names map[string]string) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT CAST(`+column+` AS TEXT), `+trafficSums+` FROM `+table+` WHERE `+column+` >= ? GROUP BY `+column, from)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key string
		var p trafficPoint
		var bad, failed int64
		if err := rows.Scan(&key, &p.Requests, &p.Bytes, &bad, &failed); err != nil {
			rows.Close()
			return err
		}
		if i := index(key); i >= 0 && i < len(v.Points) {
			v.Points[i].Requests, v.Points[i].Bytes = p.Requests, p.Bytes
			v.Requests += p.Requests
			v.Bytes += p.Bytes
			v.Errors += bad
			v.Failures += failed
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = s.db.R.QueryContext(ctx, `SELECT site_id, requests, bytes FROM `+table+` WHERE `+column+` >= ?`, from)
	if err != nil {
		return err
	}
	defer rows.Close()
	busy := map[string]*busySite{}
	for rows.Next() {
		var id string
		var requests, bytes int64
		if err := rows.Scan(&id, &requests, &bytes); err != nil {
			return err
		}
		name, ok := names[id]
		if !ok {
			continue // a deleted site counts in the sums only
		}
		b := busy[id]
		if b == nil {
			b = &busySite{ID: id, Name: name}
			busy[id] = b
		}
		b.Requests += requests
		b.Bytes += bytes
	}
	if err := rows.Err(); err != nil {
		return err
	}
	all := make([]busySite, 0, len(busy))
	for _, b := range busy {
		all = append(all, *b)
	}
	slices.SortFunc(all, func(a, b busySite) int {
		if a.Requests != b.Requests {
			if a.Requests > b.Requests {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(all) > dashboardBusiest {
		all = all[:dashboardBusiest]
	}
	v.Busiest = append(v.Busiest, all...)
	return nil
}

func (s *Server) trafficHours(ctx context.Context, now time.Time, names map[string]string) (trafficView, error) {
	first := now.Unix()/3600 - 23
	v := trafficView{Points: make([]trafficPoint, 24), Busiest: []busySite{}}
	at := map[string]int{}
	for i := range v.Points {
		h := first + int64(i)
		v.Points[i].At = h * 3600 * 1000
		at[strconv.FormatInt(h, 10)] = i
	}
	return v, s.fillTraffic(ctx, &v, "traffic_hours", "hour", first, lookup(at), names)
}

func (s *Server) trafficDays(ctx context.Context, now time.Time, days int, names map[string]string) (trafficView, error) {
	local := now.In(s.cfg.Location)
	first := time.Date(local.Year(), local.Month(), local.Day()-days+1, 0, 0, 0, 0, s.cfg.Location)
	v := trafficView{Points: make([]trafficPoint, days), Busiest: []busySite{}}
	at := map[string]int{}
	for i := range v.Points {
		d := first.AddDate(0, 0, i)
		v.Points[i].At = d.UnixMilli()
		at[d.Format(time.DateOnly)] = i
	}
	return v, s.fillTraffic(ctx, &v, "traffic_days", "day", first.Format(time.DateOnly), lookup(at), names)
}

// busiestDays adds the requests of each day to the busiest sites of a view of days.
func (s *Server) busiestDays(ctx context.Context, v *trafficView) error {
	for i := range v.Busiest {
		b := &v.Busiest[i]
		b.Days = make([]int64, len(v.Points))
		at := map[string]int{}
		for j, p := range v.Points {
			at[time.UnixMilli(p.At).In(s.cfg.Location).Format(time.DateOnly)] = j
		}
		rows, err := s.db.R.QueryContext(ctx, `SELECT day, requests FROM traffic_days WHERE site_id = ? AND day >= ?`,
			b.ID, time.UnixMilli(v.Points[0].At).In(s.cfg.Location).Format(time.DateOnly))
		if err != nil {
			return err
		}
		for rows.Next() {
			var day string
			var n int64
			if err := rows.Scan(&day, &n); err != nil {
				rows.Close()
				return err
			}
			if j, ok := at[day]; ok {
				b.Days[j] = n
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// trafficHeat is the requests of the last 7 days, a row for each day with its 24 hours in the business time
// zone, today last. Hours that have not come yet are -1.
func (s *Server) trafficHeat(ctx context.Context, now time.Time) ([][]int64, error) {
	local := now.In(s.cfg.Location)
	heat, at := make([][]int64, 7), map[string]int{}
	var first time.Time
	for i := range heat {
		day := time.Date(local.Year(), local.Month(), local.Day()-6+i, 0, 0, 0, 0, s.cfg.Location)
		if i == 0 {
			first = day
		}
		at[day.Format(time.DateOnly)] = i
		heat[i] = make([]int64, 24)
	}
	for h := local.Hour() + 1; h < 24; h++ {
		heat[6][h] = -1
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT hour, sum(requests) FROM traffic_hours WHERE hour >= ? GROUP BY hour`, first.Unix()/3600)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hour, n int64
		if err := rows.Scan(&hour, &n); err != nil {
			return nil, err
		}
		// traffic_hours stores UTC hours. In a zone that is half an hour away from UTC
		// (Asia/Kolkata, +05:30) the bucket containing local midnight starts at 23:30 the
		// day before; labelling it by its start would drop that bucket and lose the first
		// half hour of the first day. Label buckets by their midpoint instead: the first
		// bucket stays in its day and the 24 columns are shifted by up to 30 minutes, which
		// is accepted.
		t := time.Unix(hour*3600+1800, 0).In(s.cfg.Location)
		// An hour that the clock shows twice in autumn is added up.
		if i, ok := at[t.Format(time.DateOnly)]; ok && heat[i][t.Hour()] >= 0 {
			heat[i][t.Hour()] += n
		}
	}
	return heat, rows.Err()
}

// connections tells from stored data how the services are that the panel works with.
func (s *Server) connections(ctx context.Context, now time.Time) ([]connection, error) {
	state := func(connected, problem bool) string {
		switch {
		case !connected:
			return "off"
		case problem:
			return "problem"
		}
		return "ok"
	}
	// last is the state of the newest row that has ended.
	last := func(query string) (string, error) {
		var v string
		err := s.db.R.QueryRowContext(ctx, query).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return v, err
	}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return nil, err
	}
	expired := slices.ContainsFunc(accounts, func(a cfAccount) bool {
		return a.Token == "" || a.TokenExpiresOn != nil && *a.TokenExpiresOn <= now.UnixMilli()
	})
	// Settings that cannot be read, say with another secret key, are a problem to show, not a reason for no page.
	_, source, storageErr := s.backupStorage(ctx)
	run, err := last(`SELECT state FROM backup_runs WHERE state != 'running' ORDER BY id DESC LIMIT 1`)
	if err != nil {
		return nil, err
	}
	st, mailErr := s.mailer.LoadSettings(ctx)
	message, err := last(`SELECT state FROM mail_messages INDEXED BY mail_messages_updated WHERE state IN ('sent', 'failed', 'uncertain') ORDER BY updated_at DESC, id DESC LIMIT 1`)
	if err != nil {
		return nil, err
	}
	return []connection{
		{"cloudflare", state(len(accounts) > 0, expired)},
		{"backups", state(source != "" || storageErr != nil, storageErr != nil || run != "" && run != "done")},
		{"mail", state(mailErr != nil || st.SMTP.Configured() || st.Resend.Configured(), mailErr != nil || message == "failed")},
	}, nil
}

func lookup(at map[string]int) func(string) int {
	return func(key string) int {
		if i, ok := at[key]; ok {
			return i
		}
		return -1
	}
}

func (s *Server) loadPoints(ctx context.Context, now time.Time) ([]loadPoint, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT at, cpu, mem_used, mem_total, disk_used, disk_total FROM server_load WHERE at >= ? ORDER BY at`,
		now.Add(-keepLoad).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []loadPoint{}
	for rows.Next() {
		var p loadPoint
		if err := rows.Scan(&p.At, &p.CPU, &p.MemUsed, &p.MemTotal, &p.DiskUsed, &p.DiskTotal); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// dashboardEvents are things that failed and still are so, the newest first.
func (s *Server) dashboardEvents(ctx context.Context, now time.Time, names map[string]string) ([]dashboardEvent, error) {
	out := []dashboardEvent{}
	rows, err := s.db.R.QueryContext(ctx, `SELECT state, coalesce(finished_at, started_at) FROM backup_runs WHERE state != 'running' ORDER BY id DESC LIMIT 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var state string
		var at int64
		if err := rows.Scan(&state, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if state != "done" {
			out = append(out, dashboardEvent{Kind: "backup_failed", At: at})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The newest update, unless it was only a wrong password. Looked for in a month of the audit log.
	var result string
	var at int64
	err = s.db.R.QueryRowContext(ctx, `SELECT result, at FROM audit_log INDEXED BY audit_log_at_id
		WHERE at >= ? AND action = 'update.apply' AND details NOT LIKE '%"invalid_password"%'
		ORDER BY at DESC, id DESC LIMIT 1`, now.AddDate(0, -1, 0).UnixMilli()).Scan(&result, &at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if result == audit.Failed {
		out = append(out, dashboardEvent{Kind: "update_failed", At: at})
	}
	rows, err = s.db.R.QueryContext(ctx, `SELECT site_id, updated_at FROM site_sources WHERE last_error != ''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		e := dashboardEvent{Kind: "deploy_failed"}
		if err := rows.Scan(&e.SiteID, &e.At); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Forms have their own database, which may be out of order; the start page is not.
	if s.forms.Unavailable() == nil {
		list, err := s.forms.Summary(ctx)
		if err != nil {
			s.log.Warn("forms missing on the start page", "error", err)
		}
		for _, f := range list {
			if f.Failed > 0 {
				out = append(out, dashboardEvent{Kind: "forms_failed", SiteID: f.SiteID, Count: f.Failed})
			}
		}
	}
	kept := out[:0]
	for _, e := range out {
		if e.SiteID != "" {
			name, ok := names[e.SiteID]
			if !ok {
				continue
			}
			e.Name = name
		}
		kept = append(kept, e)
	}
	slices.SortStableFunc(kept, func(a, b dashboardEvent) int { return int(min(1, max(-1, b.At-a.At))) })
	return kept[:min(len(kept), dashboardEvents)], nil
}
