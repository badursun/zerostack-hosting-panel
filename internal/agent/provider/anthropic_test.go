package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "sk-test-key-0123456789"

// fakeVendor answers with canned responses and records every request.
type fakeVendor struct {
	t       *testing.T
	mu      sync.Mutex
	reqs    []*http.Request
	bodies  [][]byte
	handler func(w http.ResponseWriter, r *http.Request, n int)
}

func newFakeVendor(t *testing.T, h func(w http.ResponseWriter, r *http.Request, n int)) (*fakeVendor, *httptest.Server) {
	f := &fakeVendor{t: t, handler: h}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		n := len(f.reqs)
		f.reqs = append(f.reqs, r)
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()
		f.handler(w, r, n)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeVendor) body(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(f.bodies[i], &m); err != nil {
		f.t.Fatalf("request %d body: %v", i, err)
	}
	return m
}

func sse(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		_, _ = io.WriteString(w, e+"\n\n")
	}
}

const anthropicModelsPage1 = `{"data":[{"id":"claude-opus-5-6","display_name":"Claude Opus 5.6","max_input_tokens":1000000,"max_tokens":128000,
"capabilities":{"image_input":{"supported":true},"thinking":{"supported":true,"types":{"adaptive":{"supported":true}}},"effort":{"supported":true}}}],
"has_more":true,"last_id":"claude-opus-5-6"}`

const anthropicModelsPage2 = `{"data":[{"id":"claude-haiku-4-5","display_name":"Claude Haiku 4.5","max_input_tokens":200000,"max_tokens":64000,
"capabilities":{"image_input":{"supported":true},"thinking":{"supported":true,"types":{"adaptive":{"supported":false}}},"effort":{"supported":false}}},
{"id":"claude-new-model","display_name":"New"}],"has_more":false,"last_id":"claude-new-model"}`

func anthropicModels(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v1/models" {
		return false
	}
	if r.URL.Query().Get("after_id") == "" {
		_, _ = io.WriteString(w, anthropicModelsPage1)
	} else {
		_, _ = io.WriteString(w, anthropicModelsPage2)
	}
	return true
}

func TestAnthropicModelsReadsEveryPageAndCapabilities(t *testing.T) {
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) { anthropicModels(w, r) })
	a := NewAnthropic("p1", testKey, srv.URL, nil)
	models, err := a.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("models: %+v", models)
	}
	opus := models[0]
	if opus.ID != "claude-opus-5-6" || opus.Context != 1000000 || opus.MaxOutput != 128000 || !opus.Images || !opus.Reasoning || !opus.Tools || opus.Wire != WireMessages {
		t.Fatalf("opus: %+v", opus)
	}
	if opus.Price == nil || opus.Price.Source != PriceTable || opus.Price.Date != anthropicPriceDate || opus.Price.Input != 4 {
		t.Fatalf("opus price: %+v", opus.Price)
	}
	if models[2].Price != nil || models[2].Context != 0 {
		t.Fatalf("a model without a table price or limits must say unknown: %+v", models[2])
	}
	if got := f.reqs[1].URL.Query().Get("after_id"); got != "claude-opus-5-6" {
		t.Fatalf("second page after_id = %q", got)
	}
	for _, r := range f.reqs {
		if r.Header.Get("x-api-key") != testKey || r.Header.Get("anthropic-version") != anthropicVersion ||
			!strings.HasPrefix(r.Header.Get("User-Agent"), "ZeroStack/") {
			t.Fatalf("headers: %v", r.Header)
		}
	}
}

var anthropicStream = []string{
	`event: message_start
data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":12,"cache_creation_input_tokens":2000,"cache_read_input_tokens":30000,"output_tokens":1}}}`,
	`: keep-alive comment`,
	`event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Look at the page."}}`,
	`event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-abc"}}`,
	`event: content_block_stop
data: {"type":"content_block_stop","index":0}`,
	`event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"I will read "}}`,
	`event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"the file."}}`,
	`event: content_block_stop
data: {"type":"content_block_stop","index":1}`,
	`event: content_block_start
data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"read","input":{}}}`,
	`event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
	`event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"index.html\"}"}}`,
	`event: content_block_stop
