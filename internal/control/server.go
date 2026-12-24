// Package control is the control-plane HTTP server: panel UI and API, reachable only on the
// panel host. Every state-changing request needs a strict Origin; authenticated ones also
// need the session's CSRF token.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/agent/session"
	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/netx"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
	"github.com/badursun/zerostack-hosting-panel/internal/webui"
)

// DBPath returns the control database path for a data directory.
func DBPath(dataDir string) string { return filepath.Join(dataDir, "control", "zerostack.db") }

// Server is the control plane.
type Server struct {
	cfg            *config.Config
	log            *slog.Logger
	db             *db.DB
	auth           *auth.Store
	limiter        *auth.Limiter
	audit          *audit.Log
	auditMu        sync.Mutex
	auditThrottled map[string]*auditThrottleEntry
	secrets        *secrets.Box
	jobs           *jobs.Runner
	proxies        netx.Proxies
	setup          *auth.SetupToken
	pub            *publish.Publisher
	ops            *siteops.Layer // shared operation layer of MCP and the site agent (ADR-0028)
	provider       proxy.Provider
	fetcher        *fetch.Fetcher
	backups        atomic.Pointer[backup.Manager] // nil: storage not configured
	key            []byte                         // ZEROSTACK_SECRET_KEY
	proxyMu        sync.Mutex                     // serializes proxy changes
	storageMu      sync.Mutex                     // serializes backup storage configuration changes
	retries        retryGate
	// zoneCache is the per-connected-account Cloudflare zone list cache used by proxied
	// domain checks (see zone_cache.go).
	zoneCacheMu sync.Mutex
	zoneCache   map[string]cfZoneCacheEntry
	zoneFetches map[string]*cfZoneFetch // one listing in flight per account and token
	// agentProv holds the site agent's providers: model lists and, in tests, fake vendors.
	agentProv agentProviderState
	// mcpLimits holds the per-token rate and concurrency of /mcp.
	mcpLimits mcpLimiter
	agent     *session.Runtime // the site agent's sessions (ADR-0028)
	// agentProviders finds a configured model provider by id (nil: none configured yet).
	agentProviders func(ctx context.Context, id string) (provider.Provider, error)
	// mcpRunners runs a confirmed MCP call from its stored arguments, by tool name.
	mcpRunnersMu sync.Mutex
	mcpRunners   map[string]mcpRunner
	// mcpServers are the MCP servers by set of scopes; a token lists only its tools.
	mcpServersMu sync.Mutex
	mcpServers   map[string]*mcp.Server
	// domainNSLookup is a test hook for the DNS NS delegation check of Cloudflare zones;
	// nil uses the configured/system resolver.
	domainNSLookup func(ctx context.Context, domain string) ([]string, error)
	// proxySettle is how long Traefik needs to notice a removed route file.
	proxySettle  time.Duration
	checker      *proxy.Checker
	mailer       *mail.Service
	forms        *forms.Service
	cats         i18n.Catalogs
	formsTestMu  sync.Mutex
	sitesBytes   atomic.Int64 // what the files of all sites take up; 0 until it was looked at
	formsTest    map[string]*windowLimiter
	mailTest     windowLimiter
	cf           *cloudflare.Client
	cfPurgeMu    sync.Mutex // serializes cloudflare purge job scheduling
	cfDNSMu      sync.Mutex // serializes Cloudflare DNS apply operations
	cfProtectMu  sync.Mutex // serializes Cloudflare protection (attack/bot) changes
	turnstileMu  sync.Mutex // serializes shared Turnstile widget changes and assignments
	originCertMu sync.Mutex // one origin certificate change at a time
	images       imageRuns
	minify       minifyRuns
	routes       []route
	// now is the current time; tests replace it with a fixed clock. nil means time.Now.
	now func() time.Time

	// In-app updates (P9). The fields are settable in tests.
	updateMu          sync.Mutex // serializes checks and update applies
	updateLegacyOnce  sync.Once  // logs a configured channel URL that would otherwise be doubled
	updateKeys        update.Keys
	imageVersion      string
	leaseEvery        time.Duration // activity lease heartbeat; zero means ControlLeaseEvery
	updateKeyErr      error
	updateVersion     string
	updatePlatform    string
	updateNow         func() time.Time
	updateHTTP        *http.Client
	updateFreeDisk    func(dir string) (int64, error)
	updatePreflight   func(ctx context.Context, bin, dataDir string) error
	healthGateTimeout time.Duration
	healthGateEvery   time.Duration
	// Site health checks (P13 §3). The timings are settable in tests.
	healthNow          func() time.Time
	healthCheckTimeout time.Duration
	healthCheckSpacing time.Duration
	restart            chan struct{}
	restartOnce        sync.Once
	restoreActive      atomic.Bool // a backup restore is running; update waits/refuses
	reserve            *spaceReserve
	tempLock           *os.File // shared lock on control/tmp while this process runs
	progress           uploadProgressStore
	webhookSlots       webhookSlots // bounds simultaneous unauthenticated webhook processing
	// Test seams: when set, Run serves on these open listeners instead of binding
	// ControlAddr / FormsAddr, so tests never pick and release a port.
	controlListener net.Listener
	formsListener   net.Listener
}

