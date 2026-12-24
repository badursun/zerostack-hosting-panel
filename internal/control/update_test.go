package control

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/logging"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

type testKey struct {
	priv ed25519.PrivateKey
	keys update.Keys
}

func newTestKey(t *testing.T) testKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	text := update.KeyID(pub) + " " + base64.StdEncoding.EncodeToString(pub) + "\n"
	keys, err := update.ParseKeys(text)
	if err != nil {
		t.Fatal(err)
	}
	return testKey{priv: priv, keys: keys}
}

func (k testKey) release(version, assetURL string, data []byte, opt func(*update.Release)) ([]byte, []byte) {
	sum := sha256.Sum256(data)
	r := update.Release{
		Format: update.Format, Version: version, MinUpdatableFrom: "v0.1.0", SchemaVersion: 1,
		PublishedAt: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), Changelog: "## Changes\n- fixed things",
		Assets: map[string]update.Asset{
			"linux/amd64": {URL: assetURL, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))},
		},
	}
	if opt != nil {
		opt(&r)
	}
	raw, _ := json.Marshal(r)
	return raw, update.Sign(raw, k.priv)
}

type updateChannel struct {
	release []byte
	sig     []byte
}

type updateServer struct {
	srv        *httptest.Server
	stable     updateChannel
	prerelease updateChannel
	asset      []byte
	status     int
	hits       atomic.Int64
	assetURL   string
	assetBytes []byte
}