data: {"type":"content_block_stop","index":2}`,
	`event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":80,"output_tokens_details":{"thinking_tokens":30}}}`,
	`event: message_stop
data: {"type":"message_stop"}`,
}

func testRequest() Request {
	return Request{
		Model:     "claude-opus-5-6",
		System:    "You edit one site.",
		Tools:     []Tool{{Name: "read", Description: "Read a file", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)}, {Name: "write", Description: "Write a file"}},
		MaxTokens: 16000,
		Effort:    "medium",
		SessionID: "s1",
		Messages: []Message{
			{Role: RoleUser, Parts: []Part{{Type: PartText, Text: "Fix the title"}, {Type: PartImage, Image: &Image{MediaType: "image/png", Data: []byte{1, 2, 3}}}}},
			{Role: RoleAssistant, Wire: WireMessages, Raw: []json.RawMessage{json.RawMessage(`{"type":"thinking","thinking":"t","signature":"s0"}`),
				json.RawMessage(`{"type":"tool_use","id":"toolu_0","name":"read","input":{"path":"a.html"}}`)}},
			{Role: RoleTool, Parts: []Part{{Type: PartToolResult, ToolResult: &ToolResult{CallID: "toolu_0", Output: "<h1>Old</h1>"}}}},
			{Role: RoleUser, Parts: []Part{{Type: PartText, Text: "and the footer"}}},
		},
	}
}

func TestAnthropicStreamEventsResultAndRequest(t *testing.T) {
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if anthropicModels(w, r) {
			return
		}
		sse(w, anthropicStream...)
	})
	a := NewAnthropic("p1", testKey, srv.URL, nil)
	var events []Event
	res, err := a.Stream(context.Background(), testRequest(), func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	// Events, in order.
	var text, reasoning, input strings.Builder
	var start, call *ToolCall
	for _, e := range events {
		text.WriteString(e.TextDelta)
		reasoning.WriteString(e.ReasoningDelta)
		input.WriteString(e.ToolInputDelta)
		if e.ToolStart != nil {
			start = e.ToolStart
		}
		if e.ToolCall != nil {
			call = e.ToolCall
		}
	}
	if text.String() != "I will read the file." || reasoning.String() != "Look at the page." || input.String() != `{"path":"index.html"}` {
		t.Fatalf("deltas: %q %q %q", text.String(), reasoning.String(), input.String())
	}
	if start == nil || start.ID != "toolu_1" || call == nil || call.Name != "read" || string(call.Input) != `{"path":"index.html"}` {
		t.Fatalf("tool events: %+v %+v", start, call)
	}
	// Result: stop reason, raw blocks with the thinking signature, parts, usage and the dated estimate.
	if res.StopReason != StopToolUse || res.Message.Wire != WireMessages || len(res.Message.Raw) != 3 {
		t.Fatalf("result: %+v", res)
	}
	var thinking map[string]any
	_ = json.Unmarshal(res.Message.Raw[0], &thinking)
	if thinking["signature"] != "sig-abc" || thinking["thinking"] != "Look at the page." {
		t.Fatalf("thinking block not kept for the next call: %s", res.Message.Raw[0])
	}
	if len(res.Message.Parts) != 2 || res.Message.Parts[1].ToolCall.ID != "toolu_1" {
		t.Fatalf("parts: %+v", res.Message.Parts)
	}
	u := res.Usage
	if u.Input != 12 || u.Output != 80 || u.CacheRead != 30000 || u.CacheWrite != 2000 || u.Reasoning != 30 {
		t.Fatalf("usage: %+v", u)
	}
	want := (12*4 + 80*20 + 30000*0.20 + 2000*5) / 1e6
	if u.Cost == nil || *u.Cost != want || u.CostSource != PriceTable || u.CostDate != anthropicPriceDate {
		t.Fatalf("cost: %v %s %s, want %v", u.Cost, u.CostSource, u.CostDate, want)
	}

	// The request: models read once for the capabilities, then the call.
	if len(f.reqs) != 3 || f.reqs[2].URL.Path != "/v1/messages" || f.reqs[2].Header.Get("x-api-key") != testKey {
		t.Fatalf("requests: %d", len(f.reqs))
	}
	body := f.body(2)
	if body["stream"] != true || body["model"] != "claude-opus-5-6" {
		t.Fatalf("body: %v", body)
	}
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("thinking: %v", body["thinking"])
	}
	if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "medium" {
		t.Fatalf("effort: %v", body["output_config"])
	}
	if _, ok := body["temperature"]; ok {
		t.Fatal("temperature is rejected by the API version")
	}
	system := body["system"].([]any)[0].(map[string]any)
	tools := body["tools"].([]any)
	if system["cache_control"] == nil || tools[1].(map[string]any)["cache_control"] == nil || tools[0].(map[string]any)["cache_control"] != nil {
		t.Fatalf("cache breakpoints on tools/system: %v %v", system, tools)
	}
	if tools[1].(map[string]any)["input_schema"] == nil {
		t.Fatal("a tool without a schema gets an empty object schema")
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages must alternate (tool result and next text joined): %v", msgs)
	}
	asst := msgs[1].(map[string]any)["content"].([]any)
	if asst[0].(map[string]any)["signature"] != "s0" {
		t.Fatalf("raw assistant blocks must be sent back as they were: %v", asst)
	}
	last := msgs[2].(map[string]any)
	content := last["content"].([]any)
	if last["role"] != "user" || len(content) != 2 || content[0].(map[string]any)["type"] != "tool_result" ||
		content[1].(map[string]any)["cache_control"] == nil {
		t.Fatalf("last message: %v", last)
	}
	img := msgs[0].(map[string]any)["content"].([]any)[1].(map[string]any)
	if img["type"] != "image" || img["source"].(map[string]any)["data"] != "AQID" {
		t.Fatalf("image: %v", img)
	}
}

