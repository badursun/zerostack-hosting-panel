package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const openAIModels = `{"object":"list","data":[{"id":"gpt-6-luna","object":"model","created":1,"owned_by":"openai"},
{"id":"gpt-4o-mini-audio-preview","object":"model"},{"id":"text-embedding-3-small","object":"model"},
{"id":"gpt-image-2","object":"model"},{"id":"o4-mini","object":"model"},{"id":"gpt-4.1","object":"model"},
{"id":"tts-1","object":"model"},{"id":"gpt-realtime","object":"model"},{"id":"gpt-oss-120b","object":"model"},
{"id":"gpt-live-1.2","object":"model"},{"id":"gpt-5.6-luna","object":"model"},{"id":"gpt-10-nova","object":"model"},
{"id":"gpt-5.4-mini","object":"model"},{"id":"gpt-5.4-mini-2026-03-17","object":"model"},{"id":"gpt-5.4","object":"model"},
{"id":"gpt-5.4-healthcare","object":"model"},{"id":"gpt-5.2-2026-01-10","object":"model"}]}`

func TestOpenAIModelsKeepsChatModelsWithUnknownLimits(t *testing.T) {
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) { _, _ = io.WriteString(w, openAIModels) })
	o := NewOpenAI("p2", testKey, srv.URL, nil)
	models, err := o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	byID := map[string]Model{}
	for _, m := range models {
		ids = append(ids, m.ID)
		byID[m.ID] = m
		if m.Context != 0 || m.MaxOutput != 0 || m.Wire != WireResponses || !m.Tools {
			t.Fatalf("%s: limits are unknown for OpenAI: %+v", m.ID, m)
		}
	}
	// Newest family and version first, the plain model before its variants; a dated snapshot only
	// when its alias is not listed.
	want := "gpt-10-nova,gpt-6-luna,gpt-5.6-luna,gpt-5.4,gpt-5.4-healthcare,gpt-5.4-mini,gpt-5.2-2026-01-10,gpt-4.1,o4-mini"
	if strings.Join(ids, ",") != want {
		t.Fatalf("models:\n%v\nwant\n%v", strings.Join(ids, ","), want)
	}
	if !byID["gpt-6-luna"].Reasoning || byID["gpt-4.1"].Reasoning || !byID["gpt-10-nova"].Reasoning || !byID["o4-mini"].Reasoning {
		t.Fatalf("reasoning: %+v", models)
	}
	// Prices from the dated table; a snapshot has its alias's price; an unknown model none.
	if p := byID["gpt-6-luna"].Price; p == nil || p.Source != PriceTable || p.Date != openAIPriceDate || p.Input != 0.10 {
		t.Fatalf("gpt-6-luna price: %+v", p)
	}
	if p := byID["gpt-5.2-2026-01-10"].Price; p == nil || p.Input != 1.75 {
		t.Fatalf("snapshot price: %+v", p)
	}
	if byID["gpt-10-nova"].Price != nil || byID["gpt-5.4-healthcare"].Price != nil {
		t.Fatal("models not on the price page have no price")
	}
	if f.reqs[0].Header.Get("Authorization") != "Bearer "+testKey || !strings.HasPrefix(f.reqs[0].Header.Get("User-Agent"), "ZeroStack/") {
		t.Fatalf("headers: %v", f.reqs[0].Header)
	}
}

var openAIStream = []string{
	`event: response.created
data: {"type":"response.created","sequence_number":0,"response":{"status":"in_progress"}}`,
	`event: response.output_item.added
data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
	`event: response.reasoning_summary_text.delta
data: {"type":"response.reasoning_summary_text.delta","item_id":"rs_1","delta":"Check the page."}`,
	`event: response.output_item.done
data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"enc","summary":[{"type":"summary_text","text":"Check the page."}]}}`,
	`event: response.output_item.added
