// Package origin is the public static server. It answers GET and HEAD for every published
// site from the publication manifest and the read-only content store. It never touches the
// database and keeps serving its last valid manifest whatever happens to the control plane.
package origin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

type counters struct {
	total, s2xx, s3xx, s4xx, s5xx atomic.Uint64
}

func (c *counters) add(status int) {
	c.total.Add(1)
	switch {
	case status >= 500:
		c.s5xx.Add(1)
	case status >= 400:
		c.s4xx.Add(1)
	case status >= 300:
		c.s3xx.Add(1)
	default:
		c.s2xx.Add(1)
	}
}

// statusWriter records the status code while keeping io.ReaderFrom (sendfile) available.
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
	site   *traffic // set by the handler when the request is for a site and counts
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	var n int64
	var err error
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err = rf.ReadFrom(r)
	} else {
		n, err = io.Copy(w.ResponseWriter, r)
	}
	w.bytes += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Server runs the origin.
type Server struct {
	cfg        *config.Config
	log        *slog.Logger
	h          *Handler
	contentDir string
	reloadMu   sync.Mutex // serializes Reload and DropCache
	lastStat   os.FileInfo
	badSerial  string
	run        string // names this start, for the traffic counters
	active     *inflight
	open       openConns

	// Takeovers announces a newer release that takes the place of this process. May be nil.
	Takeovers <-chan Takeover
	// listener is an optional already-open socket for the site traffic, used by tests
	// that bind :0 and hand the socket over open. When nil, Run listens on cfg.OriginAddr.
	listener net.Listener
}

// New prepares an origin for cfg. The content directory may not exist yet; origin then
// serves 404 until a manifest appears.
func New(cfg *config.Config, log *slog.Logger) (*Server, error) {
	cats, err := i18n.Load()
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, log: log, contentDir: filepath.Join(cfg.DataDir, "content"), active: newInflight(), run: newRun()}
	s.h = &Handler{pages: newPages(cats), log: log}
	return s, nil
}

// Handler exposes the request handler (for tests and benchmarks).
func (s *Server) Handler() http.Handler { return s.wrap(s.h) }

func (s *Server) wrap(next http.Handler) http.Handler {
	sample := s.cfg.OriginAccessLogSample
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer s.active.begin().Add(-1)
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		s.h.counts.add(sw.status)
		if sw.site != nil {
			sw.site.add(sw.status, sw.bytes)
		}
		if sample > 0 && rand.Float64() < sample {
			s.log.Info("request", "method", r.Method, "host", r.Host, "path", r.URL.Path,
				"status", sw.status, "duration_ms", time.Since(start).Milliseconds())
		}
	})
}

// Reload reads the manifest if it changed (or force is set) and swaps the snapshot.
// Problems are logged; the previous snapshot stays in service.
func (s *Server) Reload(force bool) { s.reload(force, false) }

// DropCache reloads the current manifest and discards the cached site indexes, so the next
// requests load them from disk again (used by the local load test cold pass).
func (s *Server) DropCache() { s.reload(true, true) }

