package control

import (
	"context"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
)

const (
	// Repeated anonymous denials from one address within a window share one audit row whose
	// details count the events; many distinct anonymous addresses are capped per window with
	// one overflow row per action. Updates are written at a doubling count or at most once a
	// second, so a flood cannot grow the database with one row or one write per request.
	auditThrottleWindow = 10 * time.Minute
	auditThrottleFlush  = time.Second
	auditThrottleExact  = 16 // counts up to this are written for every event
	auditAnonRowCap     = 100
)

type auditThrottleEntry struct {
	rowID     int64
	window    int64
	count     int64
	written   int64
	lastWrite time.Time
	anon      bool
	result    string
	details   map[string]any
}

func cloneAuditDetails(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// recordThrottledAudit stores a denial record aggregated per action, target, result,
// address and window. Anonymous keys share a per-window row cap; events above it go into
// one overflow row per action and result.
func (s *Server) recordThrottledAudit(ctx context.Context, e audit.Entry, anon bool) error {
	if e.At.IsZero() {
		e.At = s.nowTime()
	}
	windowMs := auditThrottleWindow.Milliseconds()
	window := e.At.UnixMilli() / windowMs * windowMs
	key := e.Action + "\x00" + e.Target + "\x00" + e.Result + "\x00" + e.IP

	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	if s.auditThrottled == nil {
		s.auditThrottled = map[string]*auditThrottleEntry{}
	}
	for k, en := range s.auditThrottled {
		if en.window != window {
			delete(s.auditThrottled, k)
		}
	}
	en := s.auditThrottled[key]
	overflow := false
	if en == nil && anon {
		active := 0
		for _, other := range s.auditThrottled {
			if other.anon && other.window == window {
				active++
			}
		}
		if active >= auditAnonRowCap {
			key = e.Action + "\x00" + e.Result + "\x00*\x00overflow"
			en = s.auditThrottled[key]
			overflow = true
		}
	}
	if en == nil {
		details := cloneAuditDetails(e.Details)
		details["count"] = 1
		row := e
		if overflow {
			// The overflow row stands for many targets and addresses; keep its filter
			// fields neutral instead of attaching the first event's values to all of them.
			row.Target, row.IP = "", "*"
		}
		row.Details = details
		id, err := s.audit.RecordID(ctx, row)
		if err != nil {
			return err
		}
		s.auditThrottled[key] = &auditThrottleEntry{
			rowID: id, window: window, count: 1, written: 1, lastWrite: e.At,
			anon: anon, result: e.Result, details: cloneAuditDetails(e.Details),
		}
		return nil
	}
	en.count++
	en.result = e.Result
	en.details = cloneAuditDetails(e.Details)
	if en.count > auditThrottleExact && en.count-en.written < en.written && e.At.Sub(en.lastWrite) < auditThrottleFlush {
		return nil
	}
	details := cloneAuditDetails(en.details)
	details["count"] = en.count
	if err := s.audit.UpdateAggregated(ctx, en.rowID, e.At, en.result, details); err != nil {
		return err
	}
	en.written = en.count
	en.lastWrite = e.At
	return nil
}