data: {"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
	`event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"Reading "}`,
	`event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"msg_1","delta":"it."}`,
	`event: response.output_item.done
data: {"type":"response.output_item.done","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Reading it."}]}}`,
	`event: response.output_item.added
data: {"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read","arguments":""}}`,
	`event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":2,"delta":"{\"path\":\"a.html\"}"}`,
	`event: response.output_item.done
data: {"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read","arguments":"{\"path\":\"a.html\"}"}}`,
	`event: response.completed
data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning","id":"rs_1","encrypted_content":"enc","summary":[{"type":"summary_text","text":"Check the page."}]},{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Reading it."}]},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read","arguments":"{\"path\":\"a.html\"}"}],"usage":{"input_tokens":5000,"input_tokens_details":{"cached_tokens":4096},"output_tokens":120,"output_tokens_details":{"reasoning_tokens":64},"total_tokens":5120}}}`,
}

func TestOpenAIStream(t *testing.T) {
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("x-ratelimit-remaining-requests", "499")
		w.Header().Set("x-ratelimit-remaining-tokens", "29000")
		sse(w, openAIStream...)
	})
	o := NewOpenAI("p2", testKey, srv.URL, nil)
	req := testRequest()
	req.Model = "gpt-6-luna"
	req.Messages[1] = Message{Role: RoleAssistant, Parts: []Part{{Type: PartText, Text: "Let me look."},
		{Type: PartToolCall, ToolCall: &ToolCall{ID: "call_0", Name: "read", Input: json.RawMessage(`{"path":"a.html"}`)}}}}
	req.Messages[2].Parts[0].ToolResult.CallID = "call_0"
	var text, reasoning, input strings.Builder
	var call *ToolCall
	res, err := o.Stream(context.Background(), req, func(e Event) {
		text.WriteString(e.TextDelta)
		reasoning.WriteString(e.ReasoningDelta)
		input.WriteString(e.ToolInputDelta)
		if e.ToolCall != nil {
			call = e.ToolCall
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if text.String() != "Reading it." || reasoning.String() != "Check the page." || input.String() != `{"path":"a.html"}` {
		t.Fatalf("deltas: %q %q %q", text.String(), reasoning.String(), input.String())
	}
	if call == nil || call.ID != "call_1" || string(call.Input) != `{"path":"a.html"}` {
		t.Fatalf("call: %+v", call)
	}
	if res.StopReason != StopToolUse || len(res.Message.Raw) != 3 || res.Message.Wire != WireResponses {
		t.Fatalf("result: %+v", res)
	}
	want := (904*0.10 + 120*0.50 + 4096*0.01) / 1e6
	if u := res.Usage; u.Input != 904 || u.CacheRead != 4096 || u.Output != 120 || u.Reasoning != 64 || u.Cost == nil ||
		*u.Cost != want || u.CostSource != PriceTable || u.CostDate != openAIPriceDate {
		t.Fatalf("usage (input excludes cached tokens, the table's estimate): %+v", u)
	}
	if res.RateLimit["x-ratelimit-remaining-requests"] != "499" || res.RateLimit["x-ratelimit-remaining-tokens"] != "29000" {
		t.Fatalf("rate limit: %v", res.RateLimit)
	}
	body := f.body(0)
	if body["store"] != false || body["stream"] != true || body["instructions"] != "You edit one site." || body["prompt_cache_key"] != "s1" || body["max_output_tokens"] != float64(16000) {
		t.Fatalf("body: %v", body)
	}
	if r, _ := body["reasoning"].(map[string]any); r["effort"] != "medium" {
		t.Fatalf("reasoning: %v", body["reasoning"])
	}
	if inc, _ := body["include"].([]any); len(inc) != 1 || inc[0] != "reasoning.encrypted_content" {
		t.Fatalf("include: %v", body["include"])
	}
	input0 := body["input"].([]any)
	var types []string
	for _, it := range input0 {
		m := it.(map[string]any)
		types = append(types, fmtType(m))
	}
	if strings.Join(types, ",") != "user,assistant,function_call,function_call_output,user" {
		t.Fatalf("input items: %v", types)
	}
	tool := body["tools"].([]any)[0].(map[string]any)
	if tool["type"] != "function" || tool["name"] != "read" || tool["parameters"] == nil {
		t.Fatalf("tool: %v", tool)
	}

	// The next call sends the raw output back unchanged.
	req.Messages = append(req.Messages, res.Message)
	if _, err := o.Stream(context.Background(), req, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	items := f.body(1)["input"].([]any)
	if items[5].(map[string]any)["encrypted_content"] != "enc" {
		t.Fatalf("reasoning item not sent back: %v", items[5])
	}
}

func fmtType(m map[string]any) string {
	if t, ok := m["type"].(string); ok {
		return t
	}
	return m["role"].(string)
}

func TestOpenAIErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header map[string]string
		body   string
		code   string
		calls  int
	}{
		{"bad key", 401, nil, `{"error":{"message":"Incorrect API key provided: ` + testKey + `","type":"invalid_request_error","code":"invalid_api_key"}}`, CodeKeyRefused, 1},
		{"no credit is not retried", 429, nil, `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`, CodeNoCredit, 1},
		{"rate limited", 429, map[string]string{"retry-after-ms": "10"}, `{"error":{"message":"Rate limit","type":"requests","code":"rate_limit_exceeded"}}`, CodeRateLimited, 3},
		{"should not retry", 429, map[string]string{"x-should-retry": "false"}, `{"error":{"code":"rate_limit_exceeded"}}`, CodeRateLimited, 1},
		{"overloaded", 503, nil, `{"error":{"message":"busy","type":"service_unavailable_error","code":"server_is_overloaded"}}`, CodeOverloaded, 3},
		{"model", 404, nil, `{"error":{"message":"The model does not exist","code":"model_not_found"}}`, CodeModelNotFound, 1},
		{"context", 400, nil, `{"error":{"message":"too long","code":"context_length_exceeded"}}`, CodeContextTooLong, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			o := NewOpenAI("p2", testKey, srv.URL, nil)
			o.t.sleep = func(context.Context, time.Duration) error { return nil }
			_, err := o.Stream(context.Background(), Request{Model: "gpt-6-luna"}, func(Event) {})
			if CodeOf(err) != c.code {
				t.Fatalf("code = %q (%v), want %q", CodeOf(err), err, c.code)
			}
			if len(f.reqs) != c.calls {
				t.Fatalf("calls = %d, want %d", len(f.reqs), c.calls)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Fatal("the key is in the error text")
			}
		})
	}
}

