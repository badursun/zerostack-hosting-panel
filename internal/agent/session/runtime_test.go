package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

// scriptModel answers each call with the next step; a step may block until released.
type scriptModel struct {
	mu    sync.Mutex
	steps []func(ctx context.Context, req ModelRequest, emit func(ModelEvent)) (ModelResult, error)
	reqs  []ModelRequest
}

func (m *scriptModel) Stream(ctx context.Context, req ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	n := len(m.reqs) - 1
	var step func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error)
	if n < len(m.steps) {
		step = m.steps[n]
	} else if len(m.steps) > 0 {
		step = m.steps[len(m.steps)-1]
	}
	m.mu.Unlock()
	if step == nil {
		return ModelResult{}, errors.New("no step")
	}
	return step(ctx, req, emit)
}

func say(text string) func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error) {
	return func(_ context.Context, _ ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
		for _, w := range strings.SplitAfter(text, " ") {
			emit(ModelEvent{TextDelta: w})
		}
		return ModelResult{StopReason: "end", Message: Message{Parts: []Part{{Text: text}}, Raw: []json.RawMessage{json.RawMessage(`{"vendor":"item"}`)}, Wire: "messages"},
			Usage: Usage{Input: 100, Output: 10, CacheRead: 80}}, nil
	}
}

func callTool(id, name, input string) func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error) {
	return func(_ context.Context, _ ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
		c := &ToolCall{ID: id, Name: name, Input: json.RawMessage(input)}
		emit(ModelEvent{TextDelta: "Looking. "})
		emit(ModelEvent{ToolCall: c})
		return ModelResult{StopReason: "tool_use", Message: Message{Parts: []Part{{Text: "Looking. "}, {ToolCall: c}}}, Usage: Usage{Input: 50, Output: 5}}, nil
	}
}

type fakeTools struct {
	mu     sync.Mutex
	scopes []Scope
}

func (f *fakeTools) Specs() []ToolSpec {
	return []ToolSpec{{Name: "read_file", Description: "Read a file", Input: json.RawMessage(`{"type":"object"}`)}}
}

func (f *fakeTools) Run(_ context.Context, scope Scope, call ToolCall) ToolOutcome {
	f.mu.Lock()
	f.scopes = append(f.scopes, scope)
	f.mu.Unlock()
	if call.Name == "write_file" {
		return ToolOutcome{Output: "written", Files: &FileChanges{Changed: []string{"index.html"}}}
	}
	return ToolOutcome{Output: "<h1>Hi</h1>"}
}

type fakeDrafts struct{}

func (fakeDrafts) EnsureDraft(context.Context, Session) (string, error) { return "draft-1", nil }

func newRuntime(t *testing.T, m Model, cfg Config) (*Runtime, *fakeTools) {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	tools := &fakeTools{}
	r := New(d, m, tools, fakeDrafts{}, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(r.Close)
	return r, tools
}

func waitIdle(t *testing.T, r *Runtime, id string) Session {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		changed := r.Wait(id) // before reading, so no change is missed
		s, err := r.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !s.Running() {
			return s
		}
		select {
		case <-changed:
		case <-time.After(time.Until(deadline)):
			t.Fatalf("session still %s", s.State)
		}
	}
}

func partTypes(t *testing.T, r *Runtime, id string, after int64) []string {
	t.Helper()
	events, err := r.Events(context.Background(), id, after, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		var p struct{ Type string }
		_ = json.Unmarshal(e.Part, &p)
		out = append(out, p.Type)
	}
	return out
}