type route struct {
	method, path string
	auth         bool
	handler      http.HandlerFunc
}

// proxyWatcher keeps the resolved addresses of configured proxy names current. It logs one
// warning per failure streak and one recovery line, and keeps the last good addresses when a
// lookup fails.
type proxyWatcher struct {
	proxies netx.Proxies
	log     *slog.Logger
	warned  bool
}

func (w *proxyWatcher) refresh(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	err := w.proxies.Refresh(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if !w.warned && w.log != nil {
			w.log.Warn("trusted proxy name could not be resolved; keeping the last known address and retrying", "error", err)
			w.warned = true
		}
		return
	}
	if w.warned && w.log != nil {
		w.log.Info("trusted proxy name resolved")
	}
	w.warned = false
}

// watch refreshes on every tick until ctx ends or the tick channel is closed. The channel is
// a parameter so tests can drive refreshes deterministically instead of waiting on a clock.
func (w *proxyWatcher) watch(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
			w.refresh(ctx)
		}
	}
}

// watchTrustedProxies resolves configured proxy names now and on every interval. A failed
// lookup keeps the last good addresses and retries; the warning is logged once per failure
// streak, not on every retry.
func watchTrustedProxies(ctx context.Context, proxies netx.Proxies, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	w := &proxyWatcher{proxies: proxies, log: log}
	w.refresh(ctx)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		w.watch(ctx, t.C)
	}()
}

