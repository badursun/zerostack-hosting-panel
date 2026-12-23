package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/loadtest"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// recoverInterruptedLoadtests marks rows that were left 'running' by a previous process as
// failed. Without this, the recovered job would find the row no longer 'queued', exit without
// clearing it, and every later load test would fail with loadtest.busy forever.
func (s *Server) recoverInterruptedLoadtests(ctx context.Context) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE site_loadtests SET state = 'failed', finished_at = ?, error = 'loadtest.interrupted'
		WHERE state = 'running'`, time.Now().UnixMilli())
	return err
}

// P8 performance endpoints and jobs.
const (
	JobAnalyze = "analyze"
	// JobAnalyzeDue queues JobAnalyze for sites published since their last one.
	JobAnalyzeDue = "analyze_due"
	JobOptimize   = "optimize"
	JobLoadtest   = "loadtest"

	loadtestMinInterval = 60 * time.Second
)

func (s *Server) perfRoutes() []route {
	return []route{
		{http.MethodGet, "/api/sites/{id}/performance", true, s.getSitePerformance},
		{http.MethodPost, "/api/sites/{id}/analyze", true, s.analyzeSite},
		{http.MethodPost, "/api/sites/{id}/optimize", true, s.optimizeSite},
		{http.MethodPost, "/api/sites/{id}/loadtest", true, s.loadtestSite},
		{http.MethodGet, "/api/sites/{id}/images/plan", true, s.planSiteImages},
		{http.MethodPost, "/api/sites/{id}/images", true, s.convertSiteImages},
		{http.MethodPost, "/api/sites/{id}/images/stop", true, s.stopSiteImages},
		{http.MethodGet, "/api/sites/{id}/images/progress", true, s.siteImagesProgress},
		{http.MethodGet, "/api/sites/{id}/minify/plan", true, s.planSiteMinify},
		{http.MethodPut, "/api/sites/{id}/minify", true, s.setSiteMinify},
		{http.MethodGet, "/api/sites/{id}/minify/progress", true, s.siteMinifyProgress},
	}
}

type perfPayload struct {
	SiteID string `json:"site_id"`
}

func (s *Server) writePerfError(w http.ResponseWriter, r *http.Request, err error) {
	if s.writeDiskFull(w, r, err) {
		return
	}
	var pe *publish.Error
	if errors.As(err, &pe) {
		status := http.StatusUnprocessableEntity
		switch pe.Code {
		case "loadtest.busy":
			status = http.StatusConflict
		case "loadtest.too_soon":
			status = http.StatusTooManyRequests
			if v, ok := pe.Params["retry_after"].(int); ok {
				w.Header().Set("Retry-After", strconv.Itoa(v))
			}
		}
		writeError(w, status, pe.Code, pe.Params)
		return
	}
	s.writeDomainError(w, r, err)
}

func perfRefusal(code string, params map[string]any) error {
	return &publish.Error{Code: code, Params: params}
}

func (s *Server) analyzeSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if err := s.clearQuarantine(r.Context(), JobAnalyze, id); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	_, err := s.jobs.Enqueue(r.Context(), JobAnalyze, "analyze:"+id, perfPayload{SiteID: id}, time.Time{})
	if err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.audited(r, "site.analyze", id, err, nil)
		s.writePerfError(w, r, err)
		return
	}
	s.audited(r, "site.analyze", id, nil, nil)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) analyzeJob(ctx context.Context, raw json.RawMessage) error {
	var p perfPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return nil
	}
	res, err := s.pub.Analyze(ctx, p.SiteID)
	if errors.Is(err, publish.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.saveAnalysis(ctx, p.SiteID, res)
}

// saveAnalysis stores the latest analysis of a site. The job is marked done only after it returns, so
// the result is there before the job stops showing as running.
func (s *Server) saveAnalysis(ctx context.Context, siteID string, res publish.Analysis) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_analysis (site_id, analyzed_at, result) VALUES (?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET analyzed_at = excluded.analyzed_at, result = excluded.result`,
		siteID, time.Now().UnixMilli(), string(b))
	return err
}