func TestTurnWithToolCall(t *testing.T) {
	t.Parallel()
	m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
		callTool("c1", "read_file", `{"path":"index.html"}`), say("The title is Hi."),
	}}
	cfg := DefaultConfig()
	cfg.System = "You edit one static site."
	r, tools := newRuntime(t, m, cfg)
	ctx := context.Background()
	s, err := r.Create(ctx, "site-1", "anthropic-1", "model-x")
	if err != nil {
		t.Fatal(err)
	}
	var reports []TurnReport
	r.OnTurnEnd = func(rep TurnReport) { reports = append(reports, rep) }
	if turn, err := r.Send(ctx, s.ID, "  What is the   title of the home page?  ", nil); err != nil || turn != 1 {
		t.Fatalf("send: %d %v", turn, err)
	}
	s = waitIdle(t, r, s.ID)
	if s.Title != "What is the title of the home page?" || s.DraftID != "draft-1" || s.Error != "" {
		t.Fatalf("session: %+v", s)
	}
	if s.Usage.Input != 150 || s.Usage.Output != 15 || s.Usage.CacheRead != 80 {
		t.Fatalf("usage: %+v", s.Usage)
	}
	got := strings.Join(partTypes(t, r, s.ID, 0), ",")
	want := "data-zs-user,start,data-zs-state,start-step,text-start,text-delta,text-end,tool-input-start,tool-input-available,data-zs-usage,tool-output-available,finish-step," +
		"start-step,text-start,text-delta,text-end,data-zs-usage,finish-step,data-zs-state,finish"
	if got != want {
		t.Fatalf("events:\n got %s\nwant %s", got, want)
	}
	if len(tools.scopes) != 1 || tools.scopes[0] != (Scope{SessionID: s.ID, SiteID: "site-1", DraftID: "draft-1"}) {
		t.Fatalf("tool scope: %+v", tools.scopes)
	}
	// The second call carries the whole transcript, the system prompt and the session id.
	if len(m.reqs) != 2 || len(m.reqs[1].Messages) != 3 || m.reqs[1].System != cfg.System || m.reqs[1].SessionID != s.ID || m.reqs[1].Model != "model-x" {
		t.Fatalf("second request: %+v", m.reqs[1])
	}
	if res := m.reqs[1].Messages[2].Parts[0].ToolResult; res == nil || res.CallID != "c1" || res.Output != "<h1>Hi</h1>" {
		t.Fatalf("tool result sent back: %+v", m.reqs[1].Messages[2])
	}
	msgs, err := r.Messages(ctx, s.ID)
	if err != nil || len(msgs) != 4 || string(msgs[3].Raw[0]) != `{"vendor":"item"}` || msgs[3].Wire != "messages" {
		t.Fatalf("transcript: %v %+v", err, msgs)
	}
	ui := UIMessages(s.ID, msgs)
	if len(ui) != 2 || ui[0].Role != "user" || ui[1].Role != "assistant" {
		t.Fatalf("ui: %+v", ui)
	}
	b, _ := json.Marshal(ui[1])
	if !strings.Contains(string(b), `"type":"tool-read_file"`) || !strings.Contains(string(b), `"state":"output-available"`) || strings.Contains(string(b), "vendor") {
		t.Fatalf("assistant ui message: %s", b)
	}
	if len(reports) != 1 || reports[0].Result != "stop" || reports[0].Calls != 2 {
		t.Fatalf("report: %+v", reports)
	}
	if _, err := r.Send(ctx, s.ID, "   ", nil); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty message: %v", err)
	}
}

func TestStreamResumesAndEnds(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
		func(ctx context.Context, req ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
			emit(ModelEvent{TextDelta: "Working"})
			<-release
			return say(" done.")(ctx, req, emit)
		},
	}}
	cfg := DefaultConfig()
	cfg.FlushEvery = 0
	r, _ := newRuntime(t, m, cfg)
	ctx := context.Background()
	s, _ := r.Create(ctx, "site-1", "p", "m")
	before, _ := r.LastEvent(ctx, s.ID)
	if _, err := r.Send(ctx, s.ID, "Go", nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var after int64
		_, _ = fmtSscan(req.Header.Get("Last-Event-ID"), &after)
		r.ServeStream(w, req, s.ID, after)
	}))
	defer srv.Close()

	// First connection: read until the first text arrives, then drop it.
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Last-Event-ID", fmtInt(before))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Header.Get(StreamHeader) != "v1" || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("headers: %v", res.Header)
	}
	var lastID string
	buf := make([]byte, 0, 4096)
	chunk := make([]byte, 512)
	for !strings.Contains(string(buf), `"delta":"Working"`) {
		n, err := res.Body.Read(chunk)
		if err != nil {
			t.Fatalf("read: %v (%s)", err, buf)
		}
		buf = append(buf, chunk[:n]...)
	}
	res.Body.Close()
	for _, line := range strings.Split(string(buf), "\n") {
		if id, ok := strings.CutPrefix(line, "id: "); ok {
			lastID = id
		}
	}
	if s2, _ := r.Get(ctx, s.ID); !s2.Running() {
		t.Fatal("dropping the stream stopped the turn")
	}
	close(release)

	// Reconnect with Last-Event-ID: only what came after, then [DONE].
	req, _ = http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Last-Event-ID", lastID)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(res.Body)
	res.Body.Close()
	text := string(rest)
	if strings.Contains(text, `"delta":"Working"`) || !strings.Contains(text, `"delta":"done."`) || !strings.HasSuffix(text, "data: [DONE]\n\n") {
		t.Fatalf("resumed stream (%d, last %q):\n%s", res.StatusCode, lastID, text)
	}
	if !strings.Contains(text, `"finishReason":"stop"`) {
		t.Fatalf("no finish: %s", text)
	}
	if after, ok, err := r.StreamStart(ctx, s.ID); err != nil || ok || after != 0 {
		t.Fatalf("stream start of an idle session: %d %v %v", after, ok, err)
	}
}