// nowTime is the server clock; tests may pin it through the now field.
func (s *Server) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// New opens the database and prepares the server.
func New(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Server, error) {
	key, err := secrets.ParseKey(cfg.SecretKey.Reveal())
	if err != nil {
		return nil, err
	}
	proxies, err := netx.ParseProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("ZEROSTACK_TRUSTED_PROXIES: %w", err)
	}
	if log != nil && proxies.Wide() {
		log.Warn("ZEROSTACK_TRUSTED_PROXIES trusts a whole network; any container in that network can spoof client addresses. Trust only the proxy container name or its address instead.")
	}
	if proxies.HasNames() {
		watchTrustedProxies(ctx, proxies, time.Second*10, log)
	}
	if removed, busy, err := cleanupTempOrphans(cfg.DataDir); err != nil {
		if log != nil {
			log.Warn("some stale temporary files could not be removed", "error", err)
		}
	} else if busy && log != nil {
		log.Info("temporary directory is in use by another process; leftover files are kept for a later start")
	} else if len(removed) > 0 && log != nil {
		log.Info("removed stale temporary files", "count", len(removed))
	}
	// Hold the temp directory shared for this process's whole life before opening the database:
	// admin rollback takes it exclusively and refuses to touch a database control still uses.
	tmpDir := filepath.Join(cfg.DataDir, "control", "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare temporary directory: %w", err)
	}
	tempLock, err := fslock.LockShared(tmpDir)
	if err != nil {
		return nil, fmt.Errorf("lock temporary directory: %w", err)
	}
	keepTempLock := false
	defer func() {
		if !keepTempLock {
			_ = tempLock.Close()
		}
	}()
	d, err := db.Open(ctx, DBPath(cfg.DataDir))
	if err != nil {
		return nil, err
	}
	// An update job belongs to the process and release that queued it: a restart cancels it
	// (after an update the live row is already done; in a restored pre-update snapshot it is
	// still running). It is never resumed automatically.
	if _, err := d.W.ExecContext(ctx, `UPDATE jobs SET state = 'failed', last_error = 'update.interrupted', lease_until = NULL, finished_at = ?
		WHERE kind = 'update' AND state IN ('queued', 'running')`, time.Now().UnixMilli()); err != nil {
		d.Close()
		return nil, fmt.Errorf("reset update jobs: %w", err)
	}
	s := &Server{
		cfg: cfg, log: log, db: d, proxies: proxies, tempLock: tempLock,
		imageVersion:   detectImageVersion(cfg.DataDir),
		auth:           auth.NewStore(d.W, d.R, secrets.Derive(key, "csrf"), cfg.SessionIdle, cfg.SessionMax),
		limiter:        auth.NewLimiter(),
		audit:          audit.New(d.W, d.R),
		auditThrottled: map[string]*auditThrottleEntry{},
		secrets:        secrets.NewBox(key, d.W, d.R),
		jobs:           jobs.NewRunner(d.W, d.R, log),

		proxySettle: 4 * time.Second,

		updateVersion:      buildinfo.Version,
		updatePlatform:     runtime.GOOS + "/" + runtime.GOARCH,
		updateNow:          time.Now,
		updateFreeDisk:     defaultFreeDisk,
		healthGateTimeout:  120 * time.Second,
		healthGateEvery:    time.Second,
		healthNow:          time.Now,
		healthCheckTimeout: 20 * time.Second,
		healthCheckSpacing: 200 * time.Millisecond,
		restart:            make(chan struct{}),
		now:                time.Now,
	}
	s.reserve = newSpaceReserve(cfg.DataDir)
	s.jobs.OnCrash = s.crashQuarantine
	s.jobs.OnSuccess = s.clearJobQuarantine
	s.jobs.LockDir = filepath.Join(cfg.DataDir, "control", "run")
	s.updatePreflight = s.runUpdatePreflight
	if keys, err := update.EmbeddedKeys(); err != nil {
		s.updateKeyErr = err
	} else {
		s.updateKeys = keys
	}
	cats, err := i18n.Load()
	if err != nil {
		d.Close()
		return nil, err
	}
	s.cats = cats
	s.mailer = mail.NewService(d, s.secrets, s.jobs, cats, cfg.PanelHost, s.panelBase(), cfg.Location, log)
	s.mailer.SetClock(s.nowTime)
	s.mailTest = windowLimiter{limit: 5, window: time.Minute, now: time.Now}
	s.cf = cloudflare.NewClient(cloudflare.DefaultBaseURL, nil)
	if s.pub, err = publish.New(d, cfg.DataDir, cfg.PanelHost, cfg.Location, log); err != nil {
		d.Close()
		return nil, err
	}
	s.pub.SetClock(s.nowTime)
	s.ops = s.newSiteOps()
	formsStore, formsOpenErr := forms.Open(ctx, FormsDBPath(cfg.DataDir))
	formsOpts := forms.Options{
		Store: formsStore, Main: d, MasterKey: key, Cats: cats, Log: log,
		Loc: cfg.Location, Proxies: proxies, ContentDir: filepath.Join(cfg.DataDir, "content"),
		Secrets: s.secrets, Mailer: s.mailer, OnTrial: s.onTrial,
		Unavailable: formsOpenErr,
	}
	if formsOpenErr != nil {
		log.Warn("forms database unavailable; forms will answer 503", "error", formsOpenErr)
	}
	if s.forms, err = forms.NewService(formsOpts); err != nil {
		if formsStore != nil {
			formsStore.Close()
		}
		d.Close()
		return nil, err
	}
	if s.provider, err = newProvider(cfg); err != nil {
		d.Close()
		return nil, err
	}
	token, err := s.pub.ProbeToken(ctx)
	if err != nil {
		d.Close()
		return nil, err
	}
	if s.checker, err = newChecker(cfg, token); err != nil {
		d.Close()
		return nil, err
	}
	s.checker.ZoneFor = s.zoneForHost
	s.pub.PreviewHost, s.pub.PanelOrigin = cfg.PreviewHost, s.panelBase()
	if cfg.DevMode {
		s.pub.PanelOrigin += ":*"
	}
	s.fetcher = fetch.New(cfg.MaxUpload)
	s.key = key
	if err := s.loadBackupStorage(ctx); err != nil {
		d.Close()
		return nil, err
	}
	s.registerJobs()
	s.pub.OnChange = func(siteID string) {
		s.reserve.adjust()
		if s.forms != nil {
			s.forms.InvalidateAll()
		}
		s.requestReconcile()
		s.requestCloudflarePurge(siteID)
		s.requestCloudflareAttackSync(siteID)
	}
	if err := s.pub.Recover(ctx); err != nil {
		d.Close()
		return nil, fmt.Errorf("recover publications: %w", err)
	}
	if err := s.recoverInterruptedLoadtests(ctx); err != nil {
		d.Close()
		return nil, fmt.Errorf("recover load tests: %w", err)
	}
	if has, err := s.auth.HasAdmin(ctx); err != nil {
		d.Close()
		return nil, err
	} else if !has {
		s.setup = auth.NewSetupToken(30 * time.Minute)
		expires := s.setup.ExpiresAt().UTC()
		log.Warn(fmt.Sprintf("no administrator exists: open the panel and use this one-time setup token "+
			"(valid 30 minutes; valid until %s), or run `zerostack admin create`", expires.Format("15:04 UTC")),
			"setup_code", s.setup.Value(), "setup_expires", expires.Format(time.RFC3339))
	}
	log.Info("control ready", "encryption_fingerprint", secrets.KeyID(key), "schema_version", db.SchemaVersion())
	// Secrets saved under another (lost or replaced) key read as not set; say once which ones.
	if lost, err := s.secrets.Unreadable(ctx); err == nil {
		for _, u := range lost {
			log.Warn("stored secret was saved with another key and cannot be read; enter it again in the panel", "item", u.Name, "encryption_fingerprint", u.KeyID)
		}
	}
	s.routes = append(append(append(append(s.apiRoutes(), s.siteRoutes()...), s.settingsRoutes()...), s.sourceRoutes()...), s.keyBackupRoutes()...)
	s.routes = append(append(s.routes, s.domainRoutes()...), s.gitAccountRoutes()...)
	s.routes = append(s.routes, s.mailRoutes()...)
	s.routes = append(s.routes, s.backupRoutes()...)
	s.routes = append(s.routes, s.auditRoutes()...)
	s.routes = append(s.routes, s.cloudflareRoutes()...)
	s.routes = append(s.routes, s.perfRoutes()...)
	s.routes = append(s.routes, s.updateRoutes()...)
	s.routes = append(s.routes, s.formsConnectRoutes()...)
	s.routes = append(s.routes, s.formsTurnstileRoutes()...)
	s.routes = append(s.routes, s.onboardingRoutes()...)
	s.routes = append(s.routes, s.whatsNewRoutes()...)
	s.routes = append(s.routes, s.formsRoutes()...)
	s.routes = append(s.routes, s.healthRoutes()...)
	s.routes = append(s.routes, s.dashboardRoutes()...)
	s.routes = append(s.routes, s.twoFactorRoutes()...)
	s.routes = append(s.routes, s.mcpTokenRoutes()...)
	s.routes = append(s.routes, s.mcpConfirmRoutes()...)
	s.routes = append(s.routes, s.agentProviderRoutes()...)
	s.agentProviders = s.agentProvider // the providers configured under Settings → AI
	agent, err := s.newAgentRuntime(ctx)
	if err != nil {
		return nil, err
	}
	s.agent = agent
	s.routes = append(s.routes, s.agentRoutes()...)
	s.routes = append(s.routes, s.agentDraftRoutes()...)
	keepTempLock = true
	return s, nil
}

