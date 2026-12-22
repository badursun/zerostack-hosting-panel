package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

const (
	updateJobKind      = "update"
	updateCheckJobKind = "update.check"

	// The fixed release locations for each update channel. A channel only holds the signed
	// description; an older signed release replayed there is refused by update.Release.For.
	updateChannelStable     = "channel-stable"
	updateChannelPrerelease = "channel-prerelease"

	// updateDiskMargin leaves room for logs and temporary files beside the binary and snapshot.
	updateDiskMargin = 64 << 20
	// updateCheckTimeout bounds one release check (two small GET requests).
	updateCheckTimeout = time.Minute
)

// ErrRestartForUpdate tells the main command to exit with code 75 so the restart policy starts
// the launcher again, which then runs the release on trial. The launcher and origin hand-over
// were written separately (ADR-0006).
var ErrRestartForUpdate = errors.New("restarting for update")

// updateError carries the stable API/job error code.
type updateError struct {
	code string
}

func (e *updateError) Error() string { return e.code }

func updateErr(code string) *updateError { return &updateError{code: code} }

func (s *Server) nowMillis() int64 {
	if s.updateNow != nil {
		return s.updateNow().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func (s *Server) updateMode() string {
	if s.cfg.UpdateMode == "" {
		return "in-app"
	}
	return s.cfg.UpdateMode
}

func (s *Server) updateBaseURL() string {
	u := s.cfg.UpdateURL
	if u == "" {
		u = config.DefaultUpdateURL
	}
	return strings.TrimRight(u, "/")
}

func updateChannelName(prereleases bool) string {
	if prereleases {
		return updateChannelPrerelease
	}
	return updateChannelStable
}

func (s *Server) updateChannelBaseURL(prereleases bool) string {
	base := s.updateBaseURL()
	// rc.2 and older installations could be pointed straight at a channel folder with
	// ZEROSTACK_UPDATE_URL. Accept that value without appending the channel a second time,
	// and warn once so the operator can return it to the releases/download root.
	for _, channel := range []string{updateChannelStable, updateChannelPrerelease} {
		if strings.HasSuffix(base, "/"+channel) {
			s.updateLegacyOnce.Do(func() {
				if s.log != nil {
					s.log.Warn("ZEROSTACK_UPDATE_URL already names an update channel; using it without appending another channel. Set it to the releases/download root or remove it.",
						"url", base)
				}
			})
			return base
		}
	}
	return base + "/" + updateChannelName(prereleases)
}

// updateSupport reports whether this build can check and apply updates at all.
func (s *Server) updateSupport() (bool, string) {
	if s.updateMode() == "off" {
		return false, "update.disabled"
	}
	if !update.ValidVersion(s.updateVersion) || !strings.HasPrefix(s.updatePlatform, "linux/") {
		return false, "update.unsupported"
	}
	if s.updateKeyErr != nil || len(s.updateKeys) == 0 {
		return false, "update.no_key"
	}
	return true, ""
}

func (s *Server) prereleases(ctx context.Context) (bool, error) {
	var v string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'update_prereleases'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == "true", err
}

func (s *Server) setPrereleases(ctx context.Context, on bool) error {
	v := "false"
	if on {
		v = "true"
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('update_prereleases', ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, v, s.nowMillis())
	return err
}

// updateCheckRow is the cached result of the last release check.
type updateCheckRow struct {
	CheckedAt int64
	Raw       []byte
	Sig       []byte
	Error     string
}

func (s *Server) loadUpdateCheck(ctx context.Context) (updateCheckRow, error) {
	var r updateCheckRow
	err := s.db.R.QueryRowContext(ctx, `SELECT checked_at, release_json, release_sig, error FROM update_check WHERE id = 1`).
		Scan(&r.CheckedAt, &r.Raw, &r.Sig, &r.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	return r, err
}

func (s *Server) saveUpdateCheck(ctx context.Context, r updateCheckRow) error {
	if r.Raw == nil {
		r.Raw = []byte{}
	}
	if r.Sig == nil {
		r.Sig = []byte{}
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO update_check (id, checked_at, release_json, release_sig, error)
		VALUES (1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET checked_at = excluded.checked_at, release_json = excluded.release_json,
			release_sig = excluded.release_sig, error = excluded.error`,
		r.CheckedAt, r.Raw, r.Sig, r.Error)
	return err
}

var (
	errUpdateURL      = errors.New("update URL not allowed")
	errUpdateTooLarge = errors.New("update response too large")
	errUpdateNotFound = errors.New("update release not found")
)

// updateFetcher is the only HTTP client used by updates: https only, an allow-list of hosts
// checked on the request and on every redirect, no cookies and no identifiers.
type updateFetcher struct {
	client    *http.Client
	allowed   map[string]bool
	allowHTTP bool // only for an operator-configured local http mirror (and tests)
}

func (s *Server) newUpdateFetcher() (*updateFetcher, error) {
	base, err := url.Parse(s.updateBaseURL())
	if err != nil || base.Hostname() == "" || base.User != nil {
		return nil, errUpdateURL
	}
	allowHTTP := base.Scheme == "http" && localUpdateHost(base.Hostname())
	if base.Scheme != "https" && !allowHTTP {
		return nil, errUpdateURL
	}
	allowed := map[string]bool{
		strings.ToLower(base.Hostname()): true,
		// The release workflow stores assets on GitHub and redirects to its asset CDN.
		"github.com":                            true,
		"objects.githubusercontent.com":         true,
		"release-assets.githubusercontent.com":  true,
		"github-releases.githubusercontent.com": true,
	}
	client := s.updateHTTP
	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Minute,
			Transport: &http.Transport{
				Proxy:                 nil, // never through an environment proxy
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
			},
		}
	}
	return &updateFetcher{client: client, allowed: allowed, allowHTTP: allowHTTP}, nil
}

func localUpdateHost(host string) bool {
	host = strings.ToLower(host)
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return !strings.Contains(host, ".") // localhost or a container's name
}

func (f *updateFetcher) checkURL(u *url.URL) error {
	if u == nil || u.Hostname() == "" || u.User != nil {
		return errUpdateURL
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !f.allowHTTP || !localUpdateHost(u.Hostname()) {
			return errUpdateURL
		}
	default:
		return errUpdateURL
	}
	if !f.allowed[strings.ToLower(u.Hostname())] {
		return errUpdateURL
	}
	return nil
}

// httpClient returns a copy of the client whose redirects are checked at every step.
func (f *updateFetcher) httpClient() *http.Client {
	c := *f.client
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errUpdateURL
		}
		return f.checkURL(req.URL)
	}
	return &c
}

func (f *updateFetcher) getBytes(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	if len(rawURL) > 2048 {
		return nil, errUpdateURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errUpdateURL
	}
	if err := f.checkURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errUpdateURL
	}
	req.Header.Set("User-Agent", "ZeroStack")
	res, err := f.httpClient().Do(req)
	if err != nil {
		if errors.Is(err, errUpdateURL) {
			return nil, errUpdateURL
		}
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errUpdateNotFound
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update server answered %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errUpdateTooLarge
	}
	return b, nil
}

// Download implements update.Downloader.
func (f *updateFetcher) Download(ctx context.Context, rawURL, dst string) (string, error) {
	if len(rawURL) > 2048 {
		return "", errUpdateURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", errUpdateURL
	}
	if err := f.checkURL(u); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", errUpdateURL
	}
	req.Header.Set("User-Agent", "ZeroStack")
	res, err := f.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("update server answered %d", res.StatusCode)
	}
	if res.ContentLength > update.MaxBinary {
		return "", errUpdateTooLarge
	}
	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(res.Body, update.MaxBinary+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	if n > update.MaxBinary {
		os.Remove(dst)
		return "", errUpdateTooLarge
	}
	return filepath.Base(u.Path), nil
}

// performUpdateCheck fetches release.json and its signature from the selected update channel,
// verifies the signature and stores the signed description (or the error code) in the database.
func (s *Server) performUpdateCheck(ctx context.Context) (updateCheckRow, error) {
	row := updateCheckRow{CheckedAt: s.nowMillis()}
	code := ""
	pre, err := s.prereleases(ctx)
	if err != nil {
		return row, err
	}
	fetcher, err := s.newUpdateFetcher()
	if err != nil {
		code = "update.fetch_failed"
	} else {
		base := s.updateChannelBaseURL(pre)
		raw, err := fetcher.getBytes(ctx, base+"/release.json", update.MaxDescription)
		switch {
		case errors.Is(err, errUpdateNotFound):
			code = "update.no_release"
		case errors.Is(err, errUpdateTooLarge):
			code = "update.invalid_release"
		case err != nil:
			code = "update.fetch_failed"
		default:
			sig, err := fetcher.getBytes(ctx, base+"/release.json.sig", 4096)
			switch {
			case errors.Is(err, errUpdateNotFound), errors.Is(err, errUpdateTooLarge):
				code = "update.invalid_release"
			case err != nil:
				code = "update.fetch_failed"
			default:
				if _, err := update.Open(raw, sig, s.updateKeys); err != nil {
					if errors.Is(err, update.ErrSignature) {
						// The release workflow replaces the signature before the description, so
						// a mismatch can be the short channel-update window. Keep it transient:
						// the next check reads both files again instead of caching a permanent
						// invalid-release error.
						code = "update.channel_updating"
					} else {
						code = "update.invalid_release"
					}
				} else {
					row.Raw, row.Sig = raw, sig
				}
			}
		}
	}
	row.Error = code
	if err := s.saveUpdateCheck(ctx, row); err != nil {
		return row, err
	}
	if code != "" {
		return row, updateErr(code)
	}
	return row, nil
}

// clearUpdateCheck drops the cached result so a channel switch never shows or applies a result
// fetched from the other channel.
func (s *Server) clearUpdateCheck(ctx context.Context) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM update_check WHERE id = 1`)
	return err
}

func (s *Server) updateCheckJob(ctx context.Context, _ json.RawMessage) error {
	if s.updateMode() == "off" {
		return nil
	}
	if ok, _ := s.updateSupport(); !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	_, err := s.performUpdateCheck(ctx)
	var ue *updateError
	if errors.As(err, &ue) {
		if ue.code == "update.signature_invalid" || ue.code == "update.invalid_release" {
			return jobs.Permanent(err)
		}
		return err
	}
	return err
}

// activeJobKinds returns which of the exclusive job kinds are running or ready to run. A job
// queued for a later schedule (e.g. the daily backup) is not running yet and does not block.
func (s *Server) activeJobKinds(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT kind FROM jobs
		WHERE (state = 'running' OR (state = 'queued' AND run_after <= ?))
		AND kind IN ('backup', 'git.deploy', 'update')`, s.nowMillis())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func (s *Server) updateDiskNeed(assetSize int64) int64 {
	var dbSize int64
	if st, err := os.Stat(DBPath(s.cfg.DataDir)); err == nil {
		dbSize = st.Size()
	}
	return assetSize + dbSize + updateDiskMargin
}

// runUpdatePreflight checks a downloaded binary before it is installed: its migrations against
// a copy of the database and the content store, then origin's own self-test.
func (s *Server) runUpdatePreflight(ctx context.Context, bin, dataDir string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	env := make([]string, 0, len(os.Environ()))
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, launcher.LaunchedEnv+"=") {
			env = append(env, e)
		}
	}
	if err := runUpdateBinary(ctx, bin, env, "selfcheck", "--data-dir", dataDir, "--db-copy"); err != nil {
		return fmt.Errorf("selfcheck: %w", err)
	}
	// When control was started with --config FILE, origin must read the same file: the values
	// may not be in the environment.
	originArgs := []string{"origin"}
	if file := configFlagValue(os.Args[1:]); file != "" {
		originArgs = append(originArgs, "--config", file)
	}
	originArgs = append(originArgs, launcher.SelfTestFlag)
	if err := runUpdateBinary(ctx, bin, env, originArgs...); err != nil {
		return fmt.Errorf("origin self-test: %w", err)
	}
	return nil
}

func configFlagValue(args []string) string {
	for i, a := range args {
		if a == "--config" && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--config="); ok {
			return v
		}
	}
	return ""
}

func runUpdateBinary(ctx context.Context, bin string, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	text := strings.TrimSpace(string(out))
	if len(text) > 500 {
		text = text[len(text)-500:]
	}
	if text == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, text)
}

type updateApplyPayload struct {
	Version string `json:"version"`
	From    string `json:"from"`
	Actor   string `json:"actor"`
	IP      string `json:"ip"`
}

func (s *Server) recordUpdateAudit(ctx context.Context, actor, ip, result string, details map[string]any) {
	if actor == "" {
		actor = "admin"
	}
	if err := s.audit.Record(ctx, audit.Entry{Actor: actor, IP: ip, Action: "update.apply", Result: result, Details: details}); err != nil {
		s.log.Error("audit write failed", "action", "update.apply", "error", err)
	}
}

func (s *Server) loadRollback(ctx context.Context) (launcher.RollbackRecord, bool, error) {
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, launcher.RollbackSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return launcher.RollbackRecord{}, false, nil
	}
	if err != nil {
		return launcher.RollbackRecord{}, false, err
	}
	rec, err := launcher.ParseRollback(raw)
	if err != nil {
		return launcher.RollbackRecord{}, false, err
	}
	return rec, true, nil
}

func (s *Server) saveRollback(ctx context.Context, rec launcher.RollbackRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		launcher.RollbackSettingKey, string(b), s.nowMillis())
	return err
}

func (s *Server) restoreRollbackRaw(ctx context.Context, previous sql.NullString) {
	if previous.Valid {
		_, _ = s.db.W.ExecContext(context.WithoutCancel(ctx), `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			launcher.RollbackSettingKey, previous.String, s.nowMillis())
		return
	}
	_, _ = s.db.W.ExecContext(context.WithoutCancel(ctx), `DELETE FROM settings WHERE key = ?`, launcher.RollbackSettingKey)
}

// updateApplyJob installs the checked release on trial and asks control to restart. Every
// failure before state.json is written leaves the live database, content and release state
// untouched.
func (s *Server) updateApplyJob(ctx context.Context, raw json.RawMessage) error {
	var p updateApplyPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return jobs.Permanent(updateErr("update.invalid_request"))
	}
	fail := func(code string, cause error) error {
		if cause != nil {
			s.log.Error("update failed", "code", code, "error", cause)
		} else {
			s.log.Error("update failed", "code", code)
		}
		s.recordUpdateAudit(context.WithoutCancel(ctx), p.Actor, p.IP, audit.Failed,
			map[string]any{"from": p.From, "to": p.Version, "error": code})
		return jobs.Permanent(updateErr(code))
	}
	switch s.updateMode() {
	case "off":
		return fail("update.disabled", nil)
	case "image":
		return fail("update.image_mode", nil)
	}
	if ok, reason := s.updateSupport(); !ok {
		return fail(reason, nil)
	}
	if p.From != s.updateVersion {
		return fail("update.not_available", fmt.Errorf("running %s, job was for %s", s.updateVersion, p.From))
	}
	row, err := s.loadUpdateCheck(ctx)
	if err != nil {
		return fail("update.internal", err)
	}
	if row.Error != "" || len(row.Raw) == 0 {
		return fail("update.not_available", nil)
	}
	r, err := update.Open(row.Raw, row.Sig, s.updateKeys)
	if err != nil {
		return fail("update.invalid_release", err)
	}
	if r.Version != p.Version {
		return fail("update.not_available", fmt.Errorf("checked %s, job for %s", r.Version, p.Version))
	}
	pre, err := s.prereleases(ctx)
	if err != nil {
		return fail("update.internal", err)
	}
	asset, err := r.For(s.updateVersion, s.updatePlatform, pre)
	if err != nil {
		return fail("update.not_available", err)
	}
	st, err := launcher.Load(s.cfg.DataDir)
	if err != nil {
		return fail("update.state_failed", err)
	}
	if containsVersion(st.Blocked, r.Version) {
		return fail("update.blocked", nil)
	}
	if st.Trial != nil {
		return fail("update.busy", nil)
	}
	kinds, err := s.activeJobKinds(ctx)
	if err != nil {
		return fail("update.internal", err)
	}
	for _, k := range []string{"backup", "git.deploy"} {
		if kinds[k] {
			return fail("update.conflict", errors.New(k))
		}
	}
	if s.restoreActive.Load() {
		return fail("update.conflict", errors.New("restore"))
	}
	need := s.updateDiskNeed(asset.Size)
	avail, err := s.updateFreeDisk(s.cfg.DataDir)
	if err != nil {
		return fail("update.internal", err)
	}
	if avail < need {
		return fail("update.disk_space", fmt.Errorf("need %d bytes, %d available", need, avail))
	}

	releases := launcher.Releases(s.cfg.DataDir)
	fetcher, err := s.newUpdateFetcher()
	if err != nil {
		return fail("update.internal", err)
	}
	bin, err := update.Fetch(ctx, fetcher, releases, r, asset)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, update.ErrMismatch) || errors.Is(err, errUpdateTooLarge) || errors.Is(err, errUpdateURL) {
			return fail("update.verify_failed", err)
		}
		return fail("update.download_failed", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	preflight := s.updatePreflight
	if preflight == nil {
		preflight = s.runUpdatePreflight
	}
	if err := preflight(ctx, bin, s.cfg.DataDir); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail("update.selfcheck_failed", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	controlDir := filepath.Join(s.cfg.DataDir, "control")
	snapshotName := launcher.SnapshotName(p.From, r.Version)
	snapshotPath := filepath.Join(controlDir, snapshotName)
	if err := os.Remove(snapshotPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail("update.snapshot_failed", err)
	}
	if err := s.db.Snapshot(ctx, snapshotPath); err != nil {
		return fail("update.snapshot_failed", err)
	}
	var fromInstalled *launcher.Installed
	if st.Healthy != nil && st.Healthy.Version == p.From {
		h := *st.Healthy
		fromInstalled = &h
	}
	rec := launcher.RollbackRecord{
		FromVersion: p.From, FromSchemaVersion: db.SchemaVersion(), FromInstalled: fromInstalled,
		ToVersion: r.Version, Snapshot: snapshotName,
	}
	// The snapshot was taken before this record is written, so restoring it when the trial
	// fails also brings back the rollback record of the update before.
	var prevRaw sql.NullString
	if err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, launcher.RollbackSettingKey).Scan(&prevRaw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fail("update.state_failed", err)
	}
	if err := s.saveRollback(ctx, rec); err != nil {
		return fail("update.state_failed", err)
	}
	st.Trial = &launcher.Trial{
		Installed: launcher.Installed{Version: r.Version, SHA256: asset.SHA256, Size: asset.Size},
		Attempts:  0,
		Snapshot:  snapshotName,
	}
	if err := st.Save(s.cfg.DataDir); err != nil {
		s.restoreRollbackRaw(ctx, prevRaw)
		return fail("update.state_failed", err)
	}
	prunePreUpdateSnapshots(controlDir, 2, snapshotName)
	s.recordUpdateAudit(context.WithoutCancel(ctx), p.Actor, p.IP, audit.OK,
		map[string]any{"from": p.From, "to": r.Version, "stage": "installed"})
	s.requestRestart()
	return nil
}

func containsVersion(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) requestRestart() {
	s.restartOnce.Do(func() { close(s.restart) })
}

var preUpdateSnapshotRe = regexp.MustCompile(`^pre-update-[a-z0-9.-]{1,80}\.db$`)

// prunePreUpdateSnapshots keeps the newest keep snapshots made before updates and never
// deletes protect.
func prunePreUpdateSnapshots(dir string, keep int, protect string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type snap struct {
		name string
		mod  time.Time
	}
	var snaps []snap
	for _, e := range entries {
		if e.IsDir() || !preUpdateSnapshotRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		snaps = append(snaps, snap{e.Name(), info.ModTime()})
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].mod.After(snaps[j].mod) })
	kept := 0
	if protect != "" {
		for _, x := range snaps {
			if x.name == protect {
				kept = 1 // the snapshot just taken is always kept
				break
			}
		}
	}
	for _, x := range snaps {
		if x.name == protect {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		_ = os.Remove(filepath.Join(dir, x.name))
	}
}

// --- health gate -------------------------------------------------------------------------

func (s *Server) onTrial() bool {
	if !update.ValidVersion(s.updateVersion) {
		return false
	}
	st, err := launcher.Load(s.cfg.DataDir)
	if err != nil || st.Trial == nil {
		return false
	}
	return st.Trial.Version == s.updateVersion
}

// markHealthy hands the release that is on trial to origin and to the next start: one atomic
// save with Healthy set from the trial and the trial cleared.
func (s *Server) markHealthy() error {
	st, err := launcher.Load(s.cfg.DataDir)
	if err != nil {
		return err
	}
	if st.Trial == nil {
		return nil
	}
	if st.Trial.Version != s.updateVersion {
		return fmt.Errorf("release state has %s on trial, running %s", st.Trial.Version, s.updateVersion)
	}
	h := st.Trial.Installed
	st.Healthy = &h
	st.Trial = nil
	return st.Save(s.cfg.DataDir)
}

func (s *Server) healthGate(ctx context.Context) error {
	timeout := s.healthGateTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	every := s.healthGateEvery
	if every <= 0 {
		every = time.Second
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var last error
	for {
		attemptCtx, cancel := context.WithTimeout(ctx, min(timeout, 30*time.Second))
		err := s.healthSelfTest(attemptCtx)
		cancel()
		if err == nil {
			if err := s.markHealthy(); err != nil {
				return fmt.Errorf("health gate: %w", err)
			}
			s.log.Info("release on trial is healthy", "version", s.updateVersion)
			return nil
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("health gate not passed within %s: %w", timeout, last)
		case <-ticker.C:
		}
	}
}

// probeControlHealth asks this process's own /api/health through the configured listen address,
// so the health gate only passes once the HTTP server is actually serving.
func (s *Server) probeControlHealth(ctx context.Context) error {
	addr := strings.TrimSpace(s.cfg.ControlAddr)
	if addr == "" || strings.HasSuffix(addr, ":0") {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/api/health", nil)
	if err != nil {
		return err
	}
	req.Host = s.cfg.PanelHost
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health answered HTTP %d", res.StatusCode)
	}
	return nil
}

// healthSelfTest checks that this release can do the work it is responsible for: the database
// accepts reads and writes, the content and manifest are readable and the content directory is
// writable, and the configured proxy answers an inspect request.
func (s *Server) healthSelfTest(ctx context.Context) error {
	if err := s.probeControlHealth(ctx); err != nil {
		return fmt.Errorf("health endpoint: %w", err)
	}
	if err := s.db.R.PingContext(ctx); err != nil {
		return fmt.Errorf("database read: %w", err)
	}
	// A real write, committed: a temporary table would not touch the database file.
	if err := s.db.Tx(ctx, func(t *sql.Tx) error {
		_, err := t.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('update_healthy_version', ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, s.updateVersion, s.nowMillis())
		return err
	}); err != nil {
		return fmt.Errorf("database write: %w", err)
	}
	contentDir := filepath.Join(s.cfg.DataDir, "content")
	m, err := manifest.Read(filepath.Join(contentDir, manifest.FileName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("manifest: %w", err)
	}
	reader, err := content.OpenReader(contentDir)
	if err != nil {
		return fmt.Errorf("content store: %w", err)
	}
	defer reader.Close()
	if m != nil {
		// One damaged site is not the release's fault and must not block updates for good; a release
		// that can read none of them is broken.
		readable, broken := 0, error(nil)
		for id, site := range m.Sites {
			if site.Index <= 0 {
				continue
			}
			if _, err := reader.LoadIndex(id, site.Index); err != nil {
				broken = fmt.Errorf("site %s index %d: %w", id, site.Index, err)
				continue
			}
			readable++
		}
		if readable == 0 && broken != nil {
			return broken
		}
	}
	probe := filepath.Join(contentDir, fmt.Sprintf(".selfcheck-%d", time.Now().UnixNano()))
	if m != nil {
		err = manifest.Write(probe, m)
	} else {
		err = fsutil.WriteFileAtomic(probe, []byte("ok"), 0o644)
	}
	if err != nil {
		return fmt.Errorf("manifest write: %w", err)
	}
	_ = os.Remove(probe)
	routes, err := s.desiredRoutes(ctx)
	if err != nil {
		return fmt.Errorf("proxy routes: %w", err)
	}
	for _, r := range routes {
		// A route that differs is put right after this check: the release may write it differently,
		// and nothing is reconciled while it is on trial.
		if _, err := s.provider.Inspect(ctx, r); err != nil {
			return fmt.Errorf("proxy inspect %s: %w", r.Site, err)
		}
	}
	return nil
}
