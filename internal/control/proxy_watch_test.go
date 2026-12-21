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
	waitCalls := func(n int32) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for calls.Load() < n {
			if time.Now().After(deadline) {
				t.Fatalf("resolver called %d times, want at least %d", calls.Load(), n)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitContains := func(want bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for proxies.Contains(addr) != want {
			if time.Now().After(deadline) {
				t.Fatalf("Contains(%s) did not become %v", addr, want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	watchTrustedProxies(ctx, proxies, 5*time.Millisecond, log)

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
	waitCalls(3)
	if n := strings.Count(logs.String(), "could not be resolved"); n != 1 {
		t.Fatalf("repeated failed retries logged %d warnings, want 1: %s", n, logs.String())
	}

	// When the proxy name resolves, retrying trusts its address and its XFF.
	fail.Store(false)
	waitContains(true)
	if got := proxies.ClientIP(r).String(); got != "198.51.100.7" {
		t.Fatalf("resolved proxy did not trust X-Forwarded-For: %s", got)
	}
	if n := strings.Count(logs.String(), "trusted proxy name resolved"); n != 1 {
		t.Fatalf("recovery log count = %d, want 1: %s", n, logs.String())
	}

	// A later DNS failure keeps the last good address instead of dropping trust.
	before := calls.Load()
	fail.Store(true)
	waitCalls(before + 2)
	if !proxies.Contains(addr) {
		t.Fatal("DNS failure dropped the last known good proxy address")
	}
	if got := proxies.ClientIP(r).String(); got != "198.51.100.7" {
		t.Fatalf("last known proxy address no longer trusted: %s", got)
	}
}
