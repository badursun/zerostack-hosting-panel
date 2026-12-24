package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	zdb "github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/logging"
)

// restartModel is a fake model. Its steps answer the calls in order; a nil step streams a little
// text and then holds the call open until it is canceled, like a slow model.
type restartModel struct {
	mu      sync.Mutex
	steps   []func(provider.Request) provider.Result
	reqs    []provider.Request
	holding chan struct{} // gets a value when a call holds
}

func (m *restartModel) ID() string                                       { return "fake" }
func (m *restartModel) Kind() string                                     { return "fake" }
func (m *restartModel) Models(context.Context) ([]provider.Model, error) { return nil, nil }
func (m *restartModel) Check(context.Context) error                      { return nil }
func (m *restartModel) Quota(context.Context) ([]provider.Meter, error) {
	return nil, provider.ErrNotProvided
}

func (m *restartModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reqs)
}

func (m *restartModel) Stream(ctx context.Context, req provider.Request, emit func(provider.Event)) (provider.Result, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	n := len(m.reqs)
	var step func(provider.Request) provider.Result
	if n <= len(m.steps) {
		step = m.steps[n-1]
	}
	m.mu.Unlock()
	if step == nil {
		emit(provider.Event{TextDelta: "Working on it"})
		m.holding <- struct{}{}
		<-ctx.Done()
		return provider.Result{Usage: provider.Usage{Input: 50}}, ctx.Err()
	}
	res := step(req)
	for _, p := range res.Message.Parts {
		switch {
		case p.Type == provider.PartText:
			emit(provider.Event{TextDelta: p.Text})
		case p.ToolCall != nil:
			emit(provider.Event{ToolCall: p.ToolCall})
		}
	}
	return res, nil
}

func writeStep(id, path, content string) func(provider.Request) provider.Result {
	return func(provider.Request) provider.Result {
		in, _ := json.Marshal(map[string]string{"path": path, "content": content})
		call := &provider.ToolCall{ID: id, Name: "write_file", Input: in}
		return provider.Result{StopReason: provider.StopToolUse, Message: provider.Message{Role: provider.RoleAssistant,
			Parts: []provider.Part{{Type: provider.PartToolCall, ToolCall: call}}}}
	}
}

func textStep(text string) func(provider.Request) provider.Result {
	return func(provider.Request) provider.Result {
		return provider.Result{StopReason: provider.StopEnd, Message: provider.Message{Role: provider.RoleAssistant,
			Parts: []provider.Part{{Type: provider.PartText, Text: text}}}}
	}
}

// reopen starts a new control on the same data directory, as after a restart of the process.
func reopen(t *testing.T, e *env, m *restartModel) *env {
	t.Helper()
	s, err := New(context.Background(), e.s.cfg, logging.New(e.logs, "json", "info"))
	if err != nil {
		t.Fatal(err)
	}
	s.auth.Params = e.s.auth.Params
	s.agentProviders = func(context.Context, string) (provider.Provider, error) { return m, nil }
	t.Cleanup(func() { s.Close() })
	return &env{t: t, s: s, h: s.Handler(), logs: e.logs}
}

// toolResultFor reports whether the request's history answers the tool call id, and how.
func toolResultFor(req provider.Request, id string) (found, isError bool, output string) {
	for _, m := range req.Messages {
		for _, p := range m.Parts {
			if r := p.ToolResult; r != nil && r.CallID == id {
				return true, r.IsError, r.Output
			}
		}
	}
	return false, false, ""
}