func TestAnthropicSendsNoThinkingOrEffortWhereTheModelTakesNone(t *testing.T) {
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if anthropicModels(w, r) {
			return
		}
		sse(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":1}}}`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`data: {"type":"message_stop"}`)
	})
	a := NewAnthropic("p1", testKey, srv.URL, nil)
	for _, model := range []string{"claude-haiku-4-5", "claude-new-model"} {
		req := testRequest()
		req.Model = model
		res, err := a.Stream(context.Background(), req, func(Event) {})
		if err != nil {
			t.Fatal(err)
		}
		body := f.body(len(f.reqs) - 1)
		if _, ok := body["thinking"]; ok {
			t.Fatalf("%s: thinking sent", model)
		}
		if _, ok := body["output_config"]; ok {
			t.Fatalf("%s: effort sent", model)
		}
		if res.StopReason != StopEnd {
			t.Fatalf("stop: %s", res.StopReason)
		}
	}
	if res, _ := a.Stream(context.Background(), Request{Model: "claude-new-model", MaxTokens: 1}, func(Event) {}); res.Usage.Cost != nil {
		t.Fatal("a model without a price has no cost")
	}
}

func TestAnthropicErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header map[string]string
		body   string
		code   string
		calls  int
	}{
		{"bad key", 401, nil, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key ` + testKey + `"}}`, CodeKeyRefused, 1},
		{"no credit", 400, nil, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Claude API."}}`, CodeNoCredit, 1},
		{"rate limited, retried", 429, map[string]string{"retry-after": "1"}, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, CodeRateLimited, 3},
		{"overloaded, retried", 529, nil, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, CodeOverloaded, 3},
		{"wait too long", 429, map[string]string{"retry-after": "120"}, `{}`, CodeRateLimited, 1},
		{"model", 404, nil, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-x"}}`, CodeModelNotFound, 1},
		{"too long", 400, nil, `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 2000000 tokens > 1000000 maximum"}}`, CodeContextTooLong, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				if anthropicModels(w, r) {
					return
				}
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			a := NewAnthropic("p1", testKey, srv.URL, nil)
			var waited []time.Duration
			a.t.sleep = func(_ context.Context, d time.Duration) error { waited = append(waited, d); return nil }
			_, err := a.Stream(context.Background(), testRequest(), func(Event) {})
			if CodeOf(err) != c.code {
				t.Fatalf("code = %q (%v), want %q", CodeOf(err), err, c.code)
			}
			if calls := len(f.reqs) - 2; calls != c.calls {
				t.Fatalf("calls = %d, want %d", calls, c.calls)
			}
			if c.header["retry-after"] == "1" && (len(waited) != 2 || waited[0] != time.Second) {
				t.Fatalf("waits: %v", waited)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Fatalf("the key is in the error text: %v", err)
			}
		})
	}
}

func TestAnthropicStreamFailures(t *testing.T) {
	cases := map[string]struct {
		events []string
		code   string
	}{
		"error event": {[]string{`data: {"type":"message_start","message":{"usage":{}}}`,
			`event: error
data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}, CodeOverloaded},
		"cut off": {[]string{`data: {"type":"message_start","message":{"usage":{}}}`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`}, CodeNetwork},
		"bad tool input": {[]string{`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"[1,2]"}}`,
			`data: {"type":"content_block_stop","index":0}`}, CodeFailed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				if anthropicModels(w, r) {
					return
				}
				sse(w, c.events...)
			})
			a := NewAnthropic("p1", testKey, srv.URL, nil)
			if _, err := a.Stream(context.Background(), testRequest(), func(Event) {}); CodeOf(err) != c.code {
				t.Fatalf("code = %q (%v), want %q", CodeOf(err), err, c.code)
			}
		})
	}
}

