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

	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

// JobImages converts a site's images to WebP.
const JobImages = "images"

// imageRun is the progress of the conversion of one site, kept in memory for whoever watches. Only
// the result is stored.
type imageRun struct {
	steps   []publish.ImageStep
	running bool
	cancel  context.CancelFunc
}

type imageRuns struct {
	mu    sync.Mutex
	sites map[string]*imageRun
}

func (r *imageRuns) start(site string, cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sites == nil {
		r.sites = map[string]*imageRun{}
	}
	r.sites[site] = &imageRun{running: true, cancel: cancel}
}

func (r *imageRuns) step(site string, s publish.ImageStep) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sites[site].steps = append(r.sites[site].steps, s)
}

func (r *imageRuns) end(site string, last *publish.ImageStep) {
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

func (r *imageRuns) stop(site string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.sites[site]
	if run == nil || !run.running {
		return false
	}
	run.cancel()
	return true
}

// maxImageSteps is the most lines of one answer; the next ones come with the next request.
const maxImageSteps = 500

type imageProgress struct {
	Steps   []publish.ImageStep `json:"steps"`
	Next    int                 `json:"next"`
	Running bool                `json:"running"`
}

func (r *imageRuns) after(site string, n int) imageProgress {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := imageProgress{Steps: []publish.ImageStep{}}
	run := r.sites[site]
	if run == nil {
		return out
	}
	if n > len(run.steps) { // of an earlier run
		n = 0
	}
	end := min(len(run.steps), n+maxImageSteps)
	out.Steps = append(out.Steps, run.steps[n:end]...)
	out.Next, out.Running = end, run.running || end < len(run.steps)
	return out
}

type imagesPayload struct {
	SiteID string               `json:"site_id"`
	Choice publish.ImagesChoice `json:"choice"`
}

// maxImageChoices bounds what is stored with the job.
const maxImageChoices = 5000

func (s *Server) imagesStateVersion(ctx context.Context, siteID string, generation int64) (string, error) {
	active, err := s.activeSiteJob(ctx, JobImages, siteID)
	if err != nil {
		return "", err
	}
	return revision.Of(struct {
		Generation int64 `json:"generation"`
		Active     any   `json:"active"`
	}{generation, active}), nil
}

func (s *Server) currentImagesPlan(ctx context.Context, siteID string) (publish.ImagesPlan, error) {
	plan, err := s.pub.PlanImages(ctx, siteID)
	if err != nil {
		return plan, err
	}
	plan.Version, err = s.imagesStateVersion(ctx, siteID, plan.Generation)
	return plan, err
}

func (s *Server) planSiteImages(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	plan, err := s.currentImagesPlan(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) convertSiteImages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	var in struct {
		publish.ImagesChoice
		Version string `json:"version"`
	}
	if !readJSONLimit(w, r, &in, 2<<20) {
		return
	}
	choice := in.ImagesChoice
	// Only what was shown is changed: the plan's generation and version are part of the answer.
	if choice.Generation <= 0 || len(choice.KeepImages)+len(choice.KeepFiles) > maxImageChoices {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	ix, gen, err := s.pub.CurrentIndex(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if ix == nil {
		writeError(w, http.StatusConflict, "site.conflict", nil)
		return
	}
	curVersion, err := s.imagesStateVersion(r.Context(), id, gen)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if in.Version == "" || in.Version != curVersion || choice.Generation != gen {
		plan, perr := s.currentImagesPlan(r.Context(), id)
		if perr != nil {
			s.writeDomainError(w, r, perr)
			return
		}
		writeConflict(w, plan)
		return
	}
	if err := s.clearQuarantine(r.Context(), JobImages, id); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	_, err = s.jobs.EnqueueExclusive(r.Context(), JobImages, "images:"+id, imagesPayload{SiteID: id, Choice: choice}, time.Time{})
	if err != nil {
		if errors.Is(err, jobs.ErrDuplicate) {
			plan, perr := s.currentImagesPlan(r.Context(), id)
			if perr != nil {
				s.writeDomainError(w, r, perr)
				return
			}
			writeConflict(w, plan)
			return
		}
		s.audited(r, "site.images", id, err, nil)
		s.writePerfError(w, r, err)
		return
	}
	s.audited(r, "site.images", id, nil, map[string]any{"kept_images": len(choice.KeepImages), "kept_files": len(choice.KeepFiles)})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) stopSiteImages(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": s.images.stop(r.PathValue("id"))})
}

func (s *Server) siteImagesProgress(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.pub.Get(r.Context(), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	writeJSON(w, http.StatusOK, s.images.after(id, max(0, after)))
}

func (s *Server) imagesJob(ctx context.Context, raw json.RawMessage) error {
	var p imagesPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.SiteID == "" {
		return nil
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	s.images.start(p.SiteID, cancel)
	res, err := s.pub.ConvertImages(run, p.SiteID, filepath.Join(s.cfg.DataDir, "control", "tmp"), p.Choice, func(st publish.ImageStep) { s.images.step(p.SiteID, st) })
	if run.Err() != nil && ctx.Err() == nil { // by hand; nothing was published
		s.images.end(p.SiteID, &publish.ImageStep{Kind: "stopped"})
		return nil
	}
	if err == nil {
		var b []byte
		if b, err = json.Marshal(res); err == nil {
			_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_image_runs (site_id, finished_at, result) VALUES (?, ?, ?)
				ON CONFLICT(site_id) DO UPDATE SET finished_at = excluded.finished_at, result = excluded.result`,
				p.SiteID, time.Now().UnixMilli(), string(b))
		}
	}
	if err != nil {
		reason := errorCode(err)
		s.images.end(p.SiteID, &publish.ImageStep{Kind: "error", Reason: reason})
		return err
	}
	s.images.end(p.SiteID, nil)
	s.log.Info("site images converted", "site", p.SiteID, "images", res.Converted, "before", res.Before, "after", res.After)
	return nil
}