// analyzeDueJob analyzes sites that were published since their last analysis, so that the file map and
// the advice are there without asking. A few at a time: it reads every image.
func (s *Server) analyzeDueJob(ctx context.Context, _ json.RawMessage) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT s.id FROM sites s LEFT JOIN site_analysis a ON a.site_id = s.id
		WHERE s.deleted_at IS NULL AND s.current_generation > 0
		  AND (a.result IS NULL OR coalesce(json_extract(a.result, '$.generation'), 0) <> s.current_generation)
		  AND NOT EXISTS (SELECT 1 FROM job_quarantine q WHERE q.kind = 'analyze' AND q.site_id = s.id
			AND q.quarantined_at IS NOT NULL AND q.generation = s.current_generation)
		ORDER BY s.updated_at DESC LIMIT 20`)
	if err != nil {
		return err
	}
	var due []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		due = append(due, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range due {
		if _, err := s.jobs.Enqueue(ctx, JobAnalyze, "analyze:"+id, perfPayload{SiteID: id}, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
			return err
		}
	}
	return nil
}

func (s *Server) optimizeSite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if err := s.clearQuarantine(r.Context(), JobOptimize, id); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	_, err := s.jobs.Enqueue(r.Context(), JobOptimize, "optimize:"+id, perfPayload{SiteID: id}, time.Time{})
	if err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.audited(r, "site.optimize", id, err, nil)
		s.writePerfError(w, r, err)
		return
	}
	s.audited(r, "site.optimize", id, nil, nil)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) optimizeJob(ctx context.Context, raw json.RawMessage) error {
	var p perfPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return nil
	}
	res, err := s.pub.Optimize(ctx, p.SiteID)
	if errors.Is(err, publish.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_optimizations (site_id, optimized_at, result) VALUES (?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET optimized_at = excluded.optimized_at, result = excluded.result`,
		p.SiteID, time.Now().UnixMilli(), string(b))
	if err == nil {
		s.log.Info("site optimized", "site", p.SiteID, "files", res.Files, "before", res.BeforeTransferBytes, "after", res.AfterTransferBytes)
	}
	return err
}

type loadtestInput struct {
	Preset      string `json:"preset"`
	Requests    int    `json:"requests"`
	Concurrency int    `json:"concurrency"`
	MaxSeconds  int    `json:"max_seconds"`
}

func resolveLoadtestInput(in loadtestInput) (loadtestInput, error) {
	out := loadtestInput{}
	presetName := strings.ToLower(strings.TrimSpace(in.Preset))
	if presetName == "" {
		presetName = "light"
	}
	preset, ok := loadtest.LookupPreset(presetName)
	if !ok {
		return out, perfRefusal("loadtest.invalid_preset", map[string]any{"preset": in.Preset})
	}
	out.Preset = preset.Name
	out.Requests, out.Concurrency, out.MaxSeconds = preset.Requests, preset.Concurrency, preset.MaxSeconds
	if in.Requests != 0 {
		out.Requests = in.Requests
	}
	if in.Concurrency != 0 {
		out.Concurrency = in.Concurrency
	}
	if in.MaxSeconds != 0 {
		out.MaxSeconds = in.MaxSeconds
	}
	if out.Requests < 1 || out.Requests > loadtest.MaxRequests ||
		out.Concurrency < 1 || out.Concurrency > loadtest.MaxConcurrency ||
		out.MaxSeconds < 1 || out.MaxSeconds > loadtest.MaxSeconds {
		return out, perfRefusal("loadtest.limits", map[string]any{"max_requests": loadtest.MaxRequests,
			"max_concurrency": loadtest.MaxConcurrency, "max_seconds": loadtest.MaxSeconds})
	}
	return out, nil
}

type loadtestPayload struct {
	SiteID      string `json:"site_id"`
	Preset      string `json:"preset"`
	Requests    int    `json:"requests"`
	Concurrency int    `json:"concurrency"`
	MaxSeconds  int    `json:"max_seconds"`
}

