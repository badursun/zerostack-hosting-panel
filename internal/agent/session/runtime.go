package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

// Config holds the technical protections of a turn (ADR-0028): no money limits here, those are
// the user's own per provider.
type Config struct {
	System      string        // fixed system prompt (byte-stable for prompt caching)
	MaxRunning  int           // turns at the same time in the installation
	MaxCalls    int           // model calls in one turn
	TurnTimeout time.Duration // wall clock of one turn
	RepeatLimit int           // the same tool call (name and input) this many times in a row ends the turn
	MaxOutput   int           // bytes of one tool result the model reads
	FlushEvery  time.Duration // text deltas are stored in pieces at most this far apart
}

// DefaultConfig is what the ADR names.
func DefaultConfig() Config {
	return Config{MaxRunning: 2, MaxCalls: 50, TurnTimeout: 30 * time.Minute, RepeatLimit: 3, MaxOutput: 64 << 10, FlushEvery: 100 * time.Millisecond}
}

// TurnReport is handed to OnTurnEnd once per turn, for the audit log.
type TurnReport struct {
	Session  Session
	Turn     int
	Calls    int
	Usage    Usage
	Result   string // stop | length | content-filter | error | interrupted | other
	Reason   string // a code when the turn did not end normally
	Duration time.Duration
}

// Drafts gives a session its draft; the operation layer creates it on first use.
type Drafts interface {
	EnsureDraft(ctx context.Context, s Session) (string, error)
}

// Runtime runs the sessions of one installation.
type Runtime struct {
	db     *db.DB
	model  Model
	tools  Tools
	drafts Drafts
	cfg    Config
	log    *slog.Logger
	now    func() time.Time

	// OnTurnEnd, when set, is called after every turn (for the audit log).
	OnTurnEnd func(TurnReport)

	mu      sync.Mutex
	base    context.Context
	stopAll context.CancelFunc
	running map[string]context.CancelCauseFunc
	hubs    map[string]chan struct{}
	wg      sync.WaitGroup
}

var (
	errStopped  = errors.New("stopped by the user")
	errShutdown = errors.New("server shutting down")
)

// New makes a runtime. Call Recover once before serving.
func New(d *db.DB, model Model, tools Tools, drafts Drafts, cfg Config, log *slog.Logger) *Runtime {
	base, stop := context.WithCancel(context.Background())
	return &Runtime{db: d, model: model, tools: tools, drafts: drafts, cfg: cfg, log: log, now: time.Now,
		base: base, stopAll: stop, running: map[string]context.CancelCauseFunc{}, hubs: map[string]chan struct{}{}}
}

// Recover marks turns that were running when the server stopped as interrupted. Nothing is run
// again on its own: the user continues with a new message.
func (r *Runtime) Recover(ctx context.Context) error {
	rows, err := r.db.R.QueryContext(ctx, `SELECT id, turn FROM agent_sessions WHERE state IN (?, ?)`, StateRunning, StateStopping)
	if err != nil {
		return err
	}
	type open struct {
		id   string
		turn int
	}
	var list []open
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.id, &o.turn); err != nil {
			rows.Close()
			return err
		}
		list = append(list, o)
	}
	rows.Close()
	for _, o := range list {
		r.endInterrupted(ctx, o.id, o.turn, "restart")
	}
	return nil
}