// Close releases the database and process-wide locks.
func (s *Server) Close() error {
	var errs []error
	if s.agent != nil {
		s.agent.Close() // running turns end as interrupted before the database closes
	}
	if s.jobs != nil {
		errs = append(errs, s.jobs.Close())
	}
	if s.tempLock != nil {
		errs = append(errs, s.tempLock.Close())
	}
	if s.forms != nil && s.forms.Store() != nil {
		errs = append(errs, s.forms.Store().Close())
	}
	errs = append(errs, s.db.Close())
	return errors.Join(errs...)
}

// FormsDBPath returns the contacts forms database path for a data directory.
func FormsDBPath(dataDir string) string { return filepath.Join(dataDir, "control", "forms.db") }

func (s *Server) registerJobs() {
	s.jobs.Register(jobs.Kind{Name: "maintenance.sessions", Handler: func(ctx context.Context, _ json.RawMessage) error {
		_, err := s.auth.PruneSessions(ctx)
		return err
	}})
	s.jobs.Register(jobs.Kind{Name: JobAuditRetention, MaxAttempts: 3, Lease: 30 * time.Minute, Handler: s.withRecoverySpaceJob(s.auditRetentionJob)})
	s.jobs.Register(jobs.Kind{Name: "git.deploy", MaxAttempts: 3, Lease: 15 * time.Minute, Handler: s.gitDeployJob})
	s.jobs.Register(jobs.Kind{Name: "proxy.reconcile", MaxAttempts: 10, Handler: s.reconcile})
	s.jobs.Register(jobs.Kind{Name: JobDomainObserve, MaxAttempts: 10, Handler: s.observeJob})
	s.jobs.Register(jobs.Kind{Name: "content.gc", Lease: 30 * time.Minute, Handler: s.withRecoverySpaceJob(func(ctx context.Context, _ json.RawMessage) error {
		// Expired drafts first, so their files are collected in the same run.
		expired, derr := s.pub.ExpireDrafts(ctx)
		if expired > 0 {
			s.log.Info("drafts expired", "count", expired)
		}
		st, err := s.pub.GC(ctx, 10*time.Minute, s.pinned)
		if st.Indexes+st.Objects+st.Derived+st.Sites > 0 {
			s.log.Info("content garbage collected", "indexes", st.Indexes, "objects", st.Objects, "derived", st.Derived, "sites", st.Sites)
		}
		return errors.Join(derr, err)
	})})
	s.jobs.Register(jobs.Kind{Name: "backup", MaxAttempts: 4, Lease: 10 * time.Minute, Handler: s.backupJob})
	s.jobs.Register(jobs.Kind{Name: "maintenance.jobs", Handler: s.withRecoverySpaceJob(func(ctx context.Context, _ json.RawMessage) error {
		_, err := s.jobs.Prune(ctx, 30*24*time.Hour)
		return errors.Join(err, s.pruneBackupRuns(ctx), s.pub.PruneHistory(ctx))
	})})
	s.jobs.Register(jobs.Kind{Name: mail.JobReminders, Handler: s.mailer.RunReminders})
	s.jobs.Register(jobs.Kind{Name: mail.JobDeliver, MaxAttempts: 5, Lease: 5 * time.Minute, Handler: s.mailer.RunDeliver})
	s.jobs.Register(jobs.Kind{Name: mail.JobRetention, Handler: s.withRecoverySpaceJob(s.mailer.RunRetention)})
	s.jobs.Register(jobs.Kind{Name: JobOriginCerts, Lease: 30 * time.Minute, Handler: s.originCertsJob})
	s.jobs.Register(jobs.Kind{Name: CFJobPurge, MaxAttempts: 3, Lease: 5 * time.Minute, Handler: s.cfPurgeJob})
	s.jobs.Register(jobs.Kind{Name: CFJobAttackSync, MaxAttempts: 3, Lease: 5 * time.Minute, Handler: s.cfAttackSyncJob})
	s.jobs.Register(jobs.Kind{Name: JobAnalyze, MaxAttempts: 2, Lease: 2 * time.Minute, Handler: s.analyzeJob})
	s.jobs.Register(jobs.Kind{Name: JobAnalyzeDue, MaxAttempts: 1, Handler: s.analyzeDueJob})
	s.jobs.Register(jobs.Kind{Name: JobOptimize, MaxAttempts: 2, Lease: 30 * time.Minute, Handler: s.optimizeJob})
	s.jobs.Register(jobs.Kind{Name: JobImages, MaxAttempts: 1, Lease: 30 * time.Minute, Handler: s.imagesJob})
	s.jobs.Register(jobs.Kind{Name: JobMinify, MaxAttempts: 1, Lease: 30 * time.Minute, Handler: s.minifyJob})
	s.jobs.Register(jobs.Kind{Name: JobLoadtest, MaxAttempts: 1, Lease: 2 * time.Minute, Handler: s.loadtestJob})
	s.jobs.Register(jobs.Kind{Name: JobEncodingBackfill, MaxAttempts: 3, Lease: 30 * time.Minute, Handler: s.encodingBackfillJob})
	s.jobs.Register(jobs.Kind{Name: JobFormsPrune, MaxAttempts: 3, Lease: 30 * time.Minute, Handler: s.withRecoverySpaceJob(s.formsPruneJob)})
	s.jobs.Register(jobs.Kind{Name: JobFormsReport, MaxAttempts: 3, Lease: 5 * time.Minute, Handler: s.formsReportJob})
	s.jobs.Register(jobs.Kind{Name: JobHealthCheck, MaxAttempts: 2, Lease: 30 * time.Minute, Handler: s.healthCheckJob})
	s.jobs.Register(jobs.Kind{Name: JobHealthDaily, MaxAttempts: 3, Lease: 5 * time.Minute, Handler: s.healthDailyJob})
	s.jobs.Register(jobs.Kind{Name: updateJobKind, MaxAttempts: 1, Lease: 15 * time.Minute, Handler: s.updateApplyJob})
	s.jobs.Register(jobs.Kind{Name: updateCheckJobKind, MaxAttempts: 2, Lease: 5 * time.Minute, Handler: s.updateCheckJob})
}

