package provider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// openCodeModelsJSON follows the fields of the OpenCode Zen catalog read on 2026-12-24; the Go
// catalog's field reference page could not be read, so this is not a recorded Go answer.
const openCodeModelsJSON = `{"object":"list","data":[
{"id":"claude-haiku-5-5","name":"Claude Haiku 5.5","type":"chat","capabilities":{"tools":true,"reasoning":{"supported":true}},
 "modalities":{"input":["text","image"],"output":["text"]},"limit":{"context":1000000,"output":128000},
 "cost":{"text":{"input":{"price":0.1,"cache":{"read":0.01,"write":0.125}},"output":{"price":0.5}}},"recommended_api":"messages"},
{"id":"gpt-6-luna","name":"GPT-6 Luna","type":"chat","capabilities":{"tools":{"supported":true}},"limit":{"context":400000,"output":64000},"recommended_api":"responses"},
{"id":"kimi-k3","name":"Kimi K3","type":"chat","capabilities":{"tools":true},"limit":{"context":256000},"recommended_api":"chat-completions"},
{"id":"gemini-4-argon","name":"Gemini 4 Argon","type":"chat","capabilities":{"tools":true},"recommended_api":"interactions"},
{"id":"jev-1.16","name":"Jev","type":"decision"},
{"id":"text-embedding-3-small","type":"embedding"}]}`

func openCodeVendor(t *testing.T, stream func(w http.ResponseWriter, r *http.Request)) (*fakeVendor, *OpenCode) {
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, openCodeModelsJSON)
		case "/v1/usage":
			_, _ = io.WriteString(w, `{"rolling":{"status":"ok","percent":12.5,"resetsAt":"2026-12-24T15:00:00Z"},
"weekly":{"status":"rate-limited","percent":100,"resetsAt":"2026-12-28T00:00:00Z"},"monthly":{"status":"ok","percent":40,"resetsAt":"2027-01-10T00:00:00Z"}}`)
		default:
			stream(w, r)
		}
	})
	return f, NewOpenCode("p3", testKey, srv.URL, nil, map[string]string{"kimi-k3": WireResponses, "gemini-4-argon": "bogus"})
}

func TestOpenCodeModelsPricesAndWires(t *testing.T) {
	_, o := openCodeVendor(t, nil)
	models, err := o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Model{}
	for _, m := range models {
		got[m.ID] = m
	}
	if len(models) != 4 {
		t.Fatalf("only chat models: %+v", models)
	}
	h := got["claude-haiku-5-5"]
	if h.Wire != WireMessages || !h.Images || !h.Tools || !h.Reasoning || h.Context != 1000000 || h.MaxOutput != 128000 {
		t.Fatalf("haiku: %+v", h)
	}
	if p := h.Price; p == nil || p.Source != PriceAPI || p.Input != 0.1 || p.CacheRead != 0.01 || p.CacheWrite != 0.125 || p.Output != 0.5 {
		t.Fatalf("price from the API: %+v", h.Price)
	}
	if got["gpt-6-luna"].Wire != WireResponses || !got["gpt-6-luna"].Tools || got["gpt-6-luna"].Price != nil {
		t.Fatalf("gpt: %+v", got["gpt-6-luna"])
	}
	if got["kimi-k3"].Wire != WireResponses {
		t.Fatal("the settings' wire overrides the list")
	}
	if got["gemini-4-argon"].Wire != WireChat {
		t.Fatal("an unknown format and a bogus override fall back to chat")
	}
}

