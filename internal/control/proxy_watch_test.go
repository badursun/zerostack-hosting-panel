package control

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/netx"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestTrustedProxyWatcherWarnsOnceRetriesAndKeepsLastAddress(t *testing.T) {
	addr := netip.MustParseAddr("10.1.2.3")
	var fail atomic.Bool
	fail.Store(true)
	var calls atomic.Int32
	proxies, err := netx.ParseProxiesWithResolver("proxy", func(context.Context, string) ([]netip.Addr, error) {
		calls.Add(1)
		if fail.Load() {
			return nil, errors.New("dns down")
		}
		return []netip.Addr{addr}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var logs lockedBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w := &proxyWatcher{proxies: proxies, log: log}
	w.refresh(ctx) // the initial lookup runs synchronously in watchTrustedProxies

	// Initial resolution failed: no address is trusted, a spoofed header is ignored, and the
	// warning is logged once while the watcher keeps retrying.
	if proxies.Contains(addr) {
		t.Fatal("unresolved proxy address was trusted")
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = addr.String() + ":1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.7")
	if got := proxies.ClientIP(r).String(); got != addr.String() {
		t.Fatalf("unresolved proxy trusted X-Forwarded-For: %s", got)
	}
	if n := strings.Count(logs.String(), "could not be resolved"); n != 1 {
		t.Fatalf("initial failure warnings = %d, want 1: %s", n, logs.String())
	}

	// Drive the watcher with an unbuffered channel: a send returns only when the loop has
	// taken the tick, and closing the channel lets watch return after the current refresh
	// has finished. No sleeps or polling are involved.
	runTicks := func(n int) {
		t.Helper()
		ticks := make(chan time.Time)
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.watch(ctx, ticks)
		}()
		for i := 0; i < n; i++ {
			select {
			case ticks <- time.Time{}:
			case <-done:
				t.Fatal("watcher stopped before receiving a tick")
			case <-time.After(2 * time.Second):
				t.Fatal("watcher did not receive a tick")
			}
		}
		close(ticks)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("watcher did not finish its ticks")
		}
	}

	runTicks(3)
	if got := calls.Load(); got < 4 {
		t.Fatalf("resolver called %d times, want at least 4", got)
	}
	if n := strings.Count(logs.String(), "could not be resolved"); n != 1 {
		t.Fatalf("repeated failed retries logged %d warnings, want 1: %s", n, logs.String())
	}

	// When the proxy name resolves, retrying trusts its address and its XFF.
	fail.Store(false)
	runTicks(1)
	if !proxies.Contains(addr) {
		t.Fatal("resolved proxy address is not trusted")
	}
	if got := proxies.ClientIP(r).String(); got != "198.51.100.7" {
		t.Fatalf("resolved proxy did not trust X-Forwarded-For: %s", got)
	}
	if n := strings.Count(logs.String(), "trusted proxy name resolved"); n != 1 {
		t.Fatalf("recovery log count = %d, want 1: %s", n, logs.String())
	}

	// A later DNS failure keeps the last good address instead of dropping trust; a new
	// failure streak warns once more.
	before := calls.Load()
	fail.Store(true)
	runTicks(2)
	if got := calls.Load(); got < before+2 {
		t.Fatalf("resolver called %d times after failure, want at least %d", got, before+2)
	}
	if !proxies.Contains(addr) {
		t.Fatal("DNS failure dropped the last known good proxy address")
	}
	if got := proxies.ClientIP(r).String(); got != "198.51.100.7" {
		t.Fatalf("last known proxy address no longer trusted: %s", got)
	}
	if n := strings.Count(logs.String(), "could not be resolved"); n != 2 {
		t.Fatalf("second failure streak warnings = %d, want 2: %s", n, logs.String())
	}
}
