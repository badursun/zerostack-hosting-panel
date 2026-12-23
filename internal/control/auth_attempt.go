package control

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/auth"
)

// syncLimiterPassword resets the login limiter when the administrator password changed in
// another process (for example `zerostack admin reset-password`). It reports whether a
// reset happened.
func (s *Server) syncLimiterPassword(ctx context.Context) bool {
	a, err := s.auth.GetAdmin(ctx)
	if err != nil {
		return false
	}
	return s.limiter.SyncPasswordStamp(a.PasswordChangedAt)
}

// beginAuthAttempt reserves a password comparison slot, applying the limiter's global
// slowdown for unknown networks. It checks for a password change from the command line when
// an attempt is locked out or delayed and retries once after a reset.
func (s *Server) beginAuthAttempt(ctx context.Context, ip string) (*auth.Attempt, time.Duration, bool) {
	if !s.limiter.HasStamp() {
		s.syncLimiterPassword(ctx)
	}
	att, delay, wait, ok := s.limiter.Try(ip)
	if !ok || delay > 0 {
		if s.syncLimiterPassword(ctx) {
			att, delay, wait, ok = s.limiter.Try(ip)
		}
	}
	if !ok {
		return nil, wait, false
	}
	if delay > 0 {
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			att.Cancel()
			return nil, time.Second, false
		}
	}
	return att, 0, true
}

func writeRateLimited(w http.ResponseWriter, wait time.Duration) {
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeError(w, http.StatusTooManyRequests, "auth.rate_limited", map[string]any{"retry_after": secs})
}

// attemptAddress is the client's full address for the sign-in limiter, which counts single
// addresses and their ranges itself; logs keep only the shortened address (clientIP).
func (s *Server) attemptAddress(r *http.Request) string {
	a := s.proxies.ClientIP(r)
	if !a.IsValid() {
		return ""
	}
	return a.Unmap().String()
}
