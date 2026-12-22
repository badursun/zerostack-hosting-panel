package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

func buildVersion(t *testing.T, version string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "zerostack")
	cmd := exec.Command("go", "build", "-ldflags", "-X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Version="+version, "-o", out, ".")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", version, err, b)
	}
	return out
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// The real binaries: origin goes from one version to the next under load, in the same process and
// without a failed request. A version that cannot serve never gets its turn.
func TestOriginHandsOverUnderLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	var first, second string
	var wg sync.WaitGroup
	wg.Go(func() { first = buildVersion(t, "v0.1.0") })
	wg.Go(func() { second = buildVersion(t, "v0.2.0") })
	wg.Wait()
	if first == "" || second == "" {
		t.FailNow()
	}

	const site = "s_0123456789abcdef0123"
	dir := t.TempDir()
	store, err := testsite.Build(dir, testsite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("0123456789abcdef", 4<<16) // 4 MiB, read slowly
	if err := store.Publish(site, map[string][]byte{"/index.html": []byte("<h1>hello</h1>"), "/large.bin": []byte(large)}, nil, manifest.StateActive); err != nil {
		t.Fatal(err)
	}
	store.Manifest().Hosts["handover.example.com"] = manifest.Host{Site: site}
	if err := store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	const host = "handover.example.com"

	install := func(version string, body []byte) launcher.Installed {
		t.Helper()
		path := update.BinaryPath(launcher.Releases(dir), version)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		return launcher.Installed{Version: version, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}
	}
	release := func(i launcher.Installed) {
		t.Helper()
		if err := (launcher.State{Healthy: &i}).Save(dir); err != nil {
			t.Fatal(err)
		}
	}

	addr, admin := freeAddr(t), freeAddr(t)
	var log logBuffer
	cmd := exec.Command(first, "origin")
	cmd.Env = append(os.Environ(), "ZEROSTACK_DATA_DIR="+dir, "ZEROSTACK_ORIGIN_ADDR="+addr, "ZEROSTACK_ORIGIN_ADMIN_ADDR="+admin)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- cmd.Wait() }()
	defer func() {
		_ = cmd.Process.Kill()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	version := func() string {
		res, err := http.Get("http://" + admin + "/healthz")
		if err != nil {
			return ""
		}
		defer res.Body.Close()
		var v struct{ Version string }
		_ = json.NewDecoder(res.Body).Decode(&v)
		return v.Version
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("waited in vain: %s", what)
			}
		}
	}
	wait("the first version", func() bool { return version() == "v0.1.0" })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var done, failed atomic.Int64
	var lastErr atomic.Value
	get := func(c *http.Client, path string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
		if err != nil {
			return nil, err
		}
		req.Host = host
		return c.Do(req)
	}
	var load sync.WaitGroup
	for i := range 8 {
		// Half of them keep their connection, as a proxy does; the others make a new one each time.
		c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: i%2 == 0}}
		load.Go(func() {
			for ctx.Err() == nil {
				res, err := get(c, "/")
				if err == nil {
					var b []byte
					b, err = io.ReadAll(res.Body)
					res.Body.Close()
					if err == nil && (res.StatusCode != 200 || string(b) != "<h1>hello</h1>") {
						err = fmt.Errorf("%d %q", res.StatusCode, b)
					}
				}
				if err != nil {
					failed.Add(1)
					lastErr.Store(err.Error())
				}
				done.Add(1)
				time.Sleep(2 * time.Millisecond)
			}
		})
	}
	check := func(when string) {
		t.Helper()
		if n := failed.Load(); n > 0 || done.Load() == 0 {
			t.Fatalf("%s: %d of %d requests failed, last: %v", when, n, done.Load(), lastErr.Load())
		}
	}

	// A release that cannot serve: the running one stays.
	release(install("v0.1.5", []byte("#!/bin/sh\necho broken >&2\nexit 1\n")))
	wait("the refusal", func() bool { return strings.Contains(log.String(), "cannot serve the sites") })
	if v := version(); v != "v0.1.0" {
		t.Fatalf("version after a broken release: %q", v)
	}
	check("broken release")

	// A download under way is finished by the old version before it goes.
	res, err := get(&http.Client{}, "/large.bin")
	if err != nil {
		t.Fatal(err)
	}
	download := make(chan error, 1)
	go func() {
		defer res.Body.Close()
		n := 0
		buf := make([]byte, 64<<10)
		for {
			k, err := res.Body.Read(buf)
			n += k
			if err == io.EOF && n == len(large) {
				err = nil
				download <- err
				return
			}
			if err != nil {
				download <- fmt.Errorf("after %d bytes: %w", n, err)
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
	}()
	body, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	release(install("v0.2.0", body))
	wait("the second version", func() bool { return version() == "v0.2.0" })
	if err := <-download; err != nil {
		t.Fatalf("download: %v", err)
	}
	served := done.Load()
	wait("requests to the second version", func() bool { return done.Load() > served+50 })
	check("handover")
	select {
	case err := <-stopped:
		t.Fatalf("the process ended: %v", err)
	default: // the same process all along
	}

	cancel()
	load.Wait()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("end: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("does not stop")
	}
}
