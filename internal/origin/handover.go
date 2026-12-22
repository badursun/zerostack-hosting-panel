package origin

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// A new release takes over without a refused connection: the listening socket is never closed. This
// process finishes its requests and replaces itself by the new binary, which goes on accepting on the
// same socket. Connections that arrive in between wait in the kernel's queue.

// ListenFDEnv passes the number of the inherited listening socket.
const ListenFDEnv = "ZEROSTACK_LISTEN_FD"

const (
	// Requests under way are given this long. New ones are served meanwhile, so that one long
	// download does not keep everybody waiting.
	drainLimit = 20 * time.Second
	// The socket is left alone once all requests of a moment were answered this quickly.
	drainQuick = time.Second
	// The last requests, after the socket was left alone. Longer ones are cut off.
	drainLast = 3 * time.Second
)

// Takeover replaces the process by a newer release. It only returns when that failed.
type Takeover func(env []string) error

// inflight counts requests by the period they started in.
type inflight struct{ period atomic.Pointer[atomic.Int64] }

func newInflight() *inflight {
	f := &inflight{}
	f.period.Store(new(atomic.Int64))
	return f
}

func (f *inflight) begin() *atomic.Int64 {
	c := f.period.Load()
	c.Add(1)
	return c
}

// quiet returns when every request of one moment was done within quick, or at the limit.
func (f *inflight) quiet(ctx context.Context, quick, limit time.Duration) {
	end := time.Now().Add(limit)
	for ctx.Err() == nil && time.Now().Before(end) {
		start := time.Now()
		before := f.period.Swap(new(atomic.Int64))
		for before.Load() > 0 && ctx.Err() == nil && time.Now().Before(end) {
			time.Sleep(10 * time.Millisecond)
		}
		if time.Since(start) < quick {
			return
		}
	}
}

// listen takes over the socket of the process this one replaced, or opens a new one.
func listen(addr string) (net.Listener, error) {
	if v := os.Getenv(ListenFDEnv); v != "" {
		os.Unsetenv(ListenFDEnv)
		if fd, err := strconv.Atoi(v); err == nil && fd > 2 {
			f := os.NewFile(uintptr(fd), "listener")
			ln, err := net.FileListener(f) // a copy that later programs do not inherit
			f.Close()
			if err == nil {
				return ln, nil
			}
		}
	}
	return net.Listen("tcp", addr)
}

// gate is a listener that can stop accepting at a known point. http.Server.Shutdown does not see a
// connection that was accepted but not registered yet; it would be lost with the process.
type gate struct {
	*net.TCPListener
	stopping atomic.Bool
	parked   chan struct{} // closed once the server came back for more after the last connection
	closed   chan struct{}
	once     sync.Once
}

func newGate(ln net.Listener) (*gate, error) {
	tcp, ok := ln.(*net.TCPListener)
	if !ok {
		ln.Close()
		return nil, errors.New("not a TCP listener")
	}
	return &gate{TCPListener: tcp, parked: make(chan struct{}), closed: make(chan struct{})}, nil
}

func (g *gate) Accept() (net.Conn, error) {
	c, err := g.TCPListener.Accept()
	if err != nil && g.stopping.Load() {
		close(g.parked)
		<-g.closed
		return nil, net.ErrClosed
	}
	return c, err
}

func (g *gate) Close() error {
	g.once.Do(func() { close(g.closed) })
	return g.TCPListener.Close()
}

// park leaves new connections in the kernel's queue and returns when the server knows all others.
func (g *gate) park(ctx context.Context) {
	g.stopping.Store(true)
	_ = g.SetDeadline(time.Unix(1, 0))
	select {
	case <-g.parked:
	case <-ctx.Done():
	}
}

// openConns counts the connections of the server.
type openConns struct{ n atomic.Int64 }

func (o *openConns) hook(_ net.Conn, st http.ConnState) {
	switch st {
	case http.StateNew:
		o.n.Add(1)
	case http.StateClosed, http.StateHijacked:
		o.n.Add(-1)
	}
}

func (o *openConns) wait(ctx context.Context) {
	for o.n.Load() > 0 && ctx.Err() == nil {
		time.Sleep(2 * time.Millisecond)
	}
}

// handOver ends the service of srv and lets next take the socket. If it returns without an error the
// caller goes on with the returned listener: the new release could not be started.
func (s *Server) handOver(ctx context.Context, ln *gate, srv, admin *http.Server, next Takeover) (net.Listener, error) {
	socket, err := ln.File() // keeps the socket open when the server closes its own copy
	if err != nil {
		return nil, err
	}
	defer socket.Close()
	s.active.quiet(ctx, drainQuick, drainLimit)
	sctx, cancel := context.WithTimeout(ctx, drainLast)
	defer cancel()
	ln.park(sctx)
	// Not Shutdown yet: from then on the server drops a connection whose request it has only just read.
	srv.SetKeepAlivesEnabled(false)
	s.open.wait(sctx)
	_ = admin.Shutdown(sctx)
	if err := srv.Shutdown(sctx); err != nil {
		s.log.Warn("requests cut off for the new version", "error", err)
		_ = srv.Close()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd := socket.Fd()
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETFD, 0); errno == 0 {
		err = next(append(os.Environ(), ListenFDEnv+"="+strconv.Itoa(int(fd))))
	} else {
		err = errno
	}
	s.log.Error("the new version could not be started; this one goes on", "error", err)
	syscall.CloseOnExec(int(fd))
	return net.FileListener(socket)
}

// SelfTest answers whether this binary can serve what is published here. The running version asks
// before it lets this one take over, and the launcher before it starts it for origin.
func (s *Server) SelfTest() error {
	path := filepath.Join(s.contentDir, manifest.FileName)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil // nothing published yet
	}
	if _, err := manifest.Read(path); err != nil {
		return err
	}
	s.Reload(true)
	snap := s.h.snap.Load()
	if snap == nil {
		return errors.New("the manifest could not be loaded")
	}
	active, served := 0, 0
	for host, ref := range snap.hosts {
		if ref.site == nil || ref.redirectTo != "" || ref.site.state != manifest.StateActive {
			continue
		}
		active++
		if ref.site.index == nil {
			continue
		}
		// A HEAD request checks that the entry can be opened and served without reading the body.
		r := httptest.NewRequest(http.MethodHead, "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		s.h.ServeHTTP(w, r)
		if w.Code >= 500 {
			if s.log != nil {
				s.log.Warn("a published site cannot be served", "host", host, "status", w.Code)
			}
			continue
		}
		served++
	}
	if active > 0 && served == 0 {
		return errors.New("none of the published sites can be served")
	}
	return nil
}
