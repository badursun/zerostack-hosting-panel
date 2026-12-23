package gitsrc

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// Over SSH, which has no byte counter in the Git client, a clone stops once its folder holds
// more than the limit; what is left on disk stays near the limit.
func TestSSHCloneStopsAtTheLimit(t *testing.T) {
	prevAllow, prevLookup := Allow, lookupIP
	defer func() { Allow, lookupIP = prevAllow, prevLookup }()
	local := netip.MustParseAddr("127.0.0.1")
	Allow = func(a netip.Addr) bool { return a.Unmap() == local }
	lookupIP = func(context.Context, string) ([]netip.Addr, error) { return []netip.Addr{local}, nil }

	const blob, limit = int64(96 << 20), int64(1 << 20)
	packPath := filepath.Join(t.TempDir(), "big.pack")
	commitHex := fixtureBuildRandomPack(t, packPath, blob)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var sent atomic.Int64
	go fixtureServeSSH(t, ln, packPath, commitHex, &sent)
	priv, _, err := GenerateKey("test")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "repo")
	var peak atomic.Int64
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				if n := fixtureDirBytes(dir); n > peak.Load() {
					peak.Store(n)
				}
			}
		}
	}()
	src := Source{Repo: "ssh://git@git.example.com:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port) + "/acme/site.git", Branch: "main"}
	_, err = clone(context.Background(), src, dir, priv, "", nil, limit)
	close(stop)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("clone over the limit: %v", err)
	}
	// The folder is measured every 10 ms; on a local link that is a few megabytes, far below the
	// 96 MiB the server offers.
	if p := peak.Load(); p > 24<<20 {
		t.Fatalf("%d bytes on disk with a %d-byte limit", p, limit)
	}
}

// A clone runs in a child process: a good repository arrives there whole, and a pack that
// inflates far beyond what it transfers stops the child, not this process.
func TestCloneRunsInAWorker(t *testing.T) {
	if testing.Short() {
		t.Skip("starts child processes")
	}
	packPath := filepath.Join(t.TempDir(), "small.pack")
	commitHex := fixtureBuildPack(t, packPath, 4<<10)
	var sent atomic.Int64
	srv := fixtureGitServer(t, packPath, commitHex, &sent)
	defer srv.Close()
	defer UseTestWorker(srv.Certificate().Raw)()
	dir := filepath.Join(t.TempDir(), "repo")
	res, err := CloneWithLimit(context.Background(), Source{Repo: srv.URL + "/repo.git", Branch: "main"}, dir, nil, "", nil, 8<<20)
	if err != nil || res.Commit != commitHex {
		t.Fatalf("clone in the worker: %+v %v", res, err)
	}
	if fixtureDirBytes(filepath.Join(dir, "index.html")) != 4<<10 {
		t.Fatal("the worker's checkout is missing")
	}

	if runtime.GOOS != "linux" || raceEnabled {
		t.Skip("the worker's memory limit is enforced on Linux release builds")
	}
	bomb := filepath.Join(t.TempDir(), "bomb.pack")
	bombCommit := fixtureBuildPack(t, bomb, 768<<20)
	bombSrv := fixtureGitServer(t, bomb, bombCommit, &sent)
	defer bombSrv.Close()
	defer UseTestWorker(bombSrv.Certificate().Raw)()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err = CloneWithLimit(context.Background(), Source{Repo: bombSrv.URL + "/repo.git", Branch: "main"}, filepath.Join(t.TempDir(), "repo"), nil, "", nil, 8<<20)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("inflating pack: %v", err)
	}
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if grew := int64(after.HeapInuse) - int64(before.HeapInuse); grew > 64<<20 {
		t.Fatalf("this process grew by %d MiB", grew>>20)
	}
	_ = http.StatusOK
}
