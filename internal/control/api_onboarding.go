package control

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// The first steps after an installation: whether the server has what ZeroStack needs, then e-mail,
// Cloudflare and backups. They are open from the creation of the administrator until the person is done
// or skips them, and can be opened again from the settings.

const onboardingSetting = "onboarding"

func (s *Server) onboardingRoutes() []route {
	return []route{
		{http.MethodPut, "/api/onboarding", true, s.putOnboarding},
		{http.MethodGet, "/api/onboarding/checks", true, s.getOnboardingChecks},
	}
}

// onboardingOpen is false for installations from before there were first steps.
func (s *Server) onboardingOpen(ctx context.Context) bool {
	var v string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, onboardingSetting).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.log.Error("cannot read the onboarding state", "error", err)
	}
	return v == "open"
}

func (s *Server) setOnboarding(ctx context.Context, open bool) error {
	v := "done"
	if open {
		v = "open"
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, onboardingSetting, v, time.Now().UnixMilli())
	return err
}

func (s *Server) putOnboarding(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Open *bool `json:"open"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Open == nil {
		writeError(w, http.StatusUnprocessableEntity, "request.invalid_form", nil)
		return
	}
	if err := s.setOnboarding(r.Context(), *in.Open); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"open": *in.Open})
}

// serverCheck is one thing the server should have. State says which text the panel shows.
type serverCheck struct {
	ID     string         `json:"id"`     // storage | origin | proxy | address | panel | preview
	Status string         `json:"status"` // ok | warn | bad
	State  string         `json:"state"`
	Params map[string]any `json:"params"`
	// Note is an optional second code for information that does not change the status
	// (for example Cloudflare SSL mode Full versus Full strict, or the one-level rule).
	Note string `json:"note,omitempty"`
}

const (
	diskPlenty = 2 << 30
	diskLow    = 512 << 20
)

func (s *Server) getOnboardingChecks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	run := []func(context.Context) serverCheck{s.checkStorage, s.checkOrigin, s.checkProxy, s.checkAddress, s.checkPanelHost}
	if s.cfg.PreviewHost != "" && s.cfg.PreviewHost != "off" {
		run = append(run, s.checkPreviewHost)
	}
	checks := make([]serverCheck, len(run))
	var wg sync.WaitGroup
	for i, f := range run {
		wg.Go(func() {
			checks[i] = f(ctx)
			if checks[i].Params == nil {
				checks[i].Params = map[string]any{}
			}
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

func (s *Server) checkStorage(context.Context) serverCheck {
	c := serverCheck{ID: "storage"}
	for _, dir := range []string{"control", "content"} {
		f, err := os.CreateTemp(filepath.Join(s.cfg.DataDir, dir), ".check-*")
		if err != nil {
			s.log.Error("data directory is not writable", "directory", dir, "error", err)
			c.Status, c.State, c.Params = "bad", "not_writable", map[string]any{"dir": dir}
			return c
		}
		f.Close()
		os.Remove(f.Name())
	}
	free, err := s.updateFreeDisk(s.cfg.DataDir)
	c.Params = map[string]any{"free": free}
	switch {
	case err != nil:
		c.Status, c.State, c.Params = "warn", "unknown", nil
	case free < diskLow:
		c.Status, c.State = "bad", "full"
	case free < diskPlenty:
		c.Status, c.State = "warn", "low"
	default:
		c.Status, c.State = "ok", "ok"
	}
	return c
}

// checkOrigin asks the process that serves the sites for a host it cannot know; any answer is good.
func (s *Server) checkOrigin(ctx context.Context) serverCheck {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c := serverCheck{ID: "origin", Status: "bad", State: "unreachable"}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.cfg.OriginUpstream+"/", nil)
	if err != nil {
		return c
	}
	req.Host = "check.invalid"
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	res, err := client.Do(req)
	if err != nil {
		s.log.Warn("origin does not answer", "error", err)
		return c
	}
	res.Body.Close()
	c.Status, c.State = "ok", "ok"
	return c
}

func (s *Server) checkProxy(ctx context.Context) serverCheck {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := serverCheck{ID: "proxy", Params: map[string]any{"name": s.provider.Name()}}
	if s.provider.Name() == "none" {
		c.Status, c.State = "warn", "none"
		return c
	}
	// A route that cannot exist: only whether the web server answers counts.
	if _, err := s.provider.Inspect(ctx, proxy.Route{Site: "s_check", Domains: []string{"check.invalid"}}); err != nil {
		s.log.Warn("web server does not answer", "proxy", s.provider.Name(), "error", err)
		c.Status, c.State = "bad", "unreachable"
		return c
	}
	c.Status, c.State = "ok", "ok"
	return c
}

func (s *Server) checkAddress(context.Context) serverCheck {
	if len(s.checker.PublicIPs) == 0 {
		return serverCheck{ID: "address", Status: "warn", State: "missing"}
	}
	list := ""
	for i, ip := range s.checker.PublicIPs {
		if i > 0 {
			list += ", "
		}
		list += ip.String()
	}
	return serverCheck{ID: "address", Status: "ok", State: "ok", Params: map[string]any{"ips": list}}
}

func (s *Server) checkPanelHost(ctx context.Context) serverCheck {
	return s.checkHost(ctx, "panel", s.cfg.PanelHost)
}

func (s *Server) checkPreviewHost(ctx context.Context) serverCheck {
	return s.checkHost(ctx, "preview", s.cfg.PreviewHost)
}

// checkHost looks at the DNS and, when the web server can be asked, the certificate of a name of the
// panel itself.
func (s *Server) checkHost(ctx context.Context, id, host string) serverCheck {
	st := s.checker.Check(ctx, host, "")
	c := serverCheck{ID: id, Status: "warn", Params: map[string]any{"host": host, "found": st.DNSDetail}}
	switch st.DNS {
	case proxy.DNSMissing:
		c.State = "no_dns"
	case proxy.DNSMismatch:
		c.State = "elsewhere"
	case proxy.DNSError:
		c.State = "unknown"
	case proxy.DNSProxied:
		switch st.Edge {
		case proxy.EdgeStateReady:
			// A visitor sees a valid Cloudflare edge certificate; the origin behind
			// Cloudflare does not have to present one for SSL mode Full.
			c.Status, c.State = "ok", "cloudflare_ready"
			if st.Origin != "" && st.Origin != proxy.OriginStateReady {
				c.Note = "cloudflare_origin"
			}
		case proxy.EdgeStateError:
			c.Status, c.State = "bad", "cloudflare_"+st.EdgeReason
			c.Params["zone"] = st.EdgeZone
			if st.EdgeDeep {
				c.Note = "cloudflare_two_level"
				if id == "preview" {
					if suggested, ok := previewhost.PreviewFor(s.cfg.PanelHost, st.EdgeZone); ok {
						c.Note = "cloudflare_two_level_preview"
						c.Params["suggested"] = suggested
					}
				}
			}
		default:
			c.State = "no_certificate"
		}
	default:
		switch st.TLS {
		case proxy.TLSPending, proxy.TLSError:
			c.State = "no_certificate"
		default:
			c.Status, c.State = "ok", "ok"
		}
	}
	return c
}
