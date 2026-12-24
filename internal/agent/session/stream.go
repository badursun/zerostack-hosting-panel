package session

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// StreamHeader marks the AI SDK UI message stream protocol (v1).
const StreamHeader = "x-vercel-ai-ui-message-stream"

const (
	pingEvery  = 15 * time.Second
	writeGrace = 30 * time.Second
	eventBatch = 500
)

// ServeStream writes the session's events after `after` as SSE: each event is `id: <n>` and
// `data: <part>`. It follows the session live while a turn runs and ends with `data: [DONE]`
// once the session is idle and everything was sent. A closed connection ends only the stream,
// never the turn.
func (r *Runtime) ServeStream(w http.ResponseWriter, req *http.Request, id string, after int64) {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	h.Set(StreamHeader, "v1")
	w.WriteHeader(http.StatusOK)
	write := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(writeGrace))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	ctx := req.Context()
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		changed := r.Wait(id) // taken before reading, so no change is missed in between
		events, err := r.Events(ctx, id, after, eventBatch)
		if err != nil {
			return
		}
		for _, e := range events {
			if !write("id: %d\ndata: %s\n\n", e.ID, e.Part) {
				return
			}
			after = e.ID
		}
		if len(events) == eventBatch {
			continue
		}
		s, err := r.Get(ctx, id)
		if err != nil || !s.Running() {
			// Idle (or deleted): a last read catches events stored just before the state changed.
			if rest, err := r.Events(ctx, id, after, eventBatch); err == nil && len(rest) > 0 {
				continue
			}
			write("data: [DONE]\n\n")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-ping.C:
			if !write(": ping\n\n") {
				return
			}
		}
	}
}

// StreamStart is where a stream without Last-Event-ID begins: the start of the running turn, as
// the AI SDK replays a whole turn when it resumes. ok is false when no turn runs (204).
func (r *Runtime) StreamStart(ctx context.Context, id string) (after int64, ok bool, err error) {
	s, err := r.Get(ctx, id)
	if err != nil {
		return 0, false, err
	}
	if !s.Running() {
		return 0, false, nil
	}
	after, err = r.TurnStart(ctx, id, s.Turn)
	return after, err == nil, err
}