func (r *Runtime) endInterrupted(ctx context.Context, id string, turn int, reason string) {
	r.addEvent(ctx, id, turn, map[string]any{"type": "data-zs-state", "data": map[string]any{"state": StateInterrupted, "reason": reason}})
	r.addEvent(ctx, id, turn, map[string]any{"type": "finish", "finishReason": "interrupted"})
	if _, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET state = ?, error = ?, updated_at = ? WHERE id = ?`,
		StateInterrupted, "agent.interrupted_"+reason, r.now().UnixMilli(), id); err != nil {
		r.log.Error("cannot mark an agent session interrupted", "session", id, "error", err)
	}
	r.notify(id)
}

// Close stops every running turn (they end as interrupted) and waits for them.
func (r *Runtime) Close() {
	r.mu.Lock()
	for _, cancel := range r.running {
		cancel(errShutdown)
	}
	r.mu.Unlock()
	r.wg.Wait()
	r.stopAll()
}

// Wait returns a channel closed at the next change of the session (a new event, a state change).
func (r *Runtime) Wait(id string) <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch, ok := r.hubs[id]
	if !ok {
		ch = make(chan struct{})
		r.hubs[id] = ch
	}
	return ch
}

func (r *Runtime) notify(id string) {
	r.mu.Lock()
	if ch, ok := r.hubs[id]; ok {
		close(ch)
		delete(r.hubs, id)
	}
	r.mu.Unlock()
}

// Send stores a user message and starts a turn in the background. It returns the turn number.
func (r *Runtime) Send(ctx context.Context, id, text string, uploads []string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" && len(uploads) == 0 {
		return 0, ErrEmpty
	}
	r.mu.Lock()
	if _, busy := r.running[id]; busy {
		r.mu.Unlock()
		return 0, ErrBusy
	}
	if len(r.running) >= r.cfg.MaxRunning {
		r.mu.Unlock()
		return 0, ErrFull
	}
	turnCtx, cancel := context.WithCancelCause(r.base)
	r.running[id] = cancel
	r.mu.Unlock()
	release := func() {
		r.mu.Lock()
		delete(r.running, id)
		r.mu.Unlock()
		cancel(nil)
	}

	s, err := r.Get(ctx, id)
	if err != nil {
		release()
		return 0, err
	}
	now := r.now().UnixMilli()
	newTitle := s.Title
	if newTitle == "" {
		newTitle = title(text)
	}
	res, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET state = ?, turn = turn + 1, title = ?, error = '', updated_at = ?
		WHERE id = ? AND state NOT IN (?, ?)`, StateRunning, newTitle, now, id, StateRunning, StateStopping)
	if err := affected(res, err); err != nil {
		release()
		if errors.Is(err, ErrNotFound) {
			return 0, ErrBusy
		}
		return 0, err
	}
	s.Turn++
	s.State, s.Title = StateRunning, newTitle
	parts := []Part{}
	if text != "" {
		parts = append(parts, Part{Text: text})
	}
	for _, u := range uploads {
		parts = append(parts, Part{Upload: u})
	}
	if err := r.addMessage(ctx, id, s.Turn, Message{Role: "user", Parts: parts}, Usage{}); err != nil {
		release()
		r.setIdle(context.WithoutCancel(ctx), id, "agent.failed")
		return 0, err
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer release()
		r.runTurn(turnCtx, s)
	}()
	return s.Turn, nil
}

// Stop cancels the running turn of a session. It is a no-op when nothing runs.
func (r *Runtime) Stop(ctx context.Context, id string) error {
	if _, err := r.Get(ctx, id); err != nil {
		return err
	}
	r.mu.Lock()
	cancel, ok := r.running[id]
	r.mu.Unlock()
	if !ok {
		return nil
	}
	if _, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET state = ?, updated_at = ? WHERE id = ? AND state = ?`,
		StateStopping, r.now().UnixMilli(), id, StateRunning); err != nil {
		return err
	}
	cancel(errStopped)
	r.notify(id)
	return nil
}

func (r *Runtime) setIdle(ctx context.Context, id, code string) {
	if _, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET state = ?, error = ?, updated_at = ? WHERE id = ?`,
		StateIdle, code, r.now().UnixMilli(), id); err != nil {
		r.log.Error("cannot end an agent turn", "session", id, "error", err)
	}
	r.notify(id)
}

// turn is the state of one running turn.
type turn struct {
	r       *Runtime
	ctx     context.Context // for storing: not cancelled by Stop
	s       Session
	textID  string
	text    strings.Builder
	lastOut time.Time
	parts   int
}

func (t *turn) emit(part map[string]any) {
	if part["type"] != "text-delta" {
		t.flushText()
	}
	t.r.addEvent(t.ctx, t.s.ID, t.s.Turn, part)
}