func newUpdateServer(t *testing.T) *updateServer {
	t.Helper()
	u := &updateServer{}
	write := func(w http.ResponseWriter, c updateChannel, name string) {
		if len(c.release) == 0 {
			http.NotFound(w, &http.Request{URL: &url.URL{Path: name}})
			return
		}
		if name == "release.json" {
			_, _ = w.Write(c.release)
			return
		}
		if len(c.sig) == 0 {
			http.NotFound(w, &http.Request{URL: &url.URL{Path: name}})
			return
		}
		_, _ = w.Write(c.sig)
	}
	u.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		if u.status != 0 {
			http.Error(w, "down", u.status)
			return
		}
		for channel, c := range map[string]updateChannel{
			updateChannelStable: u.stable, updateChannelPrerelease: u.prerelease,
		} {
			switch r.URL.Path {
			case "/" + channel + "/release.json":
				write(w, c, "release.json")
				return
			case "/" + channel + "/release.json.sig":
				write(w, c, "release.json.sig")
				return
			}
		}
		switch r.URL.Path {
		case "/asset":
			if u.assetBytes != nil {
				_, _ = w.Write(u.assetBytes)
			} else {
				_, _ = w.Write(u.asset)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	u.assetURL = u.srv.URL + "/asset"
	return u
}

func (u *updateServer) setChannel(channel string, k testKey, version string, data []byte, opt func(*update.Release)) {
	u.asset = data
	u.assetBytes = nil
	raw, sig := k.release(version, u.assetURL, data, opt)
	if channel == updateChannelPrerelease {
		u.prerelease = updateChannel{release: raw, sig: sig}
	} else {
		u.stable = updateChannel{release: raw, sig: sig}
	}
}

func (u *updateServer) set(k testKey, version string, data []byte, opt func(*update.Release)) {
	u.setChannel(updateChannelStable, k, version, data, opt)
}

func (u *updateServer) setPre(k testKey, version string, data []byte, opt func(*update.Release)) {
	u.setChannel(updateChannelPrerelease, k, version, data, opt)
}

func newUpdateEnv(t *testing.T, u *updateServer, keys update.Keys) *env {
	t.Helper()
	e := newEnvWith(t, func(c *config.Config) {
		c.UpdateMode = "in-app"
		c.UpdateURL = u.srv.URL
	})
	e.s.updateKeys = keys
	e.s.updateVersion = "v0.1.0"
	e.s.imageVersion = "v0.1.0"
	e.s.updatePlatform = "linux/amd64"
	e.s.updateHTTP = u.srv.Client()
	e.s.updateFreeDisk = func(string) (int64, error) { return 1 << 40, nil }
	e.s.updatePreflight = func(ctx context.Context, bin, dataDir string) error { return nil }
	if err := os.MkdirAll(launcher.Releases(e.s.cfg.DataDir), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) postJSON(cookie *http.Cookie, csrf, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: "POST", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
}

func (e *env) putJSON(cookie *http.Cookie, csrf, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: "PUT", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
}

func (e *env) getJSON(cookie *http.Cookie, path string) *httptest.ResponseRecorder {
	return e.do(req{method: "GET", path: path, cookie: cookie})
}

func TestUpdateCheckVerifiesAndCaches(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("new binary"), nil)
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()

	rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != 200 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeBody(t, rec)
	if v["available"] != true || v["checked_at"].(float64) == 0 {
		t.Fatalf("check result: %v", v)
	}
	rel := v["release"].(map[string]any)
	if rel["version"] != "v0.2.0" || !strings.Contains(rel["changelog"].(string), "fixed things") {
		t.Fatalf("release: %v", rel)
	}
	// Cached: GET answers from the database without another request.
	hits := u.hits.Load()
	rec = e.getJSON(cookie, "/api/update")
	if rec.Code != 200 || decodeBody(t, rec)["available"] != true || u.hits.Load() != hits {
		t.Fatalf("cached view: %d %s", rec.Code, rec.Body.String())
	}
	var audited int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'update.check' AND result = 'ok'`).Scan(&audited); err != nil || audited == 0 {
		t.Fatalf("manual check was not audited: %d %v", audited, err)
	}
}

func TestUpdateCheckSignatureMismatchIsTransient(t *testing.T) {
	t.Parallel()
	k := newTestKey(t)
	other := newTestKey(t)
	for name, setup := range map[string]func(*updateServer){
		"tampered release": func(u *updateServer) {
			u.set(k, "v0.2.0", []byte("bin"), nil)
			u.stable.release = append([]byte(" "), u.stable.release...)
		},
		"wrong key": func(u *updateServer) {
			u.set(other, "v0.2.0", []byte("bin"), nil)
		},
		"invalid release": func(u *updateServer) {
			u.set(k, "v0.2.0", []byte("bin"), func(r *update.Release) { r.Assets = nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdateServer(t)
			setup(u)
			e := newUpdateEnv(t, u, k.keys)
			cookie, csrf := e.login()
			rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
			wantCode, wantStatus := "update.channel_updating", http.StatusServiceUnavailable
			if name == "invalid release" {
				wantCode, wantStatus = "update.invalid_release", http.StatusUnprocessableEntity
			}
			if rec.Code != wantStatus || errCode(t, rec) != wantCode {
				t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
			}
			v := decodeBody(t, e.getJSON(cookie, "/api/update"))
			if v["check_error"] != wantCode || v["available"] != false {
				t.Fatalf("cached error: %v", v)
			}
			if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.not_available" {
				t.Fatalf("apply after failed check: %d %s", rec.Code, rec.Body.String())
			}
			if _, err := os.Stat(launcher.Releases(e.s.cfg.DataDir)); !os.IsNotExist(err) && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUpdateCheckSemanticReasonsAndPrereleases(t *testing.T) {
	t.Parallel()
	k := newTestKey(t)
	cases := []struct {
		name, reason string
		build        func(*updateServer)
	}{
		{"not newer", "update.not_newer", func(u *updateServer) { u.set(k, "v0.1.0", []byte("bin"), nil) }},
		{"too old", "update.too_old", func(u *updateServer) {
			u.set(k, "v0.2.0", []byte("bin"), func(r *update.Release) { r.MinUpdatableFrom = "v0.2.0" })
		}},
		{"no asset", "update.no_asset", func(u *updateServer) {
			u.set(k, "v0.2.0", []byte("bin"), func(r *update.Release) {
				r.Assets = map[string]update.Asset{"darwin/arm64": r.Assets["linux/amd64"]}
			})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := newUpdateServer(t)
			c.build(u)
			e := newUpdateEnv(t, u, k.keys)
			cookie, csrf := e.login()
			if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
				t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
			}
			v := decodeBody(t, e.getJSON(cookie, "/api/update"))
			if v["available"] != false || v["available_reason"] != c.reason {
				t.Fatalf("view: %v", v)
			}
		})
	}

	t.Run("prerelease setting", func(t *testing.T) {
		u := newUpdateServer(t)
		u.set(k, "v0.1.0", []byte("stable bin"), nil)
		u.setPre(k, "v0.2.0-rc.1", []byte("rc bin"), nil)
		e := newUpdateEnv(t, u, k.keys)
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
			t.Fatalf("check stable: %d %s", rec.Code, rec.Body.String())
		}
		v := decodeBody(t, e.getJSON(cookie, "/api/update"))
		if v["available"] != false || v["available_reason"] != "update.not_newer" || v["prereleases"] != false {
			t.Fatalf("default view: %v", v)
		}
		rec := e.putJSON(cookie, csrf, "/api/update/settings", `{"prereleases":true}`)
		if rec.Code != 200 {
			t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
		}
		v = decodeBody(t, rec)
		if v["prereleases"] != true || v["checked_at"] != float64(0) || v["available"] != false {
			t.Fatalf("settings switch must clear the other channel's cache: %v", v)
		}
		rec = e.postJSON(cookie, csrf, "/api/update/check", `{}`)
		if rec.Code != 200 {
			t.Fatalf("check prerelease: %d %s", rec.Code, rec.Body.String())
		}
		v = decodeBody(t, rec)
		if v["available"] != true || v["prereleases"] != true || (v["release"].(map[string]any))["version"] != "v0.2.0-rc.1" {
			t.Fatalf("after enabling prereleases: %v", v)
		}
		var audited int
		if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'update.settings' AND result = 'ok'`).Scan(&audited); err != nil || audited == 0 {
			t.Fatalf("settings change was not audited: %d %v", audited, err)
		}
		if rec := e.putJSON(cookie, csrf, "/api/update/settings", `{}`); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "update.invalid_setting" {
			t.Fatalf("missing field: %d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestUpdateModesAndSupport(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("bin"), nil)

	t.Run("off makes no requests", func(t *testing.T) {
		e := newUpdateEnv(t, u, k.keys)
		e.s.cfg.UpdateMode = "off"
		e.s.updateHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("outbound request while updates are off")
			return nil, nil
		})}
		cookie, csrf := e.login()
		v := decodeBody(t, e.getJSON(cookie, "/api/update"))
		if v["supported"] != false || v["reason"] != "update.disabled" || v["mode"] != "off" {
			t.Fatalf("view: %v", v)
		}
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.disabled" {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.disabled" {
			t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
		}
		if err := e.s.updateCheckJob(context.Background(), nil); err != nil {
			t.Fatalf("scheduled check: %v", err)
		}
		if u.hits.Load() != 0 {
			t.Fatalf("made %d requests with updates off", u.hits.Load())
		}
	})

	t.Run("image mode notifies only", func(t *testing.T) {
		e := newUpdateEnv(t, u, k.keys)
		e.s.cfg.UpdateMode = "image"
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 || decodeBody(t, rec)["available"] != true {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.image_mode" {
			t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("development build", func(t *testing.T) {
		e := newUpdateEnv(t, u, k.keys)
		e.s.updateVersion = "dev"
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.unsupported" {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("darwin build", func(t *testing.T) {
		e := newUpdateEnv(t, u, k.keys)
		e.s.updatePlatform = "darwin/arm64"
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.unsupported" {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("no key", func(t *testing.T) {
		e := newUpdateEnv(t, u, nil)
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.no_key" {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUpdateCheckFetchFailure(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.status = http.StatusInternalServerError
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()
	rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != http.StatusBadGateway || errCode(t, rec) != "update.fetch_failed" {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeBody(t, e.getJSON(cookie, "/api/update"))
	if v["check_error"] != "update.fetch_failed" {
		t.Fatalf("view: %v", v)
	}
}

func TestUpdateFetcherRefusesOtherHostsAndRedirects(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	e := newUpdateEnv(t, u, k.keys)
	f, err := e.s.newUpdateFetcher()
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"https://evil.example.com/x", "http://127.0.0.1/x", "https://user:pass@127.0.0.1/x"} {
		// base is https://127.0.0.1:<port>; another host must be refused.
		if raw == "http://127.0.0.1/x" {
			// base is https, so plain http is not allowed even on localhost unless configured so.
		}
		if _, err := f.getBytes(context.Background(), raw, 1024); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	// A redirect to another host is checked on every step.
	redir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/asset", http.StatusFound)
	}))
	defer redir.Close()
	e.s.updateURLForTest(redir.URL)
	f2, err := e.s.newUpdateFetcher()
	if err != nil {
		t.Fatal(err)
	}
	f2.client = redir.Client()
	if _, err := f2.getBytes(context.Background(), redir.URL+"/release.json", 1024); err == nil {
		t.Fatal("followed a redirect to another host")
	}
}

// updateURLForTest sets the base URL without touching the public config shape.
func (s *Server) updateURLForTest(u string) { s.cfg.UpdateURL = u }

func TestUpdateApplyRejections(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("bin"), nil)
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()

	// No check yet.
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.not_available" {
		t.Fatalf("before check: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	// Wrong password is not a 401 (that would log the panel out).
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"password":"wrong"}`); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "update.invalid_password" {
		t.Fatalf("wrong password: %d %s", rec.Code, rec.Body.String())
	}
	// Only the version that was shown for approval.
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.1.9","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.release_changed" {
		t.Fatalf("another version: %d %s", rec.Code, rec.Body.String())
	}
	// Disk space.
	e.s.updateFreeDisk = func(string) (int64, error) { return 1, nil }
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.disk_space" {
		t.Fatalf("disk: %d %s", rec.Code, rec.Body.String())
	}
	e.s.updateFreeDisk = func(string) (int64, error) { return 1 << 40, nil }
	// A backup scheduled for the future does not block an update.
	future := time.Now().Add(6 * time.Hour)
	if _, err := e.s.jobs.Enqueue(context.Background(), "backup", "scheduled-future", struct{}{}, future); err != nil {
		t.Fatal(err)
	}
	rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("future scheduled backup blocked apply: %d %s", rec.Code, rec.Body.String())
	}
	e.s.db.W.Exec(`DELETE FROM jobs WHERE kind = 'update'`)
	e.s.db.W.Exec(`DELETE FROM jobs WHERE kind = 'backup' AND key = 'scheduled-future'`)
	// Backup running.
	if _, err := e.s.jobs.Enqueue(context.Background(), "backup", "", struct{}{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	rec = e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`)
	if rec.Code != http.StatusConflict || errCode(t, rec) != "update.conflict" {
		t.Fatalf("backup: %d %s", rec.Code, rec.Body.String())
	}
	if params, _ := decodeBody(t, rec)["error"].(map[string]any)["params"].(map[string]any); params["kind"] != "backup" {
		t.Fatalf("conflict params: %v", rec.Body.String())
	}
	// Clear the backup job, then a git deploy blocks.
	e.s.db.W.Exec(`DELETE FROM jobs WHERE kind = 'backup'`)
	if _, err := e.s.jobs.Enqueue(context.Background(), "git.deploy", "x", struct{}{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.conflict" {
		t.Fatalf("deploy: %d %s", rec.Code, rec.Body.String())
	}
	e.s.db.W.Exec(`DELETE FROM jobs WHERE kind = 'git.deploy'`)
	// Blocked version.
	st, _ := launcher.Load(e.s.cfg.DataDir)
	st.Blocked = []string{"v0.2.0"}
	if err := st.Save(e.s.cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.blocked" {
		t.Fatalf("blocked: %d %s", rec.Code, rec.Body.String())
	}
	st.Blocked = nil
	if err := st.Save(e.s.cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	// A restore running blocks apply.
	e.s.restoreActive.Store(true)
	rec = e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`)
	if rec.Code != http.StatusConflict || errCode(t, rec) != "update.conflict" {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	e.s.restoreActive.Store(false)
	// Two apply clicks: one job.
	rec = e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusConflict || errCode(t, rec) != "update.busy" {
		t.Fatalf("second apply: %d %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateApplyJobInstallsTrial(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	data := []byte("#!/bin/sh\necho new\n")
	u.set(k, "v0.2.0", data, nil)
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()
	if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	var preflightBin, preflightDir string
	e.s.updatePreflight = func(ctx context.Context, bin, dataDir string) error {
		preflightBin, preflightDir = bin, dataDir
		return nil
	}
	// An older snapshot exists and must be pruned (only the last two are kept).
	controlDir := filepath.Join(e.s.cfg.DataDir, "control")
	for i, name := range []string{"pre-update-v0.0.1-to-v0.0.2.db", "pre-update-v0.0.2-to-v0.0.3.db"} {
		p := filepath.Join(controlDir, name)
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(time.Duration(-10+i) * time.Hour)
		_ = os.Chtimes(p, old, old)
	}
	// A record of an earlier update exists; the snapshot must keep it for a failed trial.
	oldRec, _ := json.Marshal(launcher.RollbackRecord{FromVersion: "v0.0.1", FromSchemaVersion: 1, ToVersion: "v0.1.0", Snapshot: "old.db"})
	if _, err := e.s.db.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 1)`, launcher.RollbackSettingKey, string(oldRec)); err != nil {
		t.Fatal(err)
	}
	rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if preflightBin == "" || preflightDir != e.s.cfg.DataDir {
		t.Fatalf("preflight not run: bin=%q dir=%q", preflightBin, preflightDir)
	}
	wantBin := update.BinaryPath(launcher.Releases(e.s.cfg.DataDir), "v0.2.0")
	if preflightBin != wantBin {
		t.Fatalf("preflight bin %q, want %q", preflightBin, wantBin)
	}
	if b, err := os.ReadFile(wantBin); err != nil || string(b) != string(data) {
		t.Fatalf("installed binary: %v %q", err, b)
	}
	st, err := launcher.Load(e.s.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Trial == nil || st.Trial.Version != "v0.2.0" || st.Trial.Snapshot != "pre-update-v0.1.0-to-v0.2.0.db" || st.Trial.Attempts != 0 {
		t.Fatalf("state: %+v %+v", st, st.Trial)
	}
	if _, err := os.Stat(filepath.Join(controlDir, st.Trial.Snapshot)); err != nil {
		t.Fatalf("snapshot missing: %v", err)
	}
	snapRaw, ok, err := db.ReadSetting(context.Background(), filepath.Join(controlDir, st.Trial.Snapshot), launcher.RollbackSettingKey)
	if err != nil || !ok {
		t.Fatalf("snapshot rollback record: ok=%v err=%v", ok, err)
	}
	if snapRec, err := launcher.ParseRollback(snapRaw); err != nil || snapRec.ToVersion != "v0.1.0" || snapRec.FromVersion != "v0.0.1" {
		t.Fatalf("snapshot rollback record: %+v %v", snapRec, err)
	}
	// Old snapshots pruned to the last two (the new one and the newest old one).
	entries, _ := os.ReadDir(controlDir)
	var snaps []string
	for _, x := range entries {
		if strings.HasPrefix(x.Name(), "pre-update-") {
			snaps = append(snaps, x.Name())
		}
	}
	if len(snaps) != 2 {
		t.Fatalf("snapshots: %v", snaps)
	}
	rb, ok, err := e.s.loadRollback(context.Background())
	if err != nil || !ok || rb.FromVersion != "v0.1.0" || rb.ToVersion != "v0.2.0" || rb.Snapshot != st.Trial.Snapshot {
		t.Fatalf("rollback record: %+v ok=%v err=%v", rb, ok, err)
	}
	// The restart is requested (exit 75 is mapped in main).
	select {
	case <-e.s.restart:
	default:
		t.Fatal("restart was not requested")
	}
	// The success is audited with from/to.
	var n int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'update.apply' AND result = 'ok'`).Scan(&n); err != nil || n < 2 {
		t.Fatalf("audit rows: %d %v", n, err)
	}
	// The job is done and the view reports it.
	jv, _ := e.s.updateView(context.Background())
	if jv.Job.State != "done" || jv.Job.Version != "v0.2.0" {
		t.Fatalf("job view: %+v", jv.Job)
	}
}

func TestUpdateApplyJobFailuresLeaveStateUntouched(t *testing.T) {
	t.Parallel()
	t.Run("asset hash mismatch", func(t *testing.T) {
		u := newUpdateServer(t)
		k := newTestKey(t)
		u.set(k, "v0.2.0", []byte("expected"), nil)
		u.assetBytes = []byte("tampered")
		e := newUpdateEnv(t, u, k.keys)
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
		}
		if err := e.s.jobs.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertUpdateJobFailed(t, e, "update.verify_failed")
	})

	t.Run("download fails", func(t *testing.T) {
		u := newUpdateServer(t)
		k := newTestKey(t)
		u.set(k, "v0.2.0", []byte("expected"), nil)
		e := newUpdateEnv(t, u, k.keys)
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
		if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
		}
		u.status = http.StatusInternalServerError
		if err := e.s.jobs.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertUpdateJobFailed(t, e, "update.download_failed")
	})

	t.Run("preflight fails", func(t *testing.T) {
		u := newUpdateServer(t)
		k := newTestKey(t)
		u.set(k, "v0.2.0", []byte("binary"), nil)
		e := newUpdateEnv(t, u, k.keys)
		cookie, csrf := e.login()
		if rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`); rec.Code != 200 {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
		e.s.updatePreflight = func(context.Context, string, string) error {
			return errUpdateURL // any error
		}
		if rec := e.postJSON(cookie, csrf, "/api/update/apply", `{"version":"v0.2.0","password":"`+password+`"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
		}
		if err := e.s.jobs.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertUpdateJobFailed(t, e, "update.selfcheck_failed")
	})
}

func assertUpdateJobFailed(t *testing.T, e *env, want string) {
	t.Helper()
	st, err := launcher.Load(e.s.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Trial != nil || st.Healthy != nil {
		t.Fatalf("state changed: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(e.s.cfg.DataDir, "control", "pre-update-v0.1.0-to-v0.2.0.db")); !os.IsNotExist(err) {
		t.Fatalf("snapshot left behind: %v", err)
	}
	select {
	case <-e.s.restart:
		t.Fatal("restart requested after a failed update")
	default:
	}
	var state, lastErr string
	if err := e.s.db.R.QueryRow(`SELECT state, last_error FROM jobs WHERE kind = 'update' ORDER BY id DESC LIMIT 1`).Scan(&state, &lastErr); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || lastErr != want {
		t.Fatalf("job: %s %q, want failed %q", state, lastErr, want)
	}
	v, _ := e.s.updateView(context.Background())
	if v.Job.State != "failed" || v.Job.Error != want {
		t.Fatalf("view job: %+v", v.Job)
	}
	var n int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'update.apply' AND result = 'failed'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("failure not audited: %d %v", n, err)
	}
}

func TestUpdateRunReturnsRestartError(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("binary"), nil)
	e := newUpdateEnv(t, u, k.keys)
	e.s.cfg.ControlAddr = "127.0.0.1:0"
	e.s.requestRestart()
	err := e.s.Run(context.Background())
	if err != ErrRestartForUpdate {
		t.Fatalf("Run: %v, want ErrRestartForUpdate", err)
	}
}

func TestHealthGateMarksHealthy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := os.MkdirAll(launcher.Releases(e.s.cfg.DataDir), 0o755); err != nil {
		t.Fatal(err)
	}
	installed := launcher.Installed{Version: "v0.2.0", SHA256: strings.Repeat("a", 64), Size: 10}
	old := launcher.Installed{Version: "v0.1.0", SHA256: strings.Repeat("b", 64), Size: 9}
	if err := (launcher.State{Healthy: &old, Trial: &launcher.Trial{Installed: installed, Attempts: 1, Snapshot: "pre-update-v0.1.0-to-v0.2.0.db"}, Blocked: []string{"v0.0.9"}}).Save(e.s.cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	e.s.updateVersion = "v0.2.0"
	e.s.healthGateTimeout = time.Second
	e.s.healthGateEvery = 10 * time.Millisecond
	if v, err := e.s.updateView(context.Background()); err != nil || !v.Trial {
		t.Fatalf("view on trial: %+v %v", v, err)
	}
	if err := e.s.healthGate(context.Background()); err != nil {
		t.Fatalf("health gate: %v", err)
	}
	if v, err := e.s.updateView(context.Background()); err != nil || v.Trial {
		t.Fatalf("view once healthy: %+v %v", v, err)
	}
	st, err := launcher.Load(e.s.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Trial != nil || st.Healthy == nil || st.Healthy.Version != "v0.2.0" || st.Healthy.SHA256 != installed.SHA256 {
		t.Fatalf("state: %+v", st)
	}
	if len(st.Blocked) != 1 || st.Blocked[0] != "v0.0.9" {
		t.Fatalf("blocked: %v", st.Blocked)
	}
}

func TestHealthGateTimesOutAndKeepsTrial(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := os.MkdirAll(launcher.Releases(e.s.cfg.DataDir), 0o755); err != nil {
		t.Fatal(err)
	}
	installed := launcher.Installed{Version: "v0.2.0", SHA256: strings.Repeat("a", 64), Size: 10}
	trial := launcher.State{Trial: &launcher.Trial{Installed: installed, Attempts: 1, Snapshot: "pre-update-v0.1.0-to-v0.2.0.db"}}
	if err := trial.Save(e.s.cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	// Corrupt the manifest so the self-test cannot pass.
	if err := os.WriteFile(filepath.Join(e.s.cfg.DataDir, "content", "manifest.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.s.updateVersion = "v0.2.0"
	e.s.healthGateTimeout = 80 * time.Millisecond
	e.s.healthGateEvery = 10 * time.Millisecond
	if err := e.s.healthGate(context.Background()); err == nil {
		t.Fatal("health gate passed with a broken manifest")
	}
	st, err := launcher.Load(e.s.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Trial == nil || st.Healthy != nil {
		t.Fatalf("state: %+v", st)
	}
}

func TestTrialDelaysWriteJobsUntilHealthy(t *testing.T) {
	e := newEnv(t)
	if err := os.MkdirAll(launcher.Releases(e.s.cfg.DataDir), 0o755); err != nil {
		t.Fatal(err)
	}
	e.s.cfg.ControlAddr = "127.0.0.1:0"
	e.s.cfg.ShutdownIn = 200 * time.Millisecond
	e.s.updateVersion = "v0.2.0"
	e.s.healthGateTimeout = 3 * time.Second
	e.s.healthGateEvery = 10 * time.Millisecond
	installed := launcher.Installed{Version: "v0.2.0", SHA256: strings.Repeat("a", 64), Size: 10}
	if err := (launcher.State{Trial: &launcher.Trial{Installed: installed, Attempts: 1, Snapshot: "pre-update-v0.1.0-to-v0.2.0.db"}}).Save(e.s.cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.s.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := launcher.Load(e.s.cfg.DataDir)
		if st.Trial == nil && st.Healthy != nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("health gate did not pass")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Jobs only start after the gate; the startup reminder is queued then.
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var n int
		e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = 'mail.reminders'`).Scan(&n)
		if n > 0 {
			break
		}
		if time.Now().After(end) {
			cancel()
			t.Fatal("write jobs did not start after the health gate")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestOffModeQueuedUpdateJobMakesNoRequests(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	raw, sig := k.release("v0.2.0", u.assetURL, []byte("bin"), nil)
	e := newUpdateEnv(t, u, k.keys)
	if err := e.s.saveUpdateCheck(context.Background(), updateCheckRow{CheckedAt: 1, Raw: raw, Sig: sig}); err != nil {
		t.Fatal(err)
	}
	id, err := e.s.jobs.Enqueue(context.Background(), updateJobKind, "apply", updateApplyPayload{Version: "v0.2.0", From: "v0.1.0"}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// The mode was switched to off before the queued job ran (e.g. after a restart).
	e.s.cfg.UpdateMode = "off"
	e.s.updateHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("outbound request while updates are off")
		return nil, nil
	})}
	if err := e.s.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var state, lastErr string
	if err := e.s.db.R.QueryRow(`SELECT state, last_error FROM jobs WHERE id = ?`, id).Scan(&state, &lastErr); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || lastErr != "update.disabled" {
		t.Fatalf("job: %s %q", state, lastErr)
	}
	if u.hits.Load() != 0 {
		t.Fatalf("made %d requests", u.hits.Load())
	}
	if st, _ := launcher.Load(e.s.cfg.DataDir); st.Trial != nil {
		t.Fatalf("state changed: %+v", st)
	}
}

func TestRunUpdatePreflightCallsSelfcheckAndOriginSelfTest(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "newbinary")
	logFile := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\n" +
		"echo \"$@\" >> " + logFile + "\n" +
		"if [ \"$1\" = origin ] && [ -n \"$FAIL_ORIGIN\" ]; then echo 'origin broke' >&2; exit 1; fi\n" +
		"exit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	oldArgs := os.Args
	os.Args = []string{"zerostack", "control", "--config", "/etc/zerostack.env"}
	defer func() { os.Args = oldArgs }()

	if err := e.s.runUpdatePreflight(context.Background(), bin, "/data/dir"); err != nil {
		t.Fatalf("preflight: %v", err)
	}
	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("calls: %q", lines)
	}
	if lines[0] != "selfcheck --data-dir /data/dir --db-copy" {
		t.Fatalf("selfcheck args: %q", lines[0])
	}
	if lines[1] != "origin --config /etc/zerostack.env --selftest" {
		t.Fatalf("origin args: %q", lines[1])
	}
	t.Setenv("FAIL_ORIGIN", "1")
	if err := e.s.runUpdatePreflight(context.Background(), bin, "/data/dir"); err == nil || !strings.Contains(err.Error(), "origin self-test") {
		t.Fatalf("failing origin: %v", err)
	}
}

func TestStaleUpdateJobIsFailedOnStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &config.Config{
		DataDir: dir, PanelHost: panelHost, SecretKey: config.NewSecret("ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE="),
		TrustedProxies: "10.0.0.0/8", SessionIdle: 2 * time.Hour, SessionMax: 12 * time.Hour,
		HSTS: true, Location: time.UTC, ShutdownIn: time.Second, MaxUpload: 64 << 20,
	}
	s1, err := New(context.Background(), cfg, logging.New(&bytes.Buffer{}, "json", "error"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s1.jobs.Enqueue(context.Background(), updateJobKind, "apply", updateApplyPayload{Version: "v0.2.0", From: "v0.1.0"}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	s1.Close()
	s2, err := New(context.Background(), cfg, logging.New(&bytes.Buffer{}, "json", "error"))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var state, lastErr string
	if err := s2.db.R.QueryRow(`SELECT state, last_error FROM jobs WHERE id = ?`, id).Scan(&state, &lastErr); err != nil {
		t.Fatal(err)
	}
	if state != "failed" || lastErr != "update.interrupted" {
		t.Fatalf("job: %s %q", state, lastErr)
	}
}

func TestUpdateCheckNoReleaseIsNotAFetchFailure(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()
	rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != http.StatusNotFound || errCode(t, rec) != "update.no_release" {
		t.Fatalf("check with no release: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeBody(t, e.getJSON(cookie, "/api/update"))
	if v["check_error"] != "update.no_release" || v["available"] != false {
		t.Fatalf("view with no release: %v", v)
	}
	if u.hits.Load() != 1 {
		// Only release.json was requested; no signature request follows a 404.
		t.Fatalf("requests with no release: %d", u.hits.Load())
	}
}

func TestUpdateCheckMissingSignatureIsInvalidRelease(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("bin"), nil)
	u.stable.sig = nil
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()
	rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "update.invalid_release" {
		t.Fatalf("missing signature: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeBody(t, e.getJSON(cookie, "/api/update"))
	if v["check_error"] != "update.invalid_release" || v["available"] != false {
		t.Fatalf("view with missing signature: %v", v)
	}
}

func TestUpdateCheckSwitchesChannelsAndClearsCache(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("stable bin"), nil)
	u.setPre(k, "v0.3.0-rc.1", []byte("rc bin"), nil)
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()

	checkVersion := func(want string) updateView {
		t.Helper()
		rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
		if rec.Code != 200 {
			t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
		}
		v, err := updateViewFrom(t, rec)
		if err != nil || v.Release.Version != want || !v.Available {
			t.Fatalf("checked release: %+v err=%v, want %s", v, err, want)
		}
		return v
	}

	checkVersion("v0.2.0")
	rec := e.putJSON(cookie, csrf, "/api/update/settings", `{"prereleases":true}`)
	if rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeBody(t, rec)
	if v["prereleases"] != true || v["checked_at"] != float64(0) || v["available"] != false {
		t.Fatalf("stale stable result kept after enabling pre-releases: %v", v)
	}
	checkVersion("v0.3.0-rc.1")

	rec = e.putJSON(cookie, csrf, "/api/update/settings", `{"prereleases":false}`)
	if rec.Code != 200 {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	v = decodeBody(t, rec)
	if v["prereleases"] != false || v["checked_at"] != float64(0) || v["available"] != false {
		t.Fatalf("stale pre-release result kept after disabling: %v", v)
	}
	checkVersion("v0.2.0")
}

func TestUpdateChannelRejectsOlderSignedRelease(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("stable bin"), nil)
	e := newUpdateEnv(t, u, k.keys)
	e.s.updateVersion = "v0.3.0"
	cookie, csrf := e.login()
	rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != 200 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	v, err := updateViewFrom(t, rec)
	if err != nil || v.Available || v.AvailableReason != "update.not_newer" || v.Release.Version != "v0.2.0" {
		t.Fatalf("replayed older release: %+v err=%v", v, err)
	}
}

func updateViewFrom(t *testing.T, rec *httptest.ResponseRecorder) (updateView, error) {
	t.Helper()
	var v updateView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		return v, err
	}
	return v, nil
}

func TestUpdateCheckSignatureMismatchRetriesOnNextCheck(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	u.set(k, "v0.2.0", []byte("new binary"), nil)
	good := u.stable
	// The workflow writes the signature before the description: simulate that window with
	// the old description and the new signature.
	u.set(k, "v0.1.5", []byte("old binary"), nil)
	u.stable.sig = good.sig
	e := newUpdateEnv(t, u, k.keys)
	cookie, csrf := e.login()
	rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != http.StatusServiceUnavailable || errCode(t, rec) != "update.channel_updating" {
		t.Fatalf("mismatched channel pair: %d %s", rec.Code, rec.Body.String())
	}
	v := decodeBody(t, e.getJSON(cookie, "/api/update"))
	if v["check_error"] != "update.channel_updating" || v["available"] != false {
		t.Fatalf("view during channel update: %v", v)
	}
	// The next check retries and accepts the completed pair; no manual cache clearing needed.
	u.stable = good
	rec = e.postJSON(cookie, csrf, "/api/update/check", `{}`)
	if rec.Code != 200 {
		t.Fatalf("check after channel update: %d %s", rec.Code, rec.Body.String())
	}
	v = decodeBody(t, rec)
	if v["check_error"] != "" || v["available"] != true || (v["release"].(map[string]any))["version"] != "v0.2.0" {
		t.Fatalf("view after channel update: %v", v)
	}
}

func TestUpdateChannelURLAlreadyEndingInChannelIsNotDoubled(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, channel string
		prerelease    bool
		setup         func(*updateServer, testKey)
	}{
		{"stable", updateChannelStable, false, func(u *updateServer, k testKey) { u.set(k, "v0.2.0", []byte("bin"), nil) }},
		{"prerelease", updateChannelPrerelease, true, func(u *updateServer, k testKey) { u.setPre(k, "v0.2.0-rc.1", []byte("bin"), nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUpdateServer(t)
			k := newTestKey(t)
			tc.setup(u, k)
			e := newUpdateEnv(t, u, k.keys)
			if err := e.s.setPrereleases(context.Background(), tc.prerelease); err != nil {
				t.Fatal(err)
			}
			e.s.cfg.UpdateURL = u.srv.URL + "/" + tc.channel
			cookie, csrf := e.login()
			for i := 0; i < 2; i++ {
				rec := e.postJSON(cookie, csrf, "/api/update/check", `{}`)
				if rec.Code != 200 {
					t.Fatalf("check %d: %d %s", i+1, rec.Code, rec.Body.String())
				}
				v := decodeBody(t, rec)
				if v["available"] != true || (v["release"].(map[string]any))["version"] == "" {
					t.Fatalf("check %d view: %v", i+1, v)
				}
			}
			if got := strings.Count(e.logs.String(), "ZEROSTACK_UPDATE_URL already names an update channel"); got != 1 {
				t.Fatalf("legacy channel URL warnings: %d in %s", got, e.logs.String())
			}
		})
	}
}

func TestUpdateViewReportsImageVersion(t *testing.T) {
	t.Parallel()
	u := newUpdateServer(t)
	k := newTestKey(t)
	e := newUpdateEnv(t, u, k.keys)
	e.s.updateVersion = "v0.3.0"
	e.s.imageVersion = "v0.1.0-rc.1"
	cookie, _ := e.login()
	v := decodeBody(t, e.getJSON(cookie, "/api/update"))
	if v["version"] != "v0.3.0" || v["image_version"] != "v0.1.0-rc.1" {
		t.Fatalf("update view versions: %v", v)
	}
}