func (s *Server) apiRoutes() []route {
	return []route{
		{http.MethodGet, "/api/health", false, s.health},
		{http.MethodGet, "/api/session", false, s.getSession},
		{http.MethodPost, "/api/session", false, s.login},
		{http.MethodDelete, "/api/session", true, s.logout},
		{http.MethodPost, "/api/setup", false, s.createAdmin},
		{http.MethodPost, "/api/account/password", true, s.changePassword},
		{http.MethodGet, "/api/account/sessions", true, s.listSessions},
		{http.MethodDelete, "/api/account/sessions", true, s.endOtherSessions},
		{http.MethodGet, "/api/audit", true, s.listAudit},
		{http.MethodGet, "/api/progress/{id}", true, s.uploadProgress},
	}
}

// Handler builds the full HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routes {
		mux.Handle(rt.method+" "+rt.path, s.guard(rt))
	}
	// Push webhooks authenticate with a per-site secret instead of a session (ADR-0011).
	mux.HandleFunc("POST /hooks/git/{id}", s.gitWebhook)
	// AI clients authenticate with an MCP token (ADR-0027); stateless, so POST only.
	mux.Handle("POST /mcp", s.mcpHandler())
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "request.not_found", nil)
	})
	// The forms listener is a separate port; no forms path exists on the panel host.
	mux.HandleFunc("/_zerostack/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	ui := webui.Handler(s.pageCSP)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		ui.ServeHTTP(w, r)
	})
	return s.securityHeaders(s.hostLock(mux))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.R.PingContext(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": buildinfo.Version})
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	stopLease := s.startControlLease()
	defer stopLease()
	formsCtx, stopForms := context.WithCancel(ctx)
	defer stopForms()
	go s.forms.Run(formsCtx)
	// A release on trial must pass its health gate before any write job (backup, schedule,
	// mail) starts: if the trial is taken back the database returns to the snapshot, and mail
	// or backup work done during the trial would happen twice.
	onTrial := s.onTrial()
	jobCtx, stopJobs := context.WithCancel(ctx)
	jobsDone := make(chan struct{})
	jobsStarted := false
	startJobs := func() {
		if jobsStarted {
			return
		}
		jobsStarted = true
		go func() {
			var counting sync.WaitGroup
			counting.Go(func() { s.countTraffic(jobCtx) })
			s.jobs.Run(jobCtx)
			counting.Wait() // the database is closed after this
			close(jobsDone)
		}()
		s.requestReconcile() // repairs routes after a crash without waiting for the schedule
		// Update stored text types once for files published before encoding detection.
		if done, err := s.encodingBackfillDone(jobCtx); err != nil {
			s.log.Error("cannot read encoding backfill state", "error", err)
		} else if !done {
			if _, err := s.jobs.Enqueue(jobCtx, JobEncodingBackfill, "", struct{}{}, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
				s.log.Error("cannot queue encoding backfill", "error", err)
			}
		}
		// Reminders run once at startup and then daily at the configured business time.
		if _, err := s.jobs.Enqueue(jobCtx, mail.JobReminders, "", struct{}{}, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
			s.log.Error("cannot queue startup reminders", "error", err)
		}
		mailHour, mailMinute := s.cfg.MailTimeOfDay()
		schedules := []jobs.Schedule{
			{Kind: "maintenance.sessions", Every: time.Hour},
			{Kind: "content.gc", Every: time.Hour},
			{Kind: "proxy.reconcile", Every: 10 * time.Minute},
			{Kind: JobAuditRetention, Daily: &jobs.TimeOfDay{Hour: 4, Minute: 30}, Location: s.cfg.Location},
			{Kind: JobAnalyzeDue, Every: 10 * time.Minute},
			{Kind: JobOriginCerts, Daily: &jobs.TimeOfDay{Hour: 4, Minute: 15}, Location: s.cfg.Location},
			{Kind: "maintenance.jobs", Daily: &jobs.TimeOfDay{Hour: 4, Minute: 45}, Location: s.cfg.Location},
			{Kind: mail.JobRetention, Daily: &jobs.TimeOfDay{Hour: 4, Minute: 50}, Location: s.cfg.Location},
			{Kind: mail.JobReminders, Daily: &jobs.TimeOfDay{Hour: mailHour, Minute: mailMinute}, Location: s.cfg.Location},
			{Kind: JobFormsPrune, Daily: &jobs.TimeOfDay{Hour: 4, Minute: 55}, Location: s.cfg.Location},
			{Kind: JobFormsReport, Every: time.Hour},
			{Kind: JobHealthDaily, Daily: &jobs.TimeOfDay{Hour: mailHour, Minute: mailMinute}, Location: s.cfg.Location},
		}
		if s.updateMode() != "off" {
			schedules = append(schedules, jobs.Schedule{Kind: updateCheckJobKind, Daily: &jobs.TimeOfDay{Hour: 4, Minute: 35}, Location: s.cfg.Location})
		}
		at, err := time.Parse("15:04", s.cfg.BackupTime)
		if err != nil {
			at = time.Date(0, 1, 1, 3, 0, 0, 0, time.UTC)
		}
		// Does nothing while no storage is connected.
		schedules = append(schedules, jobs.Schedule{Kind: "backup", Daily: &jobs.TimeOfDay{Hour: at.Hour(), Minute: at.Minute()}, Location: s.cfg.Location})
		s.jobs.RunSchedules(jobCtx, schedules)
	}
	if !onTrial {
		startJobs()
	}
	gateCtx, stopGate := context.WithCancel(ctx)
	defer stopGate()
	var gate <-chan error
	if onTrial {
		done := make(chan error, 1)
		gate = done
		go func() { done <- s.healthGate(gateCtx) }()
	}

	srv := &http.Server{
		Addr:              s.cfg.ControlAddr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	controlLn := s.controlListener
	if controlLn == nil {
		ln, err := net.Listen("tcp", s.cfg.ControlAddr)
		if err != nil {
			errc <- err
		} else {
			controlLn = ln
		}
	}
	if controlLn != nil {
		s.log.Info("control listening", "addr", controlLn.Addr().String(), "panel_host", s.cfg.PanelHost, "ui_embedded", webui.Embedded)
		go func() { errc <- srv.Serve(controlLn) }()
	}
	var formsSrv *http.Server
	formsLn := s.formsListener
	if formsLn == nil && s.cfg.FormsAddr != "" {
		ln, err := net.Listen("tcp", s.cfg.FormsAddr)
		if err != nil {
			// A busy port must not keep the panel from starting; forms answer 503 instead
			// of the panel being unreachable.
			s.log.Error("forms listener failed; forms unavailable", "addr", s.cfg.FormsAddr, "error", err)
			s.forms.SetUnavailable(err)
		} else {
			formsLn = ln
		}
	}
	if formsLn != nil {
		formsSrv = &http.Server{
			Addr:              s.cfg.FormsAddr,
			Handler:           s.forms.Handler(),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      20 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    16 << 10,
			ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
			BaseContext:       func(net.Listener) context.Context { return ctx },
		}
		go func() {
			s.log.Info("forms listening", "addr", formsLn.Addr().String())
			if err := formsSrv.Serve(formsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.log.Error("forms listener failed; forms unavailable", "addr", formsLn.Addr().String(), "error", err)
				s.forms.SetUnavailable(err)
			}
		}()
	}

	var runErr error
loop:
	for {
		select {
		case runErr = <-errc:
			break loop
		case <-ctx.Done():
			break loop
		case <-s.restart:
			runErr = ErrRestartForUpdate
			break loop
		case err := <-gate:
			gate = nil
			if err != nil {
				runErr = err
				break loop
			}
			startJobs()
		}
	}
	stopGate()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownIn)
	defer cancel()
	s.log.Info("control shutting down")
	if err := srv.Shutdown(shutdownCtx); err != nil && runErr == nil && !errors.Is(runErr, ErrRestartForUpdate) {
		runErr = err
	}
	if formsSrv != nil {
		if err := formsSrv.Shutdown(shutdownCtx); err != nil && runErr == nil && !errors.Is(runErr, ErrRestartForUpdate) {
			runErr = err
		}
	}
	stopJobs()
	stopForms()
	// A mail on its way gets the time that is left; its result could not be stored later.
	formsStopped := make(chan struct{})
	go func() { s.forms.Stop(); close(formsStopped) }()
	select {
	case <-formsStopped:
	case <-shutdownCtx.Done():
	}
	if jobsStarted {
		<-jobsDone
	}
	if errors.Is(runErr, ErrRestartForUpdate) {
		return runErr
	}
	if runErr != nil && !errors.Is(runErr, http.ErrServerClosed) {
		return runErr
	}
	return nil
}