func (t *turn) textDelta(d string) {
	if t.textID == "" {
		t.parts++
		t.textID = fmt.Sprintf("t%d", t.parts)
		t.emit(map[string]any{"type": "text-start", "id": t.textID})
		t.lastOut = t.r.now()
	}
	t.text.WriteString(d)
	if t.text.Len() >= 512 || t.r.now().Sub(t.lastOut) >= t.r.cfg.FlushEvery {
		t.flushText()
	}
}

func (t *turn) flushText() {
	if t.text.Len() == 0 {
		return
	}
	d := t.text.String()
	t.text.Reset()
	t.lastOut = t.r.now()
	t.r.addEvent(t.ctx, t.s.ID, t.s.Turn, map[string]any{"type": "text-delta", "id": t.textID, "delta": d})
}

func (t *turn) endText() {
	if t.textID == "" {
		return
	}
	t.flushText()
	t.r.addEvent(t.ctx, t.s.ID, t.s.Turn, map[string]any{"type": "text-end", "id": t.textID})
	t.textID = ""
}

func (r *Runtime) runTurn(ctx context.Context, s Session) {
	started := r.now()
	store := context.WithoutCancel(ctx)
	t := &turn{r: r, ctx: store, s: s}
	report := TurnReport{Session: s, Turn: s.Turn}
	ctx, cancelTimeout := context.WithTimeoutCause(ctx, r.cfg.TurnTimeout, errTurnTimeout)
	defer cancelTimeout()

	// The user's message as an event too, so another device that follows the session shows it.
	if user, err := r.lastUser(store, s.ID); err == nil {
		t.emit(map[string]any{"type": "data-zs-user", "data": user})
	}
	t.emit(map[string]any{"type": "start", "messageId": fmt.Sprintf("%s-%d", s.ID, s.Turn)})
	t.emit(map[string]any{"type": "data-zs-state", "data": map[string]any{"state": StateRunning}})
	result, reason := r.loop(ctx, t, &report)
	t.endText()

	report.Result, report.Reason = result, reason
	report.Duration = r.now().Sub(started)
	if r.OnTurnEnd != nil {
		r.OnTurnEnd(report) // before the session turns idle, so a reader that saw idle sees the report too
	}
	cause := context.Cause(ctx)
	switch {
	case result == "interrupted" && errors.Is(cause, errShutdown):
		r.endInterrupted(store, s.ID, s.Turn, "shutdown")
	default:
		if result == "interrupted" {
			t.emit(map[string]any{"type": "data-zs-state", "data": map[string]any{"state": StateIdle, "reason": "stopped"}})
		} else {
			t.emit(map[string]any{"type": "data-zs-state", "data": map[string]any{"state": StateIdle, "reason": reason}})
		}
		t.emit(map[string]any{"type": "finish", "finishReason": result})
		r.setIdle(store, s.ID, reason)
	}
}

var errTurnTimeout = errors.New("turn took too long")