// A restart in the middle of a turn: SIGTERM while the model streams (the process's context
// ends, then Close runs, as in main), then a crash between storing a tool call and its result.
// The session ends as interrupted, nothing runs again on its own, the draft keeps every finished
// change, the history stays valid for the vendor, and the next message works.
func TestAgentTurnSurvivesARestart(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, nil)
	e.s.cfg.FormsAddr = ""
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Restart site", "restart.example.com")
	m := &restartModel{holding: make(chan struct{}, 4), steps: []func(provider.Request) provider.Result{
		writeStep("c1", "/index.html", "<h1>Before the restart</h1>"),
		nil, // the second call is still streaming when the server stops
		textStep("Done after the restart."),
		writeStep("c2", "/about.html", "<p>About</p>"),
		nil,
		textStep("Continued after the crash."),
	}}
	e.s.agentProviders = func(context.Context, string) (provider.Provider, error) { return m, nil }
	rec := e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"site_id":"` + site + `","provider_id":"p1","model":"m1"}`})
	id := decodeBody(t, rec)["id"].(string)
	base := "/api/agent/sessions/" + id

	// The real listener, so the stop goes through Run's shutdown like a SIGTERM.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	e.s.controlListener = ln
	ctx, sigterm := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- e.s.Run(ctx) }()

	hr, _ := http.NewRequest("POST", "http://"+ln.Addr().String()+base+"/messages", strings.NewReader(`{"text":"Change the title"}`))
	hr.Host = panelHost
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Origin", origin)
	hr.Header.Set("X-CSRF-Token", csrf)
	hr.AddCookie(cookie)
	var res *http.Response
	for range 50 { // Run opens the listener for HTTP a moment after it starts
		if res, err = http.DefaultClient.Do(hr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
		hr.Body = io.NopCloser(strings.NewReader(`{"text":"Change the title"}`))
	}
	if err != nil {
		t.Fatal(err)
	}
	streamed := make(chan string, 1)
	go func() {
		var b strings.Builder
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			b.WriteString(sc.Text() + "\n")
		}
		res.Body.Close()
		streamed <- b.String()
	}()
	select {
	case <-m.holding:
	case <-time.After(20 * time.Second):
		t.Fatal("the turn did not reach its second model call")
	}

	started := time.Now()
	sigterm()
	select {
	case err := <-runErr:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("Run after SIGTERM: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not stop within 15 s of SIGTERM")
	}
	if err := e.s.Close(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("stopping took %s with a turn running", took)
	}
	select {
	case body := <-streamed:
		// How far the live stream got before the stop is a race with the shutdown; what counts is
		// what the events say after the restart (below).
		if !strings.Contains(body, `"type":"start"`) {
			t.Fatalf("stream before the stop:\n%s", body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the open stream did not end with the server")
	}

	// After the restart: interrupted, with the reason; nothing called the model again.
	e2 := reopen(t, e, m)
	var got struct {
		Session struct{ State, Error string }
	}
	_ = json.Unmarshal(e2.do(req{method: "GET", path: base, cookie: cookie}).Body.Bytes(), &got)
	if got.Session.State != "interrupted" || got.Session.Error != "agent.interrupted_shutdown" {
		t.Fatalf("after SIGTERM: %+v", got.Session)
	}
	time.Sleep(300 * time.Millisecond)
	if n := m.calls(); n != 2 {
		t.Fatalf("the model was called %d times, want 2 (nothing runs again on its own)", n)
	}
	// The events end with the interruption, so a panel that reconnects shows it.
	events := e2.do(req{method: "GET", path: base + "/stream", cookie: cookie, headers: map[string]string{"Last-Event-ID": "0"}}).Body.String()
	// The text that had come is kept.
	if !strings.Contains(events, `"state":"interrupted"`) || !strings.Contains(events, `"finishReason":"interrupted"`) ||
		!strings.Contains(events, "Working on it") {
		t.Fatalf("events after the restart:\n%s", events)
	}
	assertDraft := func(e *env, want ...string) {
		t.Helper()
		var d struct {
			Draft   struct{ State string }
			Changes []struct{ Path, Kind string }
		}
		_ = json.Unmarshal(e.do(req{method: "GET", path: base + "/draft", cookie: cookie}).Body.Bytes(), &d)
		var paths []string
		for _, c := range d.Changes {
			paths = append(paths, c.Path)
		}
		if d.Draft.State != "open" || strings.Join(paths, ",") != strings.Join(want, ",") {
			t.Fatalf("draft: %+v", d)
		}
	}
	assertDraft(e2, "/index.html")
	if rec := e2.do(req{method: "GET", path: base + "/draft/file?path=/index.html", cookie: cookie}); !strings.Contains(rec.Body.String(), "Before the restart") {
		t.Fatalf("draft file: %s", rec.Body.String())
	}

	// The next message works; the vendor gets a history in which c1 has its result.
	body := e2.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Go on"}`}).Body.String()
	if !strings.Contains(body, `"delta":"Done after the restart."`) || !strings.Contains(body, `"finishReason":"stop"`) {
		t.Fatalf("next message after the restart:\n%s", body)
	}
	if found, isErr, _ := toolResultFor(m.reqs[2], "c1"); !found || isErr {
		t.Fatalf("c1 in the history after the restart: %v %v", found, isErr)
	}

	// A crash between storing a tool call and its result: c2 is stored, its result is not, and
	// the session is still marked running (what a killed process leaves behind).
	go func() {
		e2.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Add an about page"}`})
	}()
	select {
	case <-m.holding:
	case <-time.After(20 * time.Second):
		t.Fatal("the second turn did not reach its held model call")
	}
	if err := e2.s.Close(); err != nil {
		t.Fatal(err)
	}
	// What a killed process leaves: edited straight in the closed installation's database.
	d, err := zdb.Open(context.Background(), DBPath(e2.s.cfg.DataDir))
	if err != nil {
		t.Fatal(err)
	}
	db := d.W
	if _, err := db.Exec(`DELETE FROM agent_messages WHERE session_id = ? AND role = 'tool' AND parts LIKE '%c2%'`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM agent_events WHERE session_id = ? AND turn = (SELECT turn FROM agent_sessions WHERE id = ?) AND part LIKE '%interrupted%'`, id, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE agent_sessions SET state = 'running', error = '' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	e3 := reopen(t, e2, m)
	_ = json.Unmarshal(e3.do(req{method: "GET", path: base, cookie: cookie}).Body.Bytes(), &got)
	if got.Session.State != "interrupted" || got.Session.Error != "agent.interrupted_restart" {
		t.Fatalf("after the crash: %+v", got.Session)
	}
	time.Sleep(300 * time.Millisecond)
	if n := m.calls(); n != 5 {
		t.Fatalf("the model was called %d times, want 5", n)
	}
	assertDraft(e3, "/about.html", "/index.html")
	body = e3.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Go on"}`}).Body.String()
	if !strings.Contains(body, `"delta":"Continued after the crash."`) || !strings.Contains(body, `"finishReason":"stop"`) {
		t.Fatalf("next message after the crash:\n%s", body)
	}
	// The open call c2 got an error result, so Anthropic and OpenAI accept the history.
	if found, isErr, out := toolResultFor(m.reqs[5], "c2"); !found || !isErr || !strings.Contains(out, "tool.not_run") {
		t.Fatalf("c2 in the history after the crash: %v %v %q", found, isErr, out)
	}
}
