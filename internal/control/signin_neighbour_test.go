package control

import (
	"context"
	"net"
	"testing"
)

// Failed sign-ins from one address do not lock out the administrator at another address of
// the same range, and a whole range still cannot guess on without limit.
func TestNeighbourDoesNotLockOutTheAdministrator(t *testing.T) {
	t.Parallel() // its own panels; only the sequential tests change package state
	for _, c := range [][2]string{{"203.0.113.7", "203.0.113.200"}, {"2001:db8:1:1::7", "2001:db8:1:ffff::9"}, {"203.0.113.7", "198.51.100.7"}} {
		t.Run(c[0]+" then "+c[1], func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			_ = e.s.auth.CreateAdmin(context.Background(), "admin", password)
			// Wrong passwords for the real account: the cheap test hash, not the decoy hash an
			// unknown name costs.
			for n := 0; n < 20; n++ {
				if e.do(req{method: "POST", path: "/api/session", origin: origin, remote: net.JoinHostPort(c[0], "1"), body: `{"username":"admin","password":"wrong wrong wrong"}`}).Code == 429 {
					break
				}
			}
			rec := e.do(req{method: "POST", path: "/api/session", origin: origin, remote: net.JoinHostPort(c[1], "1"), body: `{"username":"admin","password":"` + password + `"}`})
			if rec.Code != 200 {
				t.Fatalf("after failures from %s the administrator at %s got %d", c[0], c[1], rec.Code)
			}
		})
	}
}

// Many addresses of one range share the range's limit; an address that signed in before is
// not held by it.
func TestRangeLimitHoldsManyAddressesButNotAKnownOne(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e := newEnv(t)
	_ = e.s.auth.CreateAdmin(context.Background(), "admin", password)
	signIn := func(addr, pw string) int {
		return e.do(req{method: "POST", path: "/api/session", origin: origin, remote: net.JoinHostPort(addr, "1"), body: `{"username":"admin","password":"` + pw + `"}`}).Code
	}
	if code := signIn("2001:db8:9:1::1", password); code != 200 {
		t.Fatalf("first sign-in: %d", code)
	}
	checked := 0
	for i := 0; i < 2000; i++ {
		addr := net.IP{0x20, 0x01, 0x0d, 0xb8, 0, 9, byte(i >> 8), byte(i), 0, 0, 0, 0, 0, 0, 0, 2}.String()
		if code := signIn(addr, "wrong wrong wrong"); code == 401 {
			checked++
		}
	}
	if checked > 25 {
		t.Fatalf("one /48 had %d passwords checked", checked)
	}
	if code := signIn("2001:db8:9:1::1", password); code != 200 {
		t.Fatalf("the administrator's known address was held by the range: %d", code)
	}
	if code := signIn("2001:db8:9:7777::1", password); code != 429 {
		t.Fatalf("an unknown address of the locked range: %d", code)
	}
}