func (s *Server) loadtestSite(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	var in loadtestInput
	if r.ContentLength != 0 {
		if !readJSON(w, r, &in) {
			return
		}
	}
	resolved, err := resolveLoadtestInput(in)
	if err != nil {
		s.audited(r, "site.loadtest", id, err, nil)
		s.writePerfError(w, r, err)
		return
	}
	if err := s.clearQuarantine(r.Context(), JobLoadtest, id); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	nowMs := time.Now().UnixMilli()
	err = s.db.Tx(r.Context(), func(tx *sql.Tx) error {
		var busy int
		if err := tx.QueryRowContext(r.Context(), `SELECT count(*) FROM site_loadtests WHERE state IN ('queued', 'running')`).Scan(&busy); err != nil {
			return err
		}
		if busy > 0 {
			return perfRefusal("loadtest.busy", nil)
		}
		var state string
		var lastStart sql.NullInt64
		err := tx.QueryRowContext(r.Context(), `SELECT state, started_at FROM site_loadtests WHERE site_id = ?`, id).Scan(&state, &lastStart)
		switch {
		case err == nil:
			if lastStart.Valid && nowMs-lastStart.Int64 < loadtestMinInterval.Milliseconds() {
				wait := int(math.Ceil(float64(loadtestMinInterval.Milliseconds()-(nowMs-lastStart.Int64)) / 1000))
				if wait < 1 {
					wait = 1
				}
				return perfRefusal("loadtest.too_soon", map[string]any{"retry_after": wait})
			}
		case errors.Is(err, sql.ErrNoRows):
		default:
			return err
		}
		_, err = tx.ExecContext(r.Context(), `INSERT INTO site_loadtests
			(site_id, state, preset, requests, concurrency, max_seconds, queued_at, started_at, finished_at, result, error)
			VALUES (?, 'queued', ?, ?, ?, ?, ?, NULL, NULL, '', '')
			ON CONFLICT(site_id) DO UPDATE SET state = 'queued', preset = excluded.preset, requests = excluded.requests,
				concurrency = excluded.concurrency, max_seconds = excluded.max_seconds, queued_at = excluded.queued_at,
				started_at = NULL, finished_at = NULL, result = '', error = ''`,
			id, resolved.Preset, resolved.Requests, resolved.Concurrency, resolved.MaxSeconds, nowMs)
		return err
	})
	if err != nil {
		s.audited(r, "site.loadtest", id, err, nil)
		s.writePerfError(w, r, err)
		return
	}
	payload := loadtestPayload{SiteID: id, Preset: resolved.Preset, Requests: resolved.Requests,
		Concurrency: resolved.Concurrency, MaxSeconds: resolved.MaxSeconds}
	if _, err := s.jobs.Enqueue(r.Context(), JobLoadtest, "loadtest:"+id, payload, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		_, _ = s.db.W.ExecContext(context.WithoutCancel(r.Context()), `UPDATE site_loadtests SET state = 'failed', finished_at = ?, error = 'loadtest.queue_failed' WHERE site_id = ?`,
			time.Now().UnixMilli(), id)
		s.audited(r, "site.loadtest", id, err, nil)
		s.writePerfError(w, r, err)
		return
	}
	s.audited(r, "site.loadtest", id, nil, map[string]any{"preset": resolved.Preset, "requests": resolved.Requests,
		"concurrency": resolved.Concurrency, "max_seconds": resolved.MaxSeconds})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) originAdmin() *loadtest.Admin {
	base := strings.TrimSuffix(strings.TrimSpace(s.cfg.OriginAdminURL), "/")
	if base == "" && s.cfg.OriginAdminAddr != "" {
		base = "http://" + s.cfg.OriginAdminAddr
	}
	if base == "" {
		return nil
	}
	return &loadtest.Admin{BaseURL: base}
}

func (s *Server) loadtestJob(ctx context.Context, raw json.RawMessage) error {
	var p loadtestPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return nil
	}
	bg := context.WithoutCancel(ctx)
	started := time.Now().UnixMilli()
	res, err := s.db.W.ExecContext(ctx, `UPDATE site_loadtests SET state = 'running', started_at = ?, finished_at = NULL, error = ''
		WHERE site_id = ? AND state = 'queued'`, started, p.SiteID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	markFailed := func(code string, cause error) error {
		if cause != nil {
			s.log.Warn("loadtest failed", "site", p.SiteID, "code", code, "error", cause.Error())
		}
		_, _ = s.db.W.ExecContext(bg, `UPDATE site_loadtests SET state = 'failed', finished_at = ?, error = ?
			WHERE site_id = ? AND state = 'running'`, time.Now().UnixMilli(), code, p.SiteID)
		return nil
	}
	site, err := s.pub.Get(ctx, p.SiteID)
	if err != nil {
		if errors.Is(err, publish.ErrNotFound) {
			return markFailed("loadtest.site_missing", nil)
		}
		return markFailed("loadtest.internal", err)
	}
	ix, _, err := s.pub.CurrentIndex(ctx, p.SiteID)
	if err != nil || ix == nil {
		return markFailed("loadtest.no_content", err)
	}
	candidates := buildLoadtestCandidates(site, ix)
	if len(candidates) == 0 {
		return markFailed("loadtest.no_content", nil)
	}
	admin := s.originAdmin()
	var origin loadtest.OriginStats
	dropped := false
	if admin != nil {
		cpuStart, rssStart, err := admin.ProcessStats(ctx)
		if err != nil {
			return markFailed("loadtest.origin_unreachable", err)
		}
		if err := admin.DropCache(ctx); err != nil {
			return markFailed("loadtest.cache_drop_failed", err)
		}
		dropped = true
		origin.Available = true
		origin.CPUStart, origin.RSSStart = cpuStart, rssStart
	}
	token, err := s.pub.ProbeToken(ctx)
	if err != nil {
		return markFailed("loadtest.internal", err)
	}
	opts := loadtest.Options{Upstream: s.cfg.OriginUpstream, Host: site.PrimaryDomain(), ProbeToken: token,
		Requests: p.Requests, Concurrency: p.Concurrency, MaxSeconds: p.MaxSeconds}
	out, runErr := loadtest.Run(ctx, opts, candidates)
	if runErr != nil {
		return markFailed("loadtest.failed", runErr)
	}
	if admin != nil && origin.Available {
		if cpuEnd, rssEnd, err := admin.ProcessStats(bg); err == nil {
			origin.CPUEnd, origin.RSSEnd = cpuEnd, rssEnd
			origin.CPUSeconds = math.Round((cpuEnd-origin.CPUStart)*1000) / 1000
			if origin.CPUSeconds < 0 {
				origin.CPUSeconds = 0
			}
			origin.RSSDeltaBytes = rssEnd - origin.RSSStart
		}
	}
	out.Origin = origin
	out.CacheDropped = dropped
	b, err := json.Marshal(out)
	if err != nil {
		return markFailed("loadtest.internal", err)
	}
	if _, err := s.db.W.ExecContext(bg, `UPDATE site_loadtests SET state = 'done', finished_at = ?, result = ?, error = ''
		WHERE site_id = ? AND state = 'running'`, time.Now().UnixMilli(), string(b), p.SiteID); err != nil {
		return err
	}
	s.log.Info("loadtest done", "site", p.SiteID, "requests", out.Overall.Count, "errors", out.Overall.Errors,
		"p95_ms", out.Overall.P95MS, "duration_ms", out.DurationMS)
	return nil
}