func TestStopAndProtections(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("stop", func(t *testing.T) {
		t.Parallel()
		m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
			func(ctx context.Context, _ ModelRequest, _ func(ModelEvent)) (ModelResult, error) {
				<-ctx.Done()
				return ModelResult{}, ctx.Err()
			},
		}}
		r, _ := newRuntime(t, m, DefaultConfig())
		s, _ := r.Create(ctx, "site", "p", "m")
		if _, err := r.Send(ctx, s.ID, "loop", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, s.ID, "again", nil); !errors.Is(err, ErrBusy) {
			t.Fatalf("second send while running: %v", err)
		}
		if err := r.Delete(ctx, s.ID); !errors.Is(err, ErrBusy) {
			t.Fatalf("delete while running: %v", err)
		}
		if err := r.Stop(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		s = waitIdle(t, r, s.ID)
		if s.State != StateIdle || s.Error != "agent.stopped" {
			t.Fatalf("after stop: %+v", s)
		}
		types := partTypes(t, r, s.ID, 0)
		if types[len(types)-1] != "finish" {
			t.Fatalf("events: %v", types)
		}
		if err := r.Delete(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Get(ctx, s.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
	})
	t.Run("repeat", func(t *testing.T) {
		t.Parallel()
		m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){callTool("c", "read_file", `{"path":"a"}`)}}
		r, _ := newRuntime(t, m, DefaultConfig())
		s, _ := r.Create(ctx, "site", "p", "m")
		r.Send(ctx, s.ID, "go", nil)
		if s = waitIdle(t, r, s.ID); s.Error != "agent.repeating" || len(m.reqs) != 3 {
			t.Fatalf("repeat: %+v calls=%d", s, len(m.reqs))
		}
	})
	t.Run("max calls", func(t *testing.T) {
		t.Parallel()
		n := 0
		var mu sync.Mutex
		m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
			func(ctx context.Context, req ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
				mu.Lock()
				n++
				input := `{"path":"` + fmtInt(int64(n)) + `"}`
				mu.Unlock()
				return callTool("c", "read_file", input)(ctx, req, emit)
			},
		}}
		cfg := DefaultConfig()
		cfg.MaxCalls = 4
		r, _ := newRuntime(t, m, cfg)
		s, _ := r.Create(ctx, "site", "p", "m")
		r.Send(ctx, s.ID, "go", nil)
		if s = waitIdle(t, r, s.ID); s.Error != "agent.too_many_steps" || len(m.reqs) != 4 {
			t.Fatalf("max calls: %+v calls=%d", s, len(m.reqs))
		}
	})
	t.Run("installation limit", func(t *testing.T) {
		t.Parallel()
		block := make(chan struct{})
		m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
			func(ctx context.Context, req ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
				<-block
				return say("ok")(ctx, req, emit)
			},
		}}
		cfg := DefaultConfig()
		cfg.MaxRunning = 1
		r, _ := newRuntime(t, m, cfg)
		a, _ := r.Create(ctx, "site", "p", "m")
		b, _ := r.Create(ctx, "site", "p", "m")
		r.Send(ctx, a.ID, "one", nil)
		if _, err := r.Send(ctx, b.ID, "two", nil); !errors.Is(err, ErrFull) {
			t.Fatalf("second session: %v", err)
		}
		close(block)
		waitIdle(t, r, a.ID)
	})
	t.Run("model error", func(t *testing.T) {
		t.Parallel()
		m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
			func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error) {
				return ModelResult{}, codedErr("agent.key_refused")
			},
		}}
		r, _ := newRuntime(t, m, DefaultConfig())
		s, _ := r.Create(ctx, "site", "p", "m")
		r.Send(ctx, s.ID, "go", nil)
		if s = waitIdle(t, r, s.ID); s.State != StateIdle || s.Error != "agent.key_refused" {
			t.Fatalf("model error: %+v", s)
		}
		events, _ := r.Events(ctx, s.ID, 0, 100)
		found := false
		for _, e := range events {
			found = found || strings.Contains(string(e.Part), `"errorText":"agent.key_refused"`)
		}
		if !found {
			t.Fatal("no error part")
		}
	})
}

type codedErr string

func (e codedErr) Error() string     { return string(e) }
func (e codedErr) AgentCode() string { return string(e) }

