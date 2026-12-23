package auth

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

var fastParams = Params{Memory: 8 * 1024, Time: 1, Threads: 1}

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	s := NewStore(d.W, d.R, []byte("0123456789abcdef0123456789abcdef"), 2*time.Hour, 12*time.Hour)
	s.Params = fastParams
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, &now
}

func TestPasswordHashing(t *testing.T) {
	h := HashPassword("correct horse battery", fastParams)
	if !strings.HasPrefix(h, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("hash format %q", h)
	}
	ok, rehash, err := VerifyPassword("correct horse battery", h, DefaultParams)
	if !ok || !rehash || err != nil {
		t.Fatalf("verify: %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := VerifyPassword("wrong", h, fastParams); ok {
		t.Fatal("wrong password accepted")
	}
	if a, b := HashPassword("same", fastParams), HashPassword("same", fastParams); a == b {
		t.Fatal("salt not random")
	}
	if CheckPasswordPolicy("short") == nil || CheckPasswordPolicy(strings.Repeat("x", 1025)) == nil || CheckPasswordPolicy("twelve chars") != nil {
		t.Fatal("policy")
	}
}

func TestAdminLifecycle(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if ok, _ := s.HasAdmin(ctx); ok {
		t.Fatal("fresh db has admin")
	}
	if err := s.CreateAdmin(ctx, "a b", "long enough password"); err != ErrInvalidUsername {
		t.Fatalf("username validation: %v", err)
	}
	if err := s.CreateAdmin(ctx, "admin", "short"); err != ErrWeakPassword {
		t.Fatalf("password policy: %v", err)
	}
	if err := s.CreateAdmin(ctx, "admin", "long enough password"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAdmin(ctx, "other", "long enough password"); err != ErrAdminExists {
		t.Fatalf("second admin: %v", err)
	}
	if s.Authenticate(ctx, "admin", "long enough password") != nil {
		t.Fatal("valid login rejected")
	}
	for _, c := range [][2]string{{"admin", "wrong password!!"}, {"nobody", "long enough password"}, {"Admin", "long enough password"}} {
		if s.Authenticate(ctx, c[0], c[1]) != ErrBadCredentials {
			t.Fatalf("%v accepted", c)
		}
	}
}

func TestSessionsTimeoutsAndPasswordChange(t *testing.T) {
	s, now := newStore(t)
	ctx := context.Background()
	s.CreateAdmin(ctx, "admin", "long enough password")
	id, err := s.NewSession(ctx, "203.0.113.0/24", "test")
	if err != nil || s.Touch(ctx, id) != nil {
		t.Fatalf("new session: %v", err)
	}
	if s.Touch(ctx, id+"x") != ErrSessionInvalid || s.Touch(ctx, "") != ErrSessionInvalid {
		t.Fatal("unknown id accepted")
	}
	// Activity every hour keeps it alive until the 12 h absolute limit.
	for range 11 {
		*now = now.Add(time.Hour)
		if err := s.Touch(ctx, id); err != nil {
			t.Fatalf("active session expired early: %v", err)
		}
	}
	*now = now.Add(61 * time.Minute)
	if s.Touch(ctx, id) != ErrSessionInvalid {
		t.Fatal("absolute timeout not enforced")
	}
	// Idle timeout.
	id2, _ := s.NewSession(ctx, "", "")
	*now = now.Add(2*time.Hour + time.Second)
	if s.Touch(ctx, id2) != ErrSessionInvalid {
		t.Fatal("idle timeout not enforced")
	}
	// Password change ends every session.
	id3, _ := s.NewSession(ctx, "", "")
	if err := s.SetPassword(ctx, "a brand new password"); err != nil {
		t.Fatal(err)
	}
	if s.Touch(ctx, id3) != ErrSessionInvalid {
		t.Fatal("session survived password change")
	}
	if s.Authenticate(ctx, "admin", "a brand new password") != nil {
		t.Fatal("new password rejected")
	}
	// Logout.
	id4, _ := s.NewSession(ctx, "", "")
	s.EndSession(ctx, id4)
	if s.Touch(ctx, id4) != ErrSessionInvalid {
		t.Fatal("session survived logout")
	}
}

func TestCSRF(t *testing.T) {
	s, _ := newStore(t)
	a, b := s.CSRFToken("session-a"), s.CSRFToken("session-b")
	if a == b || !s.CheckCSRF("session-a", a) || s.CheckCSRF("session-a", b) || s.CheckCSRF("session-a", "") {
		t.Fatal("csrf token binding")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	fail := func(ip string) bool {
		a, _, _, ok := l.Try(ip)
		if ok {
			a.Fail()
		}
		return ok
	}
	for range 5 {
		if !fail("ip1") {
			t.Fatal("blocked before limit")
		}
	}
	if _, _, wait, ok := l.Try("ip1"); ok || wait != time.Minute {
		t.Fatalf("after 5 failures: ok=%v wait=%v", ok, wait)
	}
	if a, _, _, ok := l.Try("ip2"); !ok {
		t.Fatal("other address blocked")
	} else {
		a.Cancel()
	}
	now = now.Add(time.Minute)
	if !fail("ip1") {
		t.Fatal("probe after lockout refused")
	}
	if _, _, wait, ok := l.Try("ip1"); ok || wait != 2*time.Minute {
		t.Fatalf("lockout must double: ok=%v wait=%v", ok, wait)
	}
	for range 30 {
		now = now.Add(l.MaxLockout)
		fail("ip1")
	}
	if _, _, wait, ok := l.Try("ip1"); ok || wait != time.Hour {
		t.Fatalf("lockout must cap at 1h: ok=%v wait=%v", ok, wait)
	}
	if a, _, _, ok := l.Try("ip1"); ok {
		t.Fatal("locked address allowed")
	} else {
		_ = a
	}
	now = now.Add(time.Hour)
	a, _, _, ok := l.Try("ip1")
	if !ok {
		t.Fatal("address still locked after max lockout")
	}
	a.Succeed()
	if a, _, _, ok := l.Try("ip1"); !ok {
		t.Fatal("success must reset")
	} else {
		a.Cancel()
	}

	// Global failures delay unknown networks instead of blocking them, and known networks
	// (previously signed in) are not delayed.
	g := NewLimiter()
	g.now = l.now
	g.SyncPasswordStamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	known, _, _, ok := g.Try("198.51.100.10")
	if !ok {
		t.Fatal("known network first attempt refused")
	}
	known.Succeed()
	for i := range 100 {
		if a, _, _, ok := g.Try("192." + strconv.Itoa(i) + ".2.1"); ok { // many ranges: one range alone is locked first
			a.Fail()
		}
	}
	if a, delay, _, ok := g.Try("203.0.113.50"); !ok || delay != g.GlobalDelay {
		t.Fatalf("unknown network after global failures: ok=%v delay=%v", ok, delay)
	} else {
		a.Cancel()
	}
	if a, delay, _, ok := g.Try("198.51.100.99"); !ok || delay != 0 {
		t.Fatalf("known network after global failures: ok=%v delay=%v", ok, delay)
	} else {
		a.Cancel()
	}
	// Changing the password elsewhere resets lockouts and the global failure window.
	if !g.SyncPasswordStamp(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("new password stamp did not reset")
	}
	if a, delay, _, ok := g.Try("203.0.113.50"); !ok || delay != 0 {
		t.Fatalf("after password reset: ok=%v delay=%v", ok, delay)
	} else {
		a.Cancel()
	}

	// Parallel reservations cannot exceed the per-address limit.
	p := NewLimiter()
	p.now = func() time.Time { return now }
	allowed := 0
	for range 20 {
		if _, _, _, ok := p.Try("203.0.113.7"); ok {
			allowed++
		}
	}
	if allowed != p.FreeFailures {
		t.Fatalf("parallel reservations = %d, want %d", allowed, p.FreeFailures)
	}
}

func TestSetupToken(t *testing.T) {
	tok := NewSetupToken(30 * time.Minute)
	v := tok.Value()
	if tok.Consume("wrong") || !tok.Consume(v) || tok.Consume(v) || tok.Active() {
		t.Fatal("setup token must be single use")
	}
	exp := NewSetupToken(time.Minute)
	exp.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if exp.Consume(exp.Value()) {
		t.Fatal("expired token accepted")
	}
}

func TestAuthenticateTimingIsUsernameIndependent(t *testing.T) {
	s, _ := newStore(t)
	s.Params = DefaultParams
	ctx := context.Background()
	s.CreateAdmin(ctx, "admin", "long enough password")
	// The fastest of several alternating runs per case filters scheduler noise on busy machines.
	one := func(user string) time.Duration {
		start := time.Now()
		s.Authenticate(ctx, user, "wrong password here")
		return time.Since(start)
	}
	known, unknown := time.Hour, time.Hour
	for range 5 {
		known = min(known, one("admin"))
		unknown = min(unknown, one("nobody"))
	}
	ratio := float64(known) / float64(unknown)
	if ratio < 0.5 || ratio > 2 {
		t.Fatalf("wrong-user and wrong-password timings differ too much: %v vs %v", known, unknown)
	}
}