func buildLoadtestCandidates(site publish.Site, ix *content.Index) []loadtest.Candidate {
	var html, assets []string
	for pth, e := range ix.Files {
		if strings.HasPrefix(e.Type, "text/html") {
			html = append(html, pth)
		} else {
			assets = append(assets, pth)
		}
	}
	slices.Sort(html)
	slices.SortFunc(assets, func(a, b string) int {
		if ix.Files[a].Size != ix.Files[b].Size {
			if ix.Files[a].Size > ix.Files[b].Size {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	if i := slices.Index(html, "/index.html"); i > 0 {
		html = append([]string{"/index.html"}, append(html[:i], html[i+1:]...)...)
	}
	html = html[:min(len(html), 10)]
	assets = assets[:min(len(assets), 20)]
	var out []loadtest.Candidate
	seen := map[string]bool{}
	for _, pth := range append(html, assets...) {
		if seen[pth] {
			continue
		}
		seen[pth] = true
		e := ix.Files[pth]
		c := loadtest.Candidate{Path: pth, ETag: e.ServedETag()}
		enc := e.ServedEnc()
		if enc[content.EncBrotli] > 0 {
			c.BR = true
			c.BRTag = e.ServedEncodedETag(content.EncBrotli)
		}
		if enc[content.EncGzip] > 0 {
			c.GZ = true
			c.GZTag = e.ServedEncodedETag(content.EncGzip)
		}
		out = append(out, c)
	}
	return out
}

type performanceView struct {
	Analysis      *analysisView     `json:"analysis"`
	Optimization  *optimizationView `json:"optimization"`
	Loadtest      *loadtestView     `json:"loadtest"`
	Images        *imagesView       `json:"images"`
	Minify        *minifyView       `json:"minify"`
	MinifyEnabled bool              `json:"minify_enabled"`
	Pending       map[string]bool   `json:"pending"`
	// Failed: the last run of the job gave up, so an older result shown beside it is not its answer.
	Failed      map[string]bool `json:"failed"`
	Quarantined map[string]bool `json:"quarantined"`
}

type minifyView struct {
	FinishedAt int64                `json:"finished_at"`
	Result     publish.MinifyResult `json:"result"`
}

type imagesView struct {
	FinishedAt int64                `json:"finished_at"`
	Result     publish.ImagesResult `json:"result"`
}

type analysisView struct {
	AnalyzedAt int64            `json:"analyzed_at"`
	Result     publish.Analysis `json:"result"`
}

type optimizationView struct {
	OptimizedAt int64                  `json:"optimized_at"`
	Result      publish.OptimizeResult `json:"result"`
}

type loadtestView struct {
	State       string           `json:"state"`
	Preset      string           `json:"preset"`
	Requests    int              `json:"requests"`
	Concurrency int              `json:"concurrency"`
	MaxSeconds  int              `json:"max_seconds"`
	QueuedAt    int64            `json:"queued_at"`
	StartedAt   *int64           `json:"started_at,omitempty"`
	FinishedAt  *int64           `json:"finished_at,omitempty"`
	Result      *loadtest.Result `json:"result,omitempty"`
	Error       string           `json:"error,omitempty"`
}

func (s *Server) getSitePerformance(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := s.pub.Get(ctx, id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	view := performanceView{Pending: map[string]bool{}, Failed: map[string]bool{}, Quarantined: map[string]bool{}}
	// The jobs before their results: one that ends in between then shows as running, and the panel asks
	// again. The other way round it would show neither.
	needle := `%"site_id":"` + id + `"%`
	for _, kind := range []string{JobAnalyze, JobOptimize, JobLoadtest, JobImages, JobMinify} {
		var state string
		err := s.db.R.QueryRowContext(ctx, `SELECT state FROM jobs WHERE kind = ? AND payload LIKE ? ORDER BY id DESC LIMIT 1`, kind, needle).Scan(&state)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.writeDomainError(w, r, err)
			return
		}
		view.Pending[kind] = state == "queued" || state == "running"
		view.Failed[kind] = state == "failed"
	}
	var qerr error
	view.Quarantined, qerr = s.quarantinedKinds(ctx, id)
	if qerr != nil {
		s.writeDomainError(w, r, qerr)
		return
	}
	var at int64
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT analyzed_at, result FROM site_analysis WHERE site_id = ?`, id).Scan(&at, &raw)
	if err == nil {
		var a publish.Analysis
		if uerr := json.Unmarshal([]byte(raw), &a); uerr != nil {
			s.writeDomainError(w, r, uerr)
			return
		}
		// Results of older versions have no file map.
		if a.Kinds == nil {
			a.Kinds, a.HeaviestPages, a.Unnamed = []publish.FileKind{}, []publish.PageWeight{}, []publish.AssetRef{}
		}
		view.Analysis = &analysisView{AnalyzedAt: at, Result: a}
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.writeDomainError(w, r, err)
		return
	}
	err = s.db.R.QueryRowContext(ctx, `SELECT optimized_at, result FROM site_optimizations WHERE site_id = ?`, id).Scan(&at, &raw)
	if err == nil {
		var o publish.OptimizeResult
		if uerr := json.Unmarshal([]byte(raw), &o); uerr != nil {
			s.writeDomainError(w, r, uerr)
			return
		}
		view.Optimization = &optimizationView{OptimizedAt: at, Result: o}
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.writeDomainError(w, r, err)
		return
	}
	err = s.db.R.QueryRowContext(ctx, `SELECT finished_at, result FROM site_image_runs WHERE site_id = ?`, id).Scan(&at, &raw)
	if err == nil {
		var res publish.ImagesResult
		if uerr := json.Unmarshal([]byte(raw), &res); uerr != nil {
			s.writeDomainError(w, r, uerr)
			return
		}
		view.Images = &imagesView{FinishedAt: at, Result: res}
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.writeDomainError(w, r, err)
		return
	}
	if view.MinifyEnabled, err = s.pub.MinifyEnabled(ctx, id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	err = s.db.R.QueryRowContext(ctx, `SELECT finished_at, result FROM site_minify_runs WHERE site_id = ?`, id).Scan(&at, &raw)
	if err == nil {
		var res publish.MinifyResult
		if uerr := json.Unmarshal([]byte(raw), &res); uerr != nil {
			s.writeDomainError(w, r, uerr)
			return
		}
		if res.Skipped == nil {
			res.Skipped = map[string]int{}
		}
		view.Minify = &minifyView{FinishedAt: at, Result: res}
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.writeDomainError(w, r, err)
		return
	}
	var lv loadtestView
	var started, finished sql.NullInt64
	var result string
	err = s.db.R.QueryRowContext(ctx, `SELECT state, preset, requests, concurrency, max_seconds, queued_at, started_at, finished_at, result, error
		FROM site_loadtests WHERE site_id = ?`, id).Scan(&lv.State, &lv.Preset, &lv.Requests, &lv.Concurrency, &lv.MaxSeconds,
		&lv.QueuedAt, &started, &finished, &result, &lv.Error)
	if err == nil {
		if started.Valid {
			v := started.Int64
			lv.StartedAt = &v
		}
		if finished.Valid {
			v := finished.Int64
			lv.FinishedAt = &v
		}
		if result != "" {
			var lr loadtest.Result
			if uerr := json.Unmarshal([]byte(result), &lr); uerr == nil {
				lv.Result = &lr
			}
		}
		view.Loadtest = &lv
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