// A price in a shape this code does not read (tiers as an object) leaves that model without a
// price instead of failing the whole list or showing 0; one broken entry is skipped.
func TestOpenCodeModelsToleratePriceShapes(t *testing.T) {
	const list = `{"data":[
{"id":"number","type":"chat","cost":{"text":{"input":{"price":1,"cache":{"read":0.1,"write":1.25}},"output":{"price":5}}}},
{"id":"tiers","type":"chat","cost":{"text":{"input":{"price":1,"cache":{"read":0.1,"write":{"5m":1.25,"1h":2}}},"output":{"price":5}}}},
{"id":"price-object","type":"chat","cost":{"text":{"input":{"price":1,"cache":{"read":0.1,"write":{"price":3.75}}},"output":{"price":5}}}},
{"id":"missing","type":"chat","cost":{"text":{"input":{"price":1,"cache":{"read":0.1}},"output":{"price":5}}}},
{"id":"cost-string","type":"chat","cost":"see pricing page"},
{"id":"broken","type":"chat","limit":{"context":"large"}}]}`
	_, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) { _, _ = io.WriteString(w, list) })
	models, err := NewOpenCode("p3", testKey, srv.URL, nil, nil).Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*Price{}
	for _, m := range models {
		got[m.ID] = m.Price
	}
	if _, ok := got["broken"]; ok || len(models) != 5 {
		t.Fatalf("the broken entry is skipped, the others listed: %+v", models)
	}
	if p := got["number"]; p == nil || p.Input != 1 || p.Output != 5 || p.CacheRead != 0.1 || p.CacheWrite != 1.25 || p.Source != PriceAPI {
		t.Fatalf("number: %+v", p)
	}
	if p := got["price-object"]; p == nil || p.CacheWrite != 3.75 {
		t.Fatalf("an object's price: %+v", p)
	}
	if p := got["missing"]; p == nil || p.CacheWrite != 0 || p.Input != 1 {
		t.Fatalf("missing cache write is not reported: %+v", p)
	}
	if got["tiers"] != nil || got["cost-string"] != nil {
		t.Fatalf("an unread price shape is no price, not 0: tiers %+v, string %+v", got["tiers"], got["cost-string"])
	}
}

func TestOpenCodeCheckAndQuotaReadTheUsageMeters(t *testing.T) {
	f, o := openCodeVendor(t, nil)
	if err := o.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	meters, err := o.Quota(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(meters) != 3 || meters[0].Name != "rolling" || meters[0].Percent != 12.5 || meters[1].Status != "rate-limited" ||
		!meters[2].ResetsAt.Equal(time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("meters: %+v", meters)
	}
	if f.reqs[0].URL.Path != "/v1/usage" || f.reqs[0].Header.Get("Authorization") != "Bearer "+testKey {
		t.Fatalf("check: %s %v", f.reqs[0].URL.Path, f.reqs[0].Header)
	}
}

func TestOpenCodeStreamsInEachWireWithTheSessionHeader(t *testing.T) {
	f, o := openCodeVendor(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/anthropic/v1/messages":
			sse(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
				`data: {"type":"content_block_stop","index":0}`,
				`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3,"cost":0}}`,
				`data: {"type":"message_stop"}`)
		case "/openai/v1/responses":
			sse(w, `data: {"type":"response.output_text.delta","delta":"hi"}`,
				`data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":10,"output_tokens":3,"cost":0.0012}}}`)
		case "/openai/v1/chat/completions":
			sse(w, `data: {"choices":[{"delta":{"content":"h"}}]}`,
				`data: {"choices":[{"delta":{"content":"i"},"finish_reason":"stop"}]}`,
				`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"cost":0}}`,
				`data: [DONE]`)
		default:
			w.WriteHeader(404)
		}
	})
	cases := []struct{ model, path, wire string }{
		{"claude-haiku-5-5", "/anthropic/v1/messages", WireMessages},
		{"kimi-k3", "/openai/v1/responses", WireResponses},
		{"gemini-4-argon", "/openai/v1/chat/completions", WireChat},
	}
	for _, c := range cases {
		var text strings.Builder
		res, err := o.Stream(context.Background(), Request{Model: c.model, SessionID: "sess-1", MaxTokens: 100, Effort: "high",
			Messages: []Message{{Role: RoleUser, Parts: []Part{{Type: PartText, Text: "hello"}}}}}, func(e Event) { text.WriteString(e.TextDelta) })
		if err != nil {
			t.Fatalf("%s: %v", c.model, err)
		}
		last := f.reqs[len(f.reqs)-1]
		if last.URL.Path != c.path || last.Header.Get("x-opencode-session") != "sess-1" || last.Header.Get("Authorization") != "Bearer "+testKey ||
			!strings.HasPrefix(last.Header.Get("User-Agent"), "ZeroStack/") {
			t.Fatalf("%s: %s %v", c.model, last.URL.Path, last.Header)
		}
		body := f.body(len(f.reqs) - 1)
		for _, k := range []string{"thinking", "output_config", "reasoning", "include"} {
			if _, ok := body[k]; ok {
				t.Fatalf("%s: %s sent before it is verified for Go", c.model, k)
			}
		}
		if text.String() != "hi" || res.Message.Wire != c.wire || res.StopReason != StopEnd || res.Usage.Output != 3 {
			t.Fatalf("%s: %q %+v", c.model, text.String(), res)
		}
		if res.Usage.Cost == nil || res.Usage.CostSource != PriceAPI {
			t.Fatalf("%s: the cost Go reports is used as reported: %+v", c.model, res.Usage)
		}
	}
	if _, err := o.Stream(context.Background(), Request{Model: "kimi-k3"}, func(Event) {}); err == nil {
		t.Fatal("a call without a session id must be refused before it is sent")
	}
}

func TestOpenCodeErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   string
	}{
		{401, `{"type":"error","error":{"type":"AuthError","message":"bad key"}}`, CodeKeyRefused},
		{403, `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}`, CodeKeyRefused},
		{429, `{"error":{"message":"limit","type":"requests","code":"rate_limit_exceeded"}}`, CodeRateLimited},
		{404, `{"type":"error","error":{"type":"not_found_error","message":"model"}}`, CodeModelNotFound},
	}
	for _, c := range cases {
		_, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		o := NewOpenCode("p3", testKey, srv.URL, nil, nil)
		o.t.sleep = func(context.Context, time.Duration) error { return nil }
		if err := o.Check(context.Background()); CodeOf(err) != c.code {
			t.Fatalf("%d: %q (%v), want %q", c.status, CodeOf(err), err, c.code)
		}
	}
}

func TestChatToolCallsAcrossChunks(t *testing.T) {
	f, o := openCodeVendor(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"choices":[{"delta":{"reasoning_content":"think"}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read","arguments":""}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a\"}"}}]}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":60}}}`,
			`data: [DONE]`)
	})
	req := testRequest()
	req.Model = "gemini-4-argon"
	var reasoning strings.Builder
	var start, call *ToolCall
	res, err := o.Stream(context.Background(), req, func(e Event) {
		reasoning.WriteString(e.ReasoningDelta)
		if e.ToolStart != nil {
			start = e.ToolStart
		}
		if e.ToolCall != nil {
			call = e.ToolCall
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if reasoning.String() != "think" || start.ID != "c1" || call.Name != "read" || string(call.Input) != `{"path":"a"}` {
		t.Fatalf("events: %q %+v %+v", reasoning.String(), start, call)
	}
	if res.StopReason != StopToolUse || res.Usage.Input != 40 || res.Usage.CacheRead != 60 || len(res.Message.Raw) != 1 {
		t.Fatalf("result: %+v", res)
	}
	msgs := f.body(len(f.reqs) - 1)["messages"].([]any)
	var roles []string
	for _, m := range msgs {
		roles = append(roles, m.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool,user" {
		t.Fatalf("roles: %v", roles)
	}
	// The raw assistant message goes back as it is.
	req.Messages = append(req.Messages, res.Message)
	if _, err := o.Stream(context.Background(), req, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	msgs = f.body(len(f.reqs) - 1)["messages"].([]any)
	tc := msgs[len(msgs)-1].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	if tc["id"] != "c1" || tc["function"].(map[string]any)["arguments"] != `{"path":"a"}` {
		t.Fatalf("raw: %v", tc)
	}
}
