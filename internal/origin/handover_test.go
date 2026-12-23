package origin

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

// serverWithOpenListener opens an :0 listener and gives the still-open socket to the server,
// so there is no gap in which another process could take its port. Admin gets an ephemeral
// port of its own on each start.
func serverWithOpenListener(t *testing.T) (*fixture, *Server, string) {
	t.Helper()
	f := newFixture(t, testsite.Options{})
	s := f.newServer()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s.listener = ln
	s.cfg.OriginAddr = ln.Addr().String()
	s.cfg.OriginAdminAddr = "127.0.0.1:0"
	s.cfg.ShutdownIn = 5 * time.Second
	return f, s, ln.Addr().String()
}

// When the new version cannot be started, this one goes on with the same socket.
func TestGoesOnWhenTheTakeoverFails(t *testing.T) {
	_, s, addr := serverWithOpenListener(t)
	takeovers := make(chan Takeover)
	s.Takeovers = takeovers
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- s.Run(ctx) }()
	status := func() int {
		c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/", nil)
		req.Host = testsite.AlphaHost
		for range 100 {
			if res, err := c.Do(req); err == nil {
				res.Body.Close()
				return res.StatusCode
			}
			time.Sleep(20 * time.Millisecond)
		}
		return 0
	}
	if got := status(); got != 200 {
		t.Fatalf("before: %d", got)
	}
	for range 2 { // it can be tried again
		called := make(chan string, 1)
		takeovers <- func(env []string) error {
			called <- env[len(env)-1]
			return errors.New("exec format error")
		}
		if last := <-called; !strings.HasPrefix(last, ListenFDEnv+"=") {
			t.Fatalf("environment: %q", last)
		}
		if got := status(); got != 200 {
			t.Fatalf("after: %d", got)
		}
	}
	cancel()
	if err := <-ended; err != nil {
		t.Fatalf("end: %v", err)
	}
}

func TestInflightWaitsForEarlierRequestsOnly(t *testing.T) {
	f := newInflight()
	old := f.begin()
	go func() {
		time.Sleep(80 * time.Millisecond)
		old.Add(-1)
	}()
	start := time.Now()
	f.quiet(context.Background(), time.Second, 5*time.Second)
	if d := time.Since(start); d < 70*time.Millisecond || d > time.Second {
		t.Fatalf("waited %v", d)
	}
	f.begin() // never ends
	start = time.Now()
	f.quiet(context.Background(), 10*time.Millisecond, 100*time.Millisecond)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("no limit: %v", d)
	}
}

func TestSelfTest(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	if err := f.newServer().SelfTest(); err != nil {
		t.Fatalf("good: %v", err)
	}
	path := filepath.Join(f.dir, "content", manifest.FileName)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.newServer().SelfTest(); err == nil {
		t.Fatal("a manifest it cannot read passed")
	}
	if err := os.WriteFile(path, good, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(f.dir, "content", "sites")); err != nil {
		t.Fatal(err)
	}
	if err := f.newServer().SelfTest(); err == nil {
		t.Fatal("no site can be served, but it passed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := f.newServer().SelfTest(); err != nil {
		t.Fatalf("nothing published: %v", err)
	}
}

func TestSelfTestIgnoresOneUnavailableSite(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	snap := f.srv.h.snap.Load()
	removeStartPage := func(site string) {
		t.Helper()
		ix := snap.siteByID[site].index
		e := ix.Files["/index.html"]
		if e == nil {
			t.Fatalf("%s has no start page", site)
		}
		if err := os.Remove(filepath.Join(f.dir, "content", "sites", site, "objects", e.SHA256)); err != nil {
			t.Fatal(err)
		}
	}
	removeStartPage(testsite.Beta)
	if err := f.newServer().SelfTest(); err != nil {
		t.Fatalf("one other site can still be served, but SelfTest failed: %v", err)
	}
	removeStartPage(testsite.Alpha)
	if err := f.newServer().SelfTest(); err == nil {
		t.Fatal("no active site can be served, but SelfTest passed")
	}
}

func TestSelfTestDoesNotBufferLargeStartPage(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	page := bytes.Repeat([]byte("a"), 8<<20)
	page[0] = '<'
	f.publish(testsite.Alpha, map[string][]byte{"/index.html": page})
	srv := f.newServer()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := srv.SelfTest(); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 3<<20 {
		t.Fatalf("SelfTest allocated %d MiB for an 8 MiB start page", alloc>>20)
	}
}

// http.Server.Shutdown drops a connection that was accepted but whose request comes only then. Its
// visitor would get no answer at all.
func TestAnswersAFreshConnectionBeforeTheTakeover(t *testing.T) {
	_, s, addr := serverWithOpenListener(t)
	takeovers := make(chan Takeover)
	s.Takeovers = takeovers
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- s.Run(ctx) }()
	var early, late net.Conn
	for range 100 {
		var err error
		if early, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if early == nil {
		t.Fatal("not listening")
	}
	defer early.Close()
	time.Sleep(100 * time.Millisecond) // it is accepted now, and says nothing yet
	takenOver := make(chan struct{})
	takeovers <- func([]string) error {
		close(takenOver)
		return errors.New("stays")
	}
	time.Sleep(300 * time.Millisecond) // the handover waits for it
	select {
	case <-takenOver:
		t.Fatal("handed over with a connection open")
	default:
	}
	var err error
	if late, err = net.Dial("tcp", s.cfg.OriginAddr); err != nil { // waits in the queue
		t.Fatal(err)
	}
	defer late.Close()
	for name, c := range map[string]net.Conn{"early": early, "late": late} {
		if _, err := c.Write([]byte("GET / HTTP/1.1\r\nHost: " + testsite.AlphaHost + "\r\n\r\n")); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, c := range map[string]net.Conn{"early": early, "late": late} {
		c.SetReadDeadline(time.Now().Add(10 * time.Second))
		res, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d", name, res.StatusCode)
		}
	}
	<-takenOver
	cancel()
	if err := <-ended; err != nil {
		t.Fatalf("end: %v", err)
	}
}