func (s *Server) reload(force, dropIndexCache bool) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	path := filepath.Join(s.contentDir, manifest.FileName)
	st, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) || s.lastStat != nil {
			s.log.Warn("manifest unavailable; keeping current state", "error", err)
		}
		s.lastStat = nil
		return
	}
	if !force && !dropIndexCache && s.lastStat != nil && os.SameFile(st, s.lastStat) &&
		st.ModTime().Equal(s.lastStat.ModTime()) && st.Size() == s.lastStat.Size() {
		return
	}
	s.lastStat = st
	if s.h.files == nil {
		r, err := content.OpenReader(s.contentDir)
		if err != nil {
			s.log.Error("content directory unavailable", "error", err)
			s.lastStat = nil
			return
		}
		s.h.files = r
	}
	m, err := manifest.Read(path)
	if err != nil {
		key := st.ModTime().String() + "/" + err.Error()
		if key != s.badSerial {
			s.log.Error("invalid manifest ignored; keeping current state", "error", err)
			s.badSerial = key
		}
		return
	}
	prev := s.h.snap.Load()
	cached := prev
	if dropIndexCache {
		cached = nil
	}
	snap := buildSnapshot(cached, m, s.h.files, s.log)
	keepTraffic(prev, snap)
	s.h.snap.Store(snap)
	s.log.Info("manifest loaded", "serial", snap.serial, "sites", snap.sites, "hosts", len(snap.hosts))
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	s.Reload(true)
	if s.h.snap.Load() == nil {
		s.log.Warn("no valid manifest yet: every request gets 404 until one is published")
	}

	socket := s.listener
	if socket == nil {
		var err error
		socket, err = listen(s.cfg.OriginAddr)
		if err != nil {
			return err
		}
	}
	ln, err := newGate(socket)
	if err != nil {
		return err
	}
	errc := make(chan error, 4)
	start := func(ln *gate) (srv, admin *http.Server) {
		srv = &http.Server{
			Handler:           s.Handler(),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			// Origin's peer is the reverse proxy, which handles slow internet clients;
			// the limit only stops a stuck proxy connection from living forever.
			WriteTimeout:   10 * time.Minute,
			IdleTimeout:    120 * time.Second,
			MaxHeaderBytes: 16 << 10,
			ErrorLog:       slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
			BaseContext:    func(net.Listener) context.Context { return ctx },
			ConnState:      s.open.hook,
		}
		admin = &http.Server{
			Addr:              s.cfg.OriginAdminAddr,
			Handler:           s.adminHandler(),
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      10 * time.Second,
		}
		s.log.Info("origin listening", "addr", s.cfg.OriginAddr, "admin", s.cfg.OriginAdminAddr)
		go func() { errc <- srv.Serve(ln) }()
		go func() { errc <- admin.ListenAndServe() }()
		return srv, admin
	}
	srv, admin := start(ln)

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	tick := time.NewTicker(s.cfg.OriginReload)
	defer tick.Stop()

	for {
		select {
		case err := <-errc:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
		case <-tick.C:
			s.Reload(false)
		case <-hup:
			s.log.Info("SIGHUP: reloading manifest")
			s.Reload(true)
		case next := <-s.Takeovers:
			s.log.Info("handing over to a new version")
			again, err := s.handOver(ctx, ln, srv, admin, next)
			if err != nil {
				if ctx.Err() != nil {
					continue
				}
				return err
			}
			if ln, err = newGate(again); err != nil {
				return err
			}
			srv, admin = start(ln)
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownIn)
			defer cancel()
			s.log.Info("origin shutting down")
			_ = admin.Shutdown(sctx)
			err := srv.Shutdown(sctx)
			if s.h.files != nil {
				s.h.files.Close()
			}
			return err
		}
	}
}

func (s *Server) adminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		snap := s.h.snap.Load()
		body := map[string]any{"status": "ok", "version": buildinfo.Version}
		if snap == nil {
			body["status"] = "no_manifest"
		} else {
			body["serial"], body["sites"], body["hosts"] = snap.serial, snap.sites, len(snap.hosts)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		c := &s.h.counts
		cpu, rss := processStats()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"requests_total": c.total.Load(), "responses_2xx": c.s2xx.Load(), "responses_3xx": c.s3xx.Load(),
			"responses_4xx": c.s4xx.Load(), "responses_5xx": c.s5xx.Load(),
			"cpu_seconds": cpu, "rss_bytes": rss,
		})
	})
	mux.HandleFunc("GET /traffic", s.serveTraffic)
	mux.HandleFunc("POST /cache/drop", func(w http.ResponseWriter, _ *http.Request) {
		s.DropCache()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"dropped": true})
	})
	return mux
}

// AdminHandler exposes the internal health/metrics listener handler (tests and tooling).
func (s *Server) AdminHandler() http.Handler { return s.adminHandler() }
