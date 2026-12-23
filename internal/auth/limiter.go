package auth

import (
	"net/netip"
	"sync"
	"time"
)

// Limiter throttles failed logins per client address (IPv4 address, IPv6 /64). Each address
// gets FreeFailures attempts, then a lockout that doubles with every further failure up to
// MaxLockout. The range around it (IPv4 /24, IPv6 /48) gets RangeFreeFailures before the same
// kind of lockout, so many addresses of one network cannot guess on; a network that signed in
// successfully before is not held by its range's lockout, so a neighbour cannot lock the
// administrator out.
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
	// RangeFreeFailures is how many failures a whole range may have before it is locked.
	RangeFreeFailures int
	BaseLockout       time.Duration
	MaxLockout        time.Duration
	GlobalLimit       int
	GlobalWindow      time.Duration
	GlobalDelay       time.Duration
	now               func() time.Time
	epoch             uint64
	stamp             time.Time
	hasStamp          bool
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
	rng   string   // the range key, "" when the address has none
	rngSt *ipState // the range's state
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
		FreeFailures: 5, RangeFreeFailures: 20, BaseLockout: time.Minute, MaxLockout: time.Hour,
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
	key, rng := addressKey(ip), rangeKey(ip)
	st := l.perIP[key]
	if wait, refused := lockedLocked(st, l.FreeFailures, now); refused {
		return nil, 0, wait, false
	}
	var rst *ipState
	if rng != "" {
		rst = l.perIP[rng]
		// A known network gets past its range's lock; its own address limit still holds.
		if wait, refused := lockedLocked(rst, l.RangeFreeFailures, now); refused && !l.knownLocked(ip, now) {
			return nil, 0, wait, false
		}
		if rst == nil {
			rst = &ipState{}
			l.perIP[rng] = rst
		}
		rst.inFlight++
	}
	if st == nil {
		st = &ipState{}
		l.perIP[key] = st
	}
	st.inFlight++
	if len(l.global) >= l.GlobalLimit && !l.knownLocked(ip, now) {
		delay = l.GlobalDelay
	}
	return &Attempt{l: l, ip: key, state: st, rng: rng, rngSt: rst, epoch: l.epoch}, delay, 0, true
}

// lockedLocked says whether a counter refuses a new attempt now, and for how long.
func lockedLocked(st *ipState, free int, now time.Time) (time.Duration, bool) {
	if st == nil {
		return 0, false
	}
	if !st.lockedUntil.IsZero() {
		if now.Before(st.lockedUntil) {
			return st.lockedUntil.Sub(now), true
		}
		// Lockout ended: allow a single probe; its result decides the next lockout.
		if st.inFlight > 0 {
			return pendingWait, true
		}
		return 0, false
	}
	if st.failures+st.inFlight >= free {
		return pendingWait, true
	}
	return 0, false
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
	a.releaseLocked()
	now := l.now()
	if a.rngSt != nil && l.perIP[a.rng] == a.rngSt {
		l.countFailureLocked(a.rngSt, l.RangeFreeFailures, now)
	}
	if l.perIP[a.ip] != a.state {
		return
	}
	l.countFailureLocked(a.state, l.FreeFailures, now)
	l.global = append(l.global, now)
	if len(l.global) > l.GlobalLimit {
		l.global = append([]time.Time(nil), l.global[len(l.global)-l.GlobalLimit:]...)
	}
	l.pruneLocked(now)
}

func (l *Limiter) countFailureLocked(st *ipState, free int, now time.Time) {
	if !st.lastFailure.IsZero() && now.Sub(st.lastFailure) > failureResetTime {
		st.failures = 0
		st.lockedUntil = time.Time{}
	}
	st.failures++
	st.lastFailure = now
	if over := st.failures - free; over >= 0 {
		d := l.BaseLockout << min(over, 20)
		if d > l.MaxLockout || d <= 0 {
			d = l.MaxLockout
		}
		st.lockedUntil = now.Add(d)
	}
}

// releaseLocked returns the attempt's reserved places.
func (a *Attempt) releaseLocked() {
	if a.state.inFlight > 0 {
		a.state.inFlight--
	}
	if a.rngSt != nil && a.rngSt.inFlight > 0 {
		a.rngSt.inFlight--
	}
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
	a.releaseLocked()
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
	a.releaseLocked()
	for key, st := range map[string]*ipState{a.ip: a.state, a.rng: a.rngSt} {
		if st != nil && l.perIP[key] == st && st.failures == 0 && st.inFlight == 0 && st.lockedUntil.IsZero() {
			delete(l.perIP, key)
		}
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

// addressKey is what one client counts as: the IPv4 address or the IPv6 /64 (one network
// hands out many addresses of its /64). Anything else is its own key.
func addressKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if a = a.Unmap(); a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.Masked().String()
}

// rangeKey is the range an address belongs to: IPv4 /24, IPv6 /48; "" for no address.
func rangeKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	a = a.Unmap()
	bits := 24
	if a.Is6() {
		bits = 48
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ""
	}
	return "range " + p.Masked().String()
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