func TestOpenAIStreamEndings(t *testing.T) {
	cases := map[string]struct {
		events []string
		stop   string
		code   string
	}{
		"incomplete": {[]string{`data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],"usage":{"input_tokens":1,"output_tokens":2}}}`}, StopMaxTokens, ""},
		"refusal":    {[]string{`data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"refusal","refusal":"No."}]}]}}`}, StopRefusal, ""},
		"failed":     {[]string{`data: {"type":"response.failed","response":{"error":{"code":"server_error","message":"x"}}}`}, "", CodeOverloaded},
		"error":      {[]string{`data: {"type":"error","code":"rate_limit_exceeded","message":"slow"}`}, "", CodeRateLimited},
		"cut off":    {[]string{`data: {"type":"response.output_text.delta","delta":"a"}`}, "", CodeNetwork},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) { sse(w, c.events...) })
			o := NewOpenAI("p2", testKey, srv.URL, nil)
			res, err := o.Stream(context.Background(), Request{Model: "gpt-4.1"}, func(Event) {})
			if CodeOf(err) != c.code || res.StopReason != c.stop {
				t.Fatalf("stop %q code %q (%v), want %q %q", res.StopReason, CodeOf(err), err, c.stop, c.code)
			}
		})
	}
	// A model without reasoning gets no reasoning settings.
	f, srv := newFakeVendor(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		sse(w, `data: {"type":"response.completed","response":{"output":[]}}`)
	})
	o := NewOpenAI("p2", testKey, srv.URL, nil)
	if _, err := o.Stream(context.Background(), Request{Model: "gpt-4.1", Effort: "high"}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.body(0)["reasoning"]; ok {
		t.Fatal("reasoning sent to a model that takes none")
	}
}