// A turn that was running when the server stopped is marked interrupted, never run again.
func TestRecoverMarksInterrupted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){say("x")}}
	r, _ := newRuntime(t, m, DefaultConfig())
	s, _ := r.Create(ctx, "site", "p", "m")
	if _, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET state = 'running', turn = 3 WHERE id = ?`, s.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ = r.Get(ctx, s.ID)
	if s.State != StateInterrupted || s.Error != "agent.interrupted_restart" || len(m.reqs) != 0 {
		t.Fatalf("after recover: %+v calls=%d", s, len(m.reqs))
	}
	if got := strings.Join(partTypes(t, r, s.ID, 0), ","); got != "data-zs-state,finish" {
		t.Fatalf("events: %s", got)
	}
	// The user continues with a new message.
	if _, err := r.Send(ctx, s.ID, "continue", nil); err != nil {
		t.Fatal(err)
	}
	if s = waitIdle(t, r, s.ID); s.State != StateIdle || s.Turn != 4 {
		t.Fatalf("continued: %+v", s)
	}
}

func fmtInt(n int64) string { return strconv.FormatInt(n, 10) }

func fmtSscan(s string, n *int64) (int, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, err
	}
	*n = v
	return 1, nil
}

// QA #5: a turn that ended between a tool call and its result does not break the next message.
func TestOpenToolCallsAreClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
		callTool("c", "read_file", `{"path":"/a"}`), callTool("c", "read_file", `{"path":"/a"}`), callTool("c", "read_file", `{"path":"/a"}`), say("ok"),
	}}
	r, _ := newRuntime(t, m, DefaultConfig())
	s, _ := r.Create(ctx, "site", "p", "m")
	r.Send(ctx, s.ID, "go", nil)
	if s = waitIdle(t, r, s.ID); s.Error != "agent.repeating" {
		t.Fatalf("first turn: %+v", s)
	}
	r.Send(ctx, s.ID, "go on", nil)
	waitIdle(t, r, s.ID)
	last := m.reqs[len(m.reqs)-1].Messages
	for i, msg := range last {
		if msg.Role != "assistant" {
			continue
		}
		for _, p := range msg.Parts {
			if p.ToolCall == nil {
				continue
			}
			found := false
			if i+1 < len(last) && last[i+1].Role == "tool" {
				for _, q := range last[i+1].Parts {
					found = found || q.ToolResult != nil && q.ToolResult.CallID == p.ToolCall.ID
				}
			}
			if !found {
				t.Fatalf("tool call %s at %d has no result in the next request", p.ToolCall.ID, i)
			}
		}
	}
}

// QA #4: a tool result longer than the model may get is an error that says so, never a cut JSON.
func TestOversizeToolResult(t *testing.T) {
	t.Parallel()
	r, _ := newRuntime(t, &scriptModel{}, DefaultConfig())
	out := r.fit(ToolOutcome{Output: `{"text":"` + strings.Repeat("x", 70<<10) + `","next":71680}`})
	if !out.IsError || !strings.Contains(out.Output, "tool.output_too_large") {
		t.Fatalf("oversize: %+v", out.Output[:80])
	}
	if small := r.fit(ToolOutcome{Output: `{"next":5}`}); small.IsError || small.Output != `{"next":5}` {
		t.Fatalf("small: %+v", small)
	}
}

// QA #6: Stop keeps the text that already came and counts the tokens the provider reported.
func TestStopKeepsWhatCame(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := &scriptModel{steps: []func(context.Context, ModelRequest, func(ModelEvent)) (ModelResult, error){
		func(ctx context.Context, _ ModelRequest, emit func(ModelEvent)) (ModelResult, error) {
			emit(ModelEvent{TextDelta: "Half an answer"})
			<-ctx.Done()
			return ModelResult{Usage: Usage{Input: 900, Output: 4}}, ctx.Err()
		},
	}}
	cfg := DefaultConfig()
	cfg.FlushEvery = 0 // the text reaches the events at once
	r, _ := newRuntime(t, m, cfg)
	s, _ := r.Create(ctx, "site", "p", "m")
	r.Send(ctx, s.ID, "go", nil)
	for {
		changed := r.Wait(s.ID)
		events, _ := r.Events(ctx, s.ID, 0, 100)
		if len(events) > 0 && strings.Contains(string(events[len(events)-1].Part), "text-delta") {
			break
		}
		<-changed
	}
	r.Stop(ctx, s.ID)
	s = waitIdle(t, r, s.ID)
	if s.Error != "agent.stopped" || s.Usage.Input != 900 || s.Usage.Output != 4 {
		t.Fatalf("after stop: %+v", s)
	}
	msgs, _ := r.Messages(ctx, s.ID)
	if len(msgs) != 2 || msgs[1].Role != "assistant" || msgs[1].Parts[0].Text != "Half an answer" {
		t.Fatalf("transcript: %+v", msgs)
	}
}
