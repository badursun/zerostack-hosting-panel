package auth

import (
	"sync"
	"time"
)

// Limiter throttles failed logins per client address and globally. Each address gets
// FreeFailures attempts, then a lockout that doubles with every further failure up to
// MaxLockout. A global ceiling stops distributed guessing; the administrator can always
// reset the password from the shell, which is the documented recovery path.
type Limiter struct {
	mu           sync.Mutex
	perIP        map[string]*ipState
	global       []time.Time
	FreeFailures int
	BaseLockout  time.Duration
	MaxLockout   time.Duration
	GlobalLimit  int
	GlobalWindow time.Duration
	now          func() time.Time
}

type ipState struct {
	failures    int
	lockedUntil time.Time
	lastFailure time.Time
}

// NewLimiter returns a limiter with production defaults.
func NewLimiter() *Limiter {
	return &Limiter{
		perIP: map[string]*ipState{}, FreeFailures: 5, BaseLockout: time.Minute, MaxLockout: time.Hour,
		GlobalLimit: 100, GlobalWindow: 10 * time.Minute, now: time.Now,
	}
}

// Allow reports whether a login attempt from ip may proceed and, if not, for how long to wait.
func (l *Limiter) Allow(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.trimGlobal(now)
	if len(l.global) >= l.GlobalLimit {
		return false, l.global[0].Add(l.GlobalWindow).Sub(now)
	}
	if st, ok := l.perIP[ip]; ok && now.Before(st.lockedUntil) {
		return false, st.lockedUntil.Sub(now)
	}
	return true, 0
}

// Failure records a failed attempt.
func (l *Limiter) Failure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.global = append(l.global, now)
	st, ok := l.perIP[ip]
	if !ok || now.Sub(st.lastFailure) > 24*time.Hour {
		st = &ipState{}
		l.perIP[ip] = st
	}
	st.failures++
	st.lastFailure = now
	if over := st.failures - l.FreeFailures; over >= 0 {
		d := l.BaseLockout << min(over, 20)
		if d > l.MaxLockout || d <= 0 {
			d = l.MaxLockout
		}
		st.lockedUntil = now.Add(d)
	}
	if len(l.perIP) > 10000 { // bound memory under address-spraying
		for k, v := range l.perIP {
			if now.After(v.lockedUntil) {
				delete(l.perIP, k)
			}
		}
	}
}

// Success clears an address's failures.
func (l *Limiter) Success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.perIP, ip)
}

func (l *Limiter) trimGlobal(now time.Time) {
	i := 0
	for i < len(l.global) && now.Sub(l.global[i]) > l.GlobalWindow {
		i++
	}
	l.global = l.global[i:]
}
