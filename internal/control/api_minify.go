package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// JobMinify enables or disables code minification for a site.
const JobMinify = "minify"

// minifyRun is the progress of one minification run of a site, kept in memory for whoever
// watches. Only the result is stored.
type minifyRun struct {
	steps   []publish.MinifyStep
	running bool
}

type minifyRuns struct {
	mu    sync.Mutex
	sites map[string]*minifyRun
}

func (r *minifyRuns) start(site string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sites == nil {
		r.sites = map[string]*minifyRun{}
	}
	r.sites[site] = &minifyRun{running: true}
}

func (r *minifyRuns) step(site string, s publish.MinifyStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sites[site].steps = append(r.sites[site].steps, s)
}

func (r *minifyRuns) end(site string, last *publish.MinifyStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.sites[site]
	if last != nil {
		if n := len(run.steps); n > 0 {
			last.Done, last.Total = run.steps[n-1].Done, run.steps[n-1].Total
		}
		run.steps = append(run.steps, *last)
	}
	run.running = false
}

// maxMinifySteps is the most lines of one answer; the next ones come with the next request.
const maxMinifySteps = 500

type minifyProgress struct {
	Steps   []publish.MinifyStep `json:"steps"`
	Next    int                  `json:"next"`
	Running bool                 `json:"running"`
}

func (r *minifyRuns) after(site string, n int) minifyProgress {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := minifyProgress{Steps: []publish.MinifyStep{}}
	run := r.sites[site]
	if run == nil {
		return out
	}
	if n > len(run.steps) { // of an earlier run
		n = 0
	}
	end := min(len(run.steps), n+maxMinifySteps)
	out.Steps = append(out.Steps, run.steps[n:end]...)
	out.Next, out.Running = end, run.running || end < len(run.steps)
	return out
}

type minifyPayload struct {
	SiteID     string   `json:"site_id"`
	Generation int64    `json:"generation"`
	Enabled    bool     `json:"enabled"`
	KeepFiles  []string `json:"keep_files"`
}

// maxMinifyChoices bounds what is stored with the job.
const maxMinifyChoices = 5000

type minifyRequest struct {
	Generation int64    `json:"generation"`
	Enabled    *bool    `json:"enabled"`
	KeepFiles  []string `json:"keep_files"`
}

func (s *Server) planSiteMinify(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	plan, err := s.pub.PlanMinify(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) setSiteMinify(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	var in minifyRequest
	if !readJSONLimit(w, r, &in, 2<<20) {
		return
	}
	if in.Generation <= 0 || in.Enabled == nil || len(in.KeepFiles) > maxMinifyChoices {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	for _, path := range in.KeepFiles {
		if !content.ValidURLPath(path) || path == "/" {
			writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
			return
		}
	}
	ix, gen, err := s.pub.CurrentIndex(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if ix == nil || gen != in.Generation {
		writeError(w, http.StatusConflict, "site.conflict", nil)
		return
	}
	_, err = s.jobs.Enqueue(r.Context(), JobMinify, "minify:"+id, minifyPayload{
		SiteID: id, Generation: in.Generation, Enabled: *in.Enabled, KeepFiles: in.KeepFiles,
	}, time.Time{})
	if err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.writePerfError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) siteMinifyProgress(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	writeJSON(w, http.StatusOK, s.minify.after(id, max(0, after)))
}

func (s *Server) minifyJob(ctx context.Context, raw json.RawMessage) error {
	var p minifyPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return nil
	}
	s.minify.start(p.SiteID)
	res, err := s.pub.SetMinify(ctx, p.SiteID, p.Generation, p.Enabled, p.KeepFiles,
		filepath.Join(s.cfg.DataDir, "control", "tmp"), func(st publish.MinifyStep) { s.minify.step(p.SiteID, st) })
	if err != nil {
		reason := "internal"
		var pe *publish.Error
		if errors.As(err, &pe) {
			reason = pe.Code
		}
		s.minify.end(p.SiteID, &publish.MinifyStep{Kind: "error", Reason: reason})
		return err
	}
	var b []byte
	if b, err = json.Marshal(res); err == nil {
		_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_minify_runs (site_id, finished_at, result) VALUES (?, ?, ?)
			ON CONFLICT(site_id) DO UPDATE SET finished_at = excluded.finished_at, result = excluded.result`,
			p.SiteID, time.Now().UnixMilli(), string(b))
	}
	s.minify.end(p.SiteID, nil)
	if err != nil {
		return err
	}
	s.log.Info("site minify changed", "site", p.SiteID, "enabled", res.Enabled, "files", res.Files,
		"before", res.BeforeBytes, "after", res.AfterBytes)
	return nil
}