func TestAnthropicCheckAndQuota(t *testing.T) {
	_, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(401)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	})
	a := NewAnthropic("p1", "wrong", srv.URL, nil)
	if err := a.Check(context.Background()); CodeOf(err) != CodeKeyRefused {
		t.Fatalf("check: %v", err)
	}
	if _, err := a.Quota(context.Background()); err != ErrNotProvided {
		t.Fatalf("quota: %v", err)
	}
	if a.Kind() != KindAnthropic || a.ID() != "p1" {
		t.Fatal("id/kind")
	}
}

func TestEstimateLeavesLongHaikuCallsUnknownAndTakesTheUsersPrice(t *testing.T) {
	u := Usage{Input: 90_000, CacheRead: 20_000}
	Estimate(&u, "claude-haiku-5-5", TablePrice("claude-haiku-5-5"))
	if u.Cost != nil {
		t.Fatal("above 100k input the table price does not hold")
	}
	user := &Price{Input: 1, Output: 2, Source: PriceUser, Date: "2026-12-24"}
	Estimate(&u, "claude-haiku-5-5", user)
	if u.Cost == nil || *u.Cost != 0.09 || u.CostSource != PriceUser || u.CostDate != "2026-12-24" {
		t.Fatalf("user price: %+v", u)
	}
	reported := 0.5
	v := Usage{Input: 10, Cost: &reported, CostSource: PriceAPI}
	Estimate(&v, "claude-opus-5-6", TablePrice("claude-opus-5-6"))
	if *v.Cost != 0.5 || v.CostSource != PriceAPI {
		t.Fatal("a reported cost is never replaced by an estimate")
	}
}

func TestReadSSE(t *testing.T) {
	in := "event: a\ndata: one\ndata: two\n\n: comment\n\ndata: three\n\ndata:four"
	var got []sseEvent
	if err := readSSE(strings.NewReader(in), func(e sseEvent) bool { got = append(got, e); return true }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Event != "a" || string(got[0].Data) != "one\ntwo" || string(got[1].Data) != "three" || string(got[2].Data) != "four" {
		t.Fatalf("%+v", got)
	}
}

func TestAnthropicReturnsTheUsageSoFarWhenTheStreamBreaks(t *testing.T) {
	release := make(chan struct{})
	_, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if anthropicModels(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1000,\"cache_read_input_tokens\":5000,\"output_tokens\":1}}}\n\n"+
			"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		w.(http.Flusher).Flush()
		if r.URL.Query().Get("x") == "" {
			<-release // held open until the client gives up
		}
	})
	a := NewAnthropic("p1", testKey, srv.URL, nil)
	if _, err := a.Models(context.Background()); err != nil { // capabilities first, so the timeout is the stream's
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	res, err := a.Stream(ctx, Request{Model: "claude-opus-5-6", MaxTokens: 10}, func(Event) {})
	close(release)
	if CodeOf(err) != CodeCanceled {
		t.Fatalf("code: %v", err)
	}
	if res.Usage.Input != 1000 || res.Usage.CacheRead != 5000 || res.Usage.Cost == nil || res.Usage.CostSource != PriceTable {
		t.Fatalf("usage so far: %+v", res.Usage)
	}
}