// loop runs model calls and tools until the model ends its answer or a protection stops it.
// It returns the AI SDK finish reason and, when the turn did not end normally, a code.
func (r *Runtime) loop(ctx context.Context, t *turn, report *TurnReport) (string, string) {
	s := t.s
	scope := Scope{SessionID: s.ID, SiteID: s.SiteID, DraftID: s.DraftID}
	if r.drafts != nil {
		id, err := r.drafts.EnsureDraft(ctx, s)
		if err != nil {
			r.log.Error("cannot open the agent's draft", "session", s.ID, "error", err)
			return "error", "agent.draft_failed"
		}
		if id != "" && id != s.DraftID {
			scope.DraftID = id
			if _, err := r.db.W.ExecContext(t.ctx, `UPDATE agent_sessions SET draft_id = ? WHERE id = ?`, id, s.ID); err != nil {
				return "error", "agent.failed"
			}
		}
	}
	var specs []ToolSpec
	if r.tools != nil {
		specs = r.tools.Specs()
	}
	lastCall, repeats := "", 0
	for {
		if report.Calls >= r.cfg.MaxCalls {
			return "other", "agent.too_many_steps"
		}
		if reason, stop := stopReason(ctx); stop {
			return reason, codeFor(ctx)
		}
		report.Calls++
		history, err := r.Messages(t.ctx, s.ID)
		if err != nil {
			return "error", "agent.failed"
		}
		msgs := make([]Message, len(history))
		for i, m := range history {
			msgs[i] = m.Message
		}
		msgs = closeOpenCalls(msgs)
		t.emit(map[string]any{"type": "start-step"})
		var said strings.Builder // the text of this call, kept if the call is cut off
		res, err := r.model.Stream(ctx, ModelRequest{Provider: s.Provider, Model: s.Model, System: r.cfg.System, Tools: specs, Messages: msgs, SessionID: s.ID},
			func(e ModelEvent) {
				switch {
				case e.TextDelta != "":
					said.WriteString(e.TextDelta)
					t.textDelta(e.TextDelta)
				case e.ToolCall != nil:
					t.endText()
					t.emit(map[string]any{"type": "tool-input-start", "toolCallId": e.ToolCall.ID, "toolName": e.ToolCall.Name})
					t.emit(map[string]any{"type": "tool-input-available", "toolCallId": e.ToolCall.ID, "toolName": e.ToolCall.Name, "input": e.ToolCall.Input})
				}
			})
		t.endText()
		if err != nil {
			t.emit(map[string]any{"type": "finish-step"})
			// What came before the cut stays in the conversation, and the tokens the provider
			// reported up to then are counted.
			if said.Len() > 0 || res.Usage != (Usage{}) {
				var parts []Part
				if said.Len() > 0 {
					parts = []Part{{Text: said.String()}}
				}
				report.Usage.add(res.Usage)
				if len(parts) > 0 {
					_ = r.addMessage(t.ctx, s.ID, s.Turn, Message{Role: "assistant", Parts: parts}, res.Usage)
				}
				r.addUsage(t.ctx, s.ID, res.Usage)
				if res.Usage != (Usage{}) {
					t.emit(map[string]any{"type": "data-zs-usage", "data": res.Usage})
				}
			}
			if reason, stop := stopReason(ctx); stop {
				return reason, codeFor(ctx)
			}
			code := ModelErrorCode(err)
			t.emit(map[string]any{"type": "error", "errorText": code})
			return "error", code
		}
		res.Message.Role = "assistant"
		report.Usage.add(res.Usage)
		if err := r.addMessage(t.ctx, s.ID, s.Turn, res.Message, res.Usage); err != nil {
			return "error", "agent.failed"
		}
		r.addUsage(t.ctx, s.ID, res.Usage)
		t.emit(map[string]any{"type": "data-zs-usage", "data": res.Usage})
		var calls []ToolCall
		for _, p := range res.Message.Parts {
			if p.ToolCall != nil {
				calls = append(calls, *p.ToolCall)
			}
		}
		if res.StopReason != "tool_use" || len(calls) == 0 {
			t.emit(map[string]any{"type": "finish-step"})
			switch res.StopReason {
			case "max_tokens":
				return "length", "agent.max_tokens"
			case "refusal":
				return "content-filter", "agent.refused"
			}
			return "stop", ""
		}
		results := make([]Part, 0, len(calls))
		for _, c := range calls {
			key := c.Name + "\x00" + string(c.Input)
			if key == lastCall {
				repeats++
			} else {
				lastCall, repeats = key, 1
			}
			if repeats >= r.cfg.RepeatLimit {
				t.emit(map[string]any{"type": "finish-step"})
				return "other", "agent.repeating"
			}
			var out ToolOutcome
			if r.tools == nil {
				out = ToolOutcome{Output: "tools are not available", IsError: true}
			} else {
				out = r.tools.Run(ctx, scope, c)
			}
			out = r.fit(out)
			if out.IsError {
				t.emit(map[string]any{"type": "tool-output-error", "toolCallId": c.ID, "errorText": out.Output})
			} else {
				t.emit(map[string]any{"type": "tool-output-available", "toolCallId": c.ID, "output": out.Output})
			}
			if out.Files != nil {
				t.emit(map[string]any{"type": "data-zs-files", "data": out.Files})
			}
			results = append(results, Part{ToolResult: &ToolResult{CallID: c.ID, Output: out.Output, IsError: out.IsError}})
		}
		if err := r.addMessage(t.ctx, s.ID, s.Turn, Message{Role: "tool", Parts: results}, Usage{}); err != nil {
			return "error", "agent.failed"
		}
		t.emit(map[string]any{"type": "finish-step"})
	}
}

