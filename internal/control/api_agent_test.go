package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/agent/session"
	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
)

// Without a configured provider a turn still runs to its end: the stream reports the reason and
// the session is ready for the next message.
func TestAgentSessionRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Agent site", "agent.example.com")

	if rec := e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin, body: `{"site_id":"nope"}`}); rec.Code != 404 {
		t.Fatalf("unknown site: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"site_id":"` + site + `","provider_id":"p1","model":"m1"}`})
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	id := decodeBody(t, rec)["id"].(string)
	base := "/api/agent/sessions/" + id

	if rec := e.do(req{method: "GET", path: base + "/stream", cookie: cookie}); rec.Code != 204 {
		t.Fatalf("stream with nothing running: %d", rec.Code)
	}
	rec = e.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Change the title"}`})
	body := rec.Body.String()
	if rec.Code != 200 || rec.Header().Get("x-vercel-ai-ui-message-stream") != "v1" ||
		!strings.Contains(body, `"type":"start"`) || !strings.Contains(body, `"errorText":"agent.provider_not_found"`) ||
		!strings.Contains(body, `"finishReason":"error"`) || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("message: %d %v\n%s", rec.Code, rec.Header(), body)
	}
	if rec := e.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"  "}`}); rec.Code != 422 {
		t.Fatalf("empty message: %d", rec.Code)
	}

	var got struct {
		Session struct {
			Title, State, Error string
			Turn                int
		}
		Messages []struct {
			Role  string
			Parts []map[string]any
		}
	}
	rec = e.do(req{method: "GET", path: base, cookie: cookie})
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Session.Title != "Change the title" || got.Session.State != "idle" ||
		got.Session.Error != "agent.provider_not_found" || got.Session.Turn != 1 || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("get: %v %s", err, rec.Body.String())
	}
	// Resume after a given event id replays from there.
	rec = e.do(req{method: "GET", path: base + "/stream", cookie: cookie, headers: map[string]string{"Last-Event-ID": "0"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "id: 1\n") || !strings.HasSuffix(rec.Body.String(), "data: [DONE]\n\n") {
		t.Fatalf("replay: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: base + "/stream?after=x", cookie: cookie}); rec.Code != 400 {
		t.Fatalf("bad after: %d", rec.Code)
	}
	if rec := e.do(req{method: "POST", path: base + "/stop", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 204 {
		t.Fatalf("stop: %d", rec.Code)
	}
	rec = e.do(req{method: "GET", path: "/api/agent/sessions", cookie: cookie})
	if !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("list: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: base, cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := e.do(req{method: "GET", path: base, cookie: cookie}); rec.Code != 404 {
		t.Fatalf("after delete: %d", rec.Code)
	}
	// Signed out: nothing.
	if rec := e.do(req{method: "GET", path: "/api/agent/sessions"}); rec.Code != 401 {
		t.Fatalf("signed out: %d", rec.Code)
	}
}

// fakeProvider answers each model call with the next scripted step.
type fakeProvider struct {
	steps []func(req provider.Request) provider.Result
	reqs  []provider.Request
}

func (f *fakeProvider) ID() string                                       { return "fake" }
func (f *fakeProvider) Kind() string                                     { return "fake" }
func (f *fakeProvider) Models(context.Context) ([]provider.Model, error) { return nil, nil }
func (f *fakeProvider) Check(context.Context) error                      { return nil }
func (f *fakeProvider) Quota(context.Context) ([]provider.Meter, error) {
	return nil, errors.New("not provided")
}

func (f *fakeProvider) Stream(_ context.Context, req provider.Request, emit func(provider.Event)) (provider.Result, error) {
	f.reqs = append(f.reqs, req)
	res := f.steps[min(len(f.reqs), len(f.steps))-1](req)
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

// A turn with a real tool: the agent writes into its own draft; the live site stays as it was.
func TestAgentTurnWritesItsDraft(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Agent draft", "agent-draft.example.com")
	fake := &fakeProvider{steps: []func(provider.Request) provider.Result{
		func(provider.Request) provider.Result {
			call := &provider.ToolCall{ID: "c1", Name: "write_file", Input: json.RawMessage(`{"path":"/index.html","content":"<h1>Hello</h1>"}`)}
			return provider.Result{StopReason: "tool_use", Message: provider.Message{Role: "assistant", Parts: []provider.Part{{Type: provider.PartToolCall, ToolCall: call}}},
				Usage: provider.Usage{Input: 120, Output: 30}}
		},
		func(provider.Request) provider.Result {
			return provider.Result{StopReason: "end", Message: provider.Message{Role: "assistant", Parts: []provider.Part{{Type: provider.PartText, Text: "The title is Hello now."}}}}
		},
	}}
	e.s.agentProviders = func(_ context.Context, id string) (provider.Provider, error) {
		if id != "p1" {
			return nil, errors.New("unknown")
		}
		return fake, nil
	}
	rec := e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin, body: `{"site_id":"` + site + `","provider_id":"p1","model":"m1"}`})
	id := decodeBody(t, rec)["id"].(string)
	rec = e.do(req{method: "POST", path: "/api/agent/sessions/" + id + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Make the title Hello"}`})
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"tool-output-available"`) || !strings.Contains(body, `{"data":{"changed":["/index.html"]},"type":"data-zs-files"}`) ||
		!strings.Contains(body, `"delta":"The title is Hello now."`) || !strings.Contains(body, `"finishReason":"stop"`) {
		t.Fatalf("stream:\n%s", body)
	}
	// The model saw the tools and, on the second call, its own tool result.
	if len(fake.reqs) != 2 || len(fake.reqs[0].Tools) == 0 || fake.reqs[0].SessionID != id || fake.reqs[0].MaxTokens != agentMaxTokens {
		t.Fatalf("requests: %+v", fake.reqs)
	}
	last := fake.reqs[1].Messages[len(fake.reqs[1].Messages)-1]
	if last.Role != "tool" || last.Parts[0].ToolResult == nil || last.Parts[0].ToolResult.Name != "write_file" || last.Parts[0].ToolResult.IsError {
		t.Fatalf("tool result sent back: %+v", last)
	}
	sess := decodeBody(t, e.do(req{method: "GET", path: "/api/agent/sessions/" + id, cookie: cookie}))["session"].(map[string]any)
	if sess["draft_id"] == "" {
		t.Fatalf("no draft: %v", sess)
	}
	live := e.do(req{method: "GET", path: "/api/sites/" + site + "/files/text?path=/index.html", cookie: cookie})
	if strings.Contains(live.Body.String(), "Hello") {
		t.Fatalf("the live site changed: %s", live.Body.String())
	}
	// A tool the layer refuses comes back to the model as an error, not a crash.
	out := opsTools{e.s.ops}.Run(context.Background(), session.Scope{SessionID: id, SiteID: site, DraftID: sess["draft_id"].(string)},
		session.ToolCall{ID: "x", Name: "read_file", Input: json.RawMessage(`{"path":"../../etc/passwd"}`)})
	if !out.IsError || !strings.Contains(out.Output, `"error"`) {
		t.Fatalf("refused tool: %+v", out)
	}
	// The list says a draft waits with changes; the session carries its newest event id; the
	// model can be changed for the next turn.
	if list := e.do(req{method: "GET", path: "/api/agent/sessions", cookie: cookie}).Body.String(); !strings.Contains(list, `"draft_changes":1`) {
		t.Fatalf("list: %s", list)
	}
	if got := decodeBody(t, e.do(req{method: "GET", path: "/api/agent/sessions/" + id, cookie: cookie})); got["last_event_id"].(float64) <= 0 {
		t.Fatalf("last_event_id: %v", got["last_event_id"])
	}
	if rec := e.do(req{method: "PUT", path: "/api/agent/sessions/" + id + "/model", cookie: cookie, csrf: csrf, origin: origin, body: `{"provider_id":"p1","model":"m2"}`}); rec.Code != 200 || decodeBody(t, rec)["model"] != "m2" {
		t.Fatalf("change model: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "PUT", path: "/api/agent/sessions/" + id + "/model", cookie: cookie, csrf: csrf, origin: origin, body: `{"provider_id":"p1"}`}); rec.Code != 422 {
		t.Fatalf("model missing: %d", rec.Code)
	}

	// The chat's draft bar: the change list and a read-only view of the changed file.
	base := "/api/agent/sessions/" + id
	var draft struct {
		Draft   struct{ ID, State string }
		Changes []struct{ Path, Kind string }
	}
	if err := json.Unmarshal(e.do(req{method: "GET", path: base + "/draft", cookie: cookie}).Body.Bytes(), &draft); err != nil ||
		draft.Draft.State != "open" || len(draft.Changes) != 1 || draft.Changes[0].Path != "/index.html" || draft.Changes[0].Kind != "changed" {
		t.Fatalf("draft: %v %+v", err, draft)
	}
	if rec := e.do(req{method: "GET", path: base + "/draft/file?path=/index.html", cookie: cookie}); !strings.Contains(rec.Body.String(), `\u003ch1\u003eHello`) {
		t.Fatalf("draft file: %d %s", rec.Code, rec.Body.String())
	}
	// Files given with a message stay private to the session.
	var up bytes.Buffer
	mw := multipart.NewWriter(&up)
	fw, _ := mw.CreateFormFile("files", "notes.txt")
	fw.Write([]byte("opening hours: 9-17\n"))
	mw.Close()
	hr := httptest.NewRequest("POST", base+"/uploads", &up)
	hr.Host, hr.RemoteAddr = panelHost, "192.0.2.1:1"
	hr.Header.Set("Content-Type", mw.FormDataContentType())
	hr.Header.Set("Origin", origin)
	hr.Header.Set("X-CSRF-Token", csrf)
	hr.AddCookie(cookie)
	urec := httptest.NewRecorder()
	e.h.ServeHTTP(urec, hr)
	if urec.Code != 200 || !strings.Contains(urec.Body.String(), "notes.txt") {
		t.Fatalf("upload: %d %s", urec.Code, urec.Body.String())
	}
	// Live changed meanwhile: publishing refuses and nothing is overwritten.
	if _, err := e.s.ops.Write(context.Background(), adminPrincipal, siteops.Target{SiteID: site}, "/other.html", []byte("<p>other</p>")); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(req{method: "POST", path: base + "/draft/publish", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 409 || !strings.Contains(rec.Body.String(), "draft.live_changed") {
		t.Fatalf("publish over a changed site: %d %s", rec.Code, rec.Body.String())
	}
	// "Update from live" moves the draft onto the new release; both changes then publish.
	if rec := e.do(req{method: "POST", path: base + "/draft/update", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"conflicts":[]`) {
		t.Fatalf("update from live: %d %s", rec.Code, rec.Body.String())
	}
	// The session tells the chat, and the agent at its next turn, that the draft moved.
	if got := e.do(req{method: "GET", path: base, cookie: cookie}).Body.String(); !strings.Contains(got, `"type":"data-zs-note"`) || !strings.Contains(got, `"kind":"draft_updated"`) {
		t.Fatalf("no note in the session: %s", got)
	}
	if rec := e.do(req{method: "POST", path: base + "/draft/publish", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 200 {
		t.Fatalf("publish after the update: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + site + "/files/text?path=/other.html", cookie: cookie}); rec.Code != 200 {
		t.Fatalf("live's own change lost: %d", rec.Code)
	}
	if rec := e.do(req{method: "POST", path: base + "/draft/discard", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 204 {
		t.Fatalf("discard: %d %s", rec.Code, rec.Body.String())
	}
	// The next turn starts a new draft from the live site, and that one publishes.
	fake.reqs = nil
	e.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Again"}`})
	// The note and the owner's message reach the model as one user message.
	first := fake.reqs[0].Messages
	var said []string
	for _, p := range first[len(first)-1].Parts {
		said = append(said, p.Text)
	}
	if first[len(first)-1].Role != "user" || !strings.Contains(strings.Join(said, "|"), "[Note from the panel, not from the owner: The owner updated the draft from the live site") ||
		!strings.Contains(strings.Join(said, "|"), "Again") {
		t.Fatalf("the next turn's last message: %+v", first[len(first)-1])
	}
	rec = e.do(req{method: "POST", path: base + "/draft/publish", cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body.String())
	}
	live = e.do(req{method: "GET", path: "/api/sites/" + site + "/files/text?path=/index.html", cookie: cookie})
	if !strings.Contains(live.Body.String(), "Hello") {
		t.Fatalf("published file: %s", live.Body.String())
	}
	sess = decodeBody(t, e.do(req{method: "GET", path: base, cookie: cookie}))["session"].(map[string]any)

	// Deleting the session takes its draft with it.
	if rec := e.do(req{method: "DELETE", path: "/api/agent/sessions/" + id, cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if d, err := e.s.ops.GetDraft(context.Background(), agentPrincipal(id, site), sess["draft_id"].(string)); err == nil && d.State == "open" {
		t.Fatal("the draft is still open")
	}
}
