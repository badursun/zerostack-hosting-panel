package auth

import (
	"net/netip"
	"sync"
	"time"
)

// Limiter throttles failed logins per client address. Each address gets FreeFailures
// attempts, then a lockout that doubles with every further failure up to MaxLockout.
// A login attempt reserves its comparison slot atomically, so parallel requests cannot
// exceed the limit; the slot is returned on success or failure. Distributed failures do
// not block other addresses: after GlobalLimit failures in GlobalWindow, attempts from
// networks that have not signed in successfully are delayed by GlobalDelay while a
// successful sign-in from a known network is not delayed. Changing the administrator's
// password (also from the command line) resets the limiter.
type Limiter struct {
	mu           sync.Mutex
	perIP        map[string]*ipState
	global       []time.Time
	known        map[string]time.Time
	FreeFailures int
	BaseLockout  time.Duration
	MaxLockout   time.Duration
	GlobalLimit  int
	GlobalWindow time.Duration
	GlobalDelay  time.Duration
	now          func() time.Time
	epoch        uint64
	stamp        time.Time
	hasStamp     bool
}

type ipState struct {
	failures    int
	inFlight    int
	lockedUntil time.Time
	lastFailure time.Time
}

// Attempt is one reserved password check. Exactly one of Succeed, Fail or Cancel must be
// called when the check finishes.
type Attempt struct {
	l     *Limiter
	ip    string
	state *ipState
	epoch uint64
	done  bool
}

const (
	knownNetworkTTL  = 24 * time.Hour
	pendingWait      = time.Second
	failureResetTime = 24 * time.Hour
)

// NewLimiter returns a limiter with production defaults.
func NewLimiter() *Limiter {
	return &Limiter{
		perIP: map[string]*ipState{}, known: map[string]time.Time{},
		FreeFailures: 5, BaseLockout: time.Minute, MaxLockout: time.Hour,
		GlobalLimit: 100, GlobalWindow: 10 * time.Minute, GlobalDelay: 200 * time.Millisecond,
		now: time.Now,
	}
}

// Try reserves a password comparison slot for ip. When ok is true the returned Attempt
// must be finished; delay is how long the caller should wait before comparing when the
// global failure threshold is reached and the address is not a known network. When ok is
// false, wait is how long until the address may try again.
func (l *Limiter) Try(ip string) (a *Attempt, delay, wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.trimGlobalLocked(now)
	st := l.perIP[ip]
	if st != nil {
		if !st.lockedUntil.IsZero() {
			if now.Before(st.lockedUntil) {
				return nil, 0, st.lockedUntil.Sub(now), false
			}
			// Lockout ended: allow a single probe; its result decides the next lockout.
			if st.inFlight > 0 {
				return nil, 0, pendingWait, false
			}
		} else if st.failures+st.inFlight >= l.FreeFailures {
			return nil, 0, pendingWait, false
		}
	} else {
		st = &ipState{}
		l.perIP[ip] = st
	}
	st.inFlight++
	if len(l.global) >= l.GlobalLimit && !l.knownLocked(ip, now) {
		delay = l.GlobalDelay
	}
	return &Attempt{l: l, ip: ip, state: st, epoch: l.epoch}, delay, 0, true
}

// Fail records a failed password comparison.
func (a *Attempt) Fail() {
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.done || a.epoch != l.epoch {
		return
	}
	a.done = true
	if a.state.inFlight > 0 {
		a.state.inFlight--
	}
	if l.perIP[a.ip] != a.state {
		return
	}
	now := l.now()
	if !a.state.lastFailure.IsZero() && now.Sub(a.state.lastFailure) > failureResetTime {
		a.state.failures = 0
		a.state.lockedUntil = time.Time{}
	}
	a.state.failures++
	a.state.lastFailure = now
	if over := a.state.failures - l.FreeFailures; over >= 0 {
		d := l.BaseLockout << min(over, 20)
		if d > l.MaxLockout || d <= 0 {
			d = l.MaxLockout
		}
		a.state.lockedUntil = now.Add(d)
	}
	l.global = append(l.global, now)
	if len(l.global) > l.GlobalLimit {
		l.global = append([]time.Time(nil), l.global[len(l.global)-l.GlobalLimit:]...)
	}
	l.pruneLocked(now)
}

// Succeed clears the address's failures and remembers its network for known-network
// exemptions from the global delay.
func (a *Attempt) Succeed() {
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.done || a.epoch != l.epoch {
		return
	}
	a.done = true
	if a.state.inFlight > 0 {
		a.state.inFlight--
	}
	if l.perIP[a.ip] == a.state {
		delete(l.perIP, a.ip)
	}
	now := l.now()
	if len(l.known) > 4096 {
		for k, until := range l.known {
			if !now.Before(until) {
				delete(l.known, k)
			}
		}
	}
	if net := networkKey(a.ip); net != "" {
		l.known[net] = now.Add(knownNetworkTTL)
	}
	l.pruneLocked(now)
}

// Cancel releases the slot without counting a failure or a success.
func (a *Attempt) Cancel() {
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.done || a.epoch != l.epoch {
		return
	}
	a.done = true
	if a.state.inFlight > 0 {
		a.state.inFlight--
	}
	if l.perIP[a.ip] == a.state && a.state.failures == 0 && a.state.inFlight == 0 && a.state.lockedUntil.IsZero() {
		delete(l.perIP, a.ip)
	}
}

// Reset clears every failure counter, known network and lockout.
func (l *Limiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resetLocked()
}

// HasStamp reports whether SyncPasswordStamp has recorded a password-change stamp.
func (l *Limiter) HasStamp() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hasStamp
}

// SyncPasswordStamp resets the limiter when the administrator password changed after the
// last stamp it saw (including a reset-password command in another process). The first
// stamp only initializes it.
func (l *Limiter) SyncPasswordStamp(stamp time.Time) bool {
	if stamp.IsZero() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.hasStamp {
		l.stamp, l.hasStamp = stamp, true
		return false
	}
	if !stamp.After(l.stamp) {
		return false
	}
	l.stamp = stamp
	l.resetLocked()
	return true
}

func (l *Limiter) resetLocked() {
	l.epoch++
	l.perIP = map[string]*ipState{}
	l.global = nil
	l.known = map[string]time.Time{}
}

func (l *Limiter) trimGlobalLocked(now time.Time) {
	i := 0
	for i < len(l.global) && now.Sub(l.global[i]) > l.GlobalWindow {
		i++
	}
	if i > 0 {
		l.global = l.global[i:]
	}
}

func (l *Limiter) pruneLocked(now time.Time) {
	for k, v := range l.perIP {
		if v.inFlight == 0 && (v.lockedUntil.IsZero() || !now.Before(v.lockedUntil)) && (v.lastFailure.IsZero() || now.Sub(v.lastFailure) > failureResetTime) {
			delete(l.perIP, k)
		}
	}
	for k, until := range l.known {
		if !now.Before(until) {
			delete(l.known, k)
		}
	}
}

func (l *Limiter) knownLocked(ip string, now time.Time) bool {
	net := networkKey(ip)
	if net == "" {
		return false
	}
	until, ok := l.known[net]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(l.known, net)
		return false
	}
	return true
}

// networkKey groups addresses by a local network: /24 for IPv4 and /64 for IPv6. An
// unsuccessful parse falls back to the exact address as its own key.
func networkKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	bits := 24
	if a.Is6() {
		bits = 64
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ip
	}
	return p.Masked().String()
}