func stopReason(ctx context.Context) (string, bool) {
	if ctx.Err() == nil {
		return "", false
	}
	if errors.Is(context.Cause(ctx), errTurnTimeout) {
		return "other", true
	}
	return "interrupted", true
}

func codeFor(ctx context.Context) string {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errTurnTimeout):
		return "agent.timeout"
	case errors.Is(cause, errShutdown):
		return "agent.interrupted_shutdown"
	default:
		return "agent.stopped"
	}
}

func (r *Runtime) addUsage(ctx context.Context, id string, u Usage) {
	s, err := r.Get(ctx, id)
	if err != nil {
		return
	}
	s.Usage.add(u)
	b, _ := json.Marshal(s.Usage)
	if _, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET usage = ?, updated_at = ? WHERE id = ?`, string(b), r.now().UnixMilli(), id); err != nil {
		r.log.Error("cannot store agent usage", "session", id, "error", err)
	}
}

// ModelError lets a model adapter name what went wrong; the code goes to the panel.
type ModelError interface{ AgentCode() string }

// ModelErrorCode is the panel code for a model call error.
func ModelErrorCode(err error) string {
	var me ModelError
	if errors.As(err, &me) {
		return me.AgentCode()
	}
	return "agent.model_failed"
}

// fit keeps a tool result within what the model gets at once. A longer one is not cut (a cut
// JSON loses its end, such as the offset of the rest of a file): the model gets an error that
// says to ask for less.
func (r *Runtime) fit(out ToolOutcome) ToolOutcome {
	if r.cfg.MaxOutput <= 0 || len(out.Output) <= r.cfg.MaxOutput {
		return out
	}
	b, _ := json.Marshal(map[string]any{"error": "tool.output_too_large", "params": map[string]any{"size": len(out.Output), "max": r.cfg.MaxOutput}})
	return ToolOutcome{Output: string(b), IsError: true, Files: out.Files}
}

// closeOpenCalls gives every tool call of the history a result. A turn that ended between a call
// and its result (Stop, the repeat guard, a restart) left it open, and providers refuse a
// conversation with a tool call that has no result. The added result says the tool did not run;
// it is not stored.
func closeOpenCalls(msgs []Message) []Message {
	out := make([]Message, 0, len(msgs)+1)
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		out = append(out, m)
		if m.Role != "assistant" {
			continue
		}
		var calls []string
		for _, p := range m.Parts {
			if p.ToolCall != nil {
				calls = append(calls, p.ToolCall.ID)
			}
		}
		if len(calls) == 0 {
			continue
		}
		answered := map[string]bool{}
		var results Message
		if i+1 < len(msgs) && msgs[i+1].Role == "tool" {
			results = msgs[i+1]
			results.Parts = append([]Part(nil), results.Parts...)
			i++
			for _, p := range results.Parts {
				if p.ToolResult != nil {
					answered[p.ToolResult.CallID] = true
				}
			}
		} else {
			results = Message{Role: "tool"}
		}
		for _, id := range calls {
			if !answered[id] {
				results.Parts = append(results.Parts, Part{ToolResult: &ToolResult{CallID: id, Output: `{"error":"tool.not_run"}`, IsError: true}})
			}
		}
		out = append(out, results)
	}
	return out
}

// lastUser is the newest user message in the UI shape, for the data-zs-user event.
func (r *Runtime) lastUser(ctx context.Context, id string) (UIMessage, error) {
	list, err := r.Messages(ctx, id)
	if err != nil {
		return UIMessage{}, err
	}
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Role == "user" {
			ui := UIMessages(id, list[i:i+1])
			if len(ui) == 1 {
				return ui[0], nil
			}
		}
	}
	return UIMessage{}, ErrNotFound
}
