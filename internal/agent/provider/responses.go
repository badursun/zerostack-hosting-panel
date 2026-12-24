package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

// The OpenAI Responses wire format: OpenAI itself and OpenCode's GPT and Grok models. Responses
// are not stored at the vendor (store: false); the whole output array, with the reasoning items'
// encrypted content, is sent back on the next call.

type responsesCaps struct {
	reasoning bool // reasoning.effort and summaries are accepted
}

func responsesBody(req Request, caps responsesCaps) ([]byte, error) {
	body := map[string]any{
		"model":  req.Model,
		"stream": true,
		"store":  false,
	}
	if req.MaxTokens > 0 {
		body["max_output_tokens"] = req.MaxTokens
	}
	if req.System != "" {
		body["instructions"] = req.System
	}
	if req.SessionID != "" {
		body["prompt_cache_key"] = req.SessionID
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			schema := t.Schema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object"}`)
			}
			tools[i] = map[string]any{"type": "function", "name": t.Name, "description": t.Description, "parameters": schema}
		}
		body["tools"] = tools
	}
	if caps.reasoning {
		r := map[string]string{"summary": "auto"}
		if req.Effort != "" {
			r["effort"] = req.Effort
		}
		body["reasoning"] = r
		body["include"] = []string{"reasoning.encrypted_content"}
	}
	var input []any
	for _, m := range req.Messages {
		switch m.Role {
		case RoleAssistant:
			if len(m.Raw) > 0 && m.Wire == WireResponses {
				for _, r := range m.Raw {
					input = append(input, r)
				}
				continue
			}
			var text strings.Builder
			for _, p := range m.Parts {
				switch {
				case p.Type == PartText:
					text.WriteString(p.Text)
				case p.Type == PartToolCall && p.ToolCall != nil:
					if text.Len() > 0 {
						input = append(input, map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text.String()}}})
						text.Reset()
					}
					args := string(p.ToolCall.Input)
					if args == "" {
						args = "{}"
					}
					input = append(input, map[string]any{"type": "function_call", "call_id": p.ToolCall.ID, "name": p.ToolCall.Name, "arguments": args})
				}
			}
			if text.Len() > 0 {
				input = append(input, map[string]any{"role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text.String()}}})
			}
		default:
			var content []any
			for _, p := range m.Parts {
				switch {
				case p.Type == PartText && p.Text != "":
					content = append(content, map[string]string{"type": "input_text", "text": p.Text})
				case p.Type == PartImage && p.Image != nil:
					content = append(content, map[string]string{"type": "input_image",
						"image_url": "data:" + p.Image.MediaType + ";base64," + base64.StdEncoding.EncodeToString(p.Image.Data)})
				case p.Type == PartToolResult && p.ToolResult != nil:
					input = append(input, map[string]any{"type": "function_call_output", "call_id": p.ToolResult.CallID, "output": p.ToolResult.Output})
				}
			}
			if len(content) > 0 {
				input = append(input, map[string]any{"role": "user", "content": content})
			}
		}
	}
	body["input"] = input
	return json.Marshal(body)
}

type responsesUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	InputTokensDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
	Cost *float64 `json:"cost"` // OpenCode reports the cost here
}

// into converts to Usage. OpenAI's input_tokens includes the cached tokens; Usage.Input does not.
func (r responsesUsage) into(u *Usage) {
	u.CacheRead = r.InputTokensDetails.CachedTokens
	u.CacheWrite = r.InputTokensDetails.CacheWriteTokens
	u.Input = max(r.InputTokens-u.CacheRead-u.CacheWrite, 0)
	u.Output = r.OutputTokens
	u.Reasoning = r.OutputTokensDetails.ReasoningTokens
	if r.Cost != nil {
		c := *r.Cost
		u.Cost, u.CostSource = &c, PriceAPI
	}
}

type responsesItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
}

type responsesEvent struct {
	Type     string          `json:"type"`
	Delta    string          `json:"delta"`
	ItemID   string          `json:"item_id"`
	Item     json.RawMessage `json:"item"`
	Response struct {
		Status            string            `json:"status"`
		Output            []json.RawMessage `json:"output"`
		Usage             *responsesUsage   `json:"usage"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"response"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func responsesStream(ctx context.Context, t *transport, path string, body []byte, extra map[string]string, emit func(Event), classify classifier) (Result, error) {
	res, err := t.do(ctx, http.MethodPost, path, body, extra, classify)
	if err != nil {
		return Result{}, err
	}
	defer res.Body.Close()
	result := Result{Message: Message{Role: RoleAssistant, Wire: WireResponses}, RateLimit: rateLimitHeaders(res.Header)}
	var (
		done     []json.RawMessage // items as they finished, in case the final event lacks the output
		final    []json.RawMessage
		failure  *Error
		finished bool
		refused  bool
	)
	err = readSSE(res.Body, func(ev sseEvent) bool {
		var e responsesEvent
		if json.Unmarshal(ev.Data, &e) != nil {
			return true
		}
		switch e.Type {
		case "response.output_item.added":
			var it responsesItem
			if json.Unmarshal(e.Item, &it) == nil && it.Type == "function_call" {
				emit(Event{ToolStart: &ToolCall{ID: it.CallID, Name: it.Name}})
			}
		case "response.output_text.delta":
			if e.Delta != "" {
				emit(Event{TextDelta: e.Delta})
			}
		case "response.reasoning_summary_text.delta":
			if e.Delta != "" {
				emit(Event{ReasoningDelta: e.Delta})
			}
		case "response.function_call_arguments.delta":
			if e.Delta != "" {
				emit(Event{ToolInputDelta: e.Delta})
			}
		case "response.output_item.done":
			done = append(done, bytes.Clone(e.Item))
			var it responsesItem
			if json.Unmarshal(e.Item, &it) != nil || it.Type != "function_call" {
				return true
			}
			input, ok := jsonObject(it.Arguments)
			if !ok {
				failure = &Error{Code: CodeFailed, Detail: "tool input is not a JSON object"}
				return false
			}
			emit(Event{ToolCall: &ToolCall{ID: it.CallID, Name: it.Name, Input: input}})
		case "response.completed", "response.incomplete":
			if u := e.Response.Usage; u != nil {
				u.into(&result.Usage)
			}
			final = e.Response.Output
			if e.Type == "response.incomplete" {
				result.StopReason = StopOther
				if d := e.Response.IncompleteDetails; d != nil {
					switch d.Reason {
					case "max_output_tokens":
						result.StopReason = StopMaxTokens
					case "content_filter":
						result.StopReason = StopRefusal
					}
				}
			}
			finished = true
			return false
		case "response.failed":
			failure = &Error{Code: CodeFailed}
			if er := e.Response.Error; er != nil {
				failure = openAICodeError(0, "", er.Code, t.clean(er.Message))
			}
			return false
		case "error":
			failure = openAICodeError(0, "", e.Code, t.clean(e.Message))
			return false
		}
		return true
	})
	if failure != nil {
		return Result{Usage: result.Usage}, failure
	}
	if err != nil {
		return Result{Usage: result.Usage}, t.networkError(ctx, err)
	}
	if !finished {
		return Result{Usage: result.Usage}, &Error{Code: CodeNetwork, Detail: "stream ended before response.completed"}
	}
	if len(final) == 0 {
		final = done
	}
	result.Message.Raw = final
	calls := false
	for _, raw := range final {
		var it responsesItem
		if json.Unmarshal(raw, &it) != nil {
			continue
		}
		switch it.Type {
		case "message":
			for _, c := range it.Content {
				switch c.Type {
				case "output_text":
					result.Message.Parts = append(result.Message.Parts, Part{Type: PartText, Text: c.Text})
				case "refusal":
					refused = true
					result.Message.Parts = append(result.Message.Parts, Part{Type: PartText, Text: c.Refusal})
				}
			}
		case "function_call":
			input, _ := jsonObject(it.Arguments)
			calls = true
			result.Message.Parts = append(result.Message.Parts, Part{Type: PartToolCall, ToolCall: &ToolCall{ID: it.CallID, Name: it.Name, Input: input}})
		}
	}
	if result.StopReason == "" {
		switch {
		case refused:
			result.StopReason = StopRefusal
		case calls:
			result.StopReason = StopToolUse
		default:
			result.StopReason = StopEnd
		}
	}
	return result, nil
}

// rateLimitHeaders keeps the remaining-requests and remaining-tokens headers as reported.
func rateLimitHeaders(h http.Header) map[string]string {
	var out map[string]string
	for k, v := range h {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-ratelimit-") && len(v) > 0 {
			if out == nil {
				out = map[string]string{}
			}
			out[lk] = v[0]
		}
	}
	return out
}

// classifyOpenAI maps an OpenAI-style error answer: {"error":{"message","type","param","code"}}.
func classifyOpenAI(status int, _ http.Header, body []byte) *Error {
	var env struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	code, _ := env.Error.Code.(string)
	msg := env.Error.Message
	if msg == "" {
		msg = string(bytes.TrimSpace(body))
	}
	return openAICodeError(status, env.Error.Type, code, msg)
}

func openAICodeError(status int, kind, code, msg string) *Error {
	e := &Error{Code: CodeFailed, Status: status, Detail: msg}
	switch {
	case status == http.StatusUnauthorized, code == "invalid_api_key":
		e.Code = CodeKeyRefused
	case kind == "insufficient_quota", code == "insufficient_quota", code == "credit_balance_exhausted",
		code == "billing_not_active", strings.HasSuffix(code, "_spend_limit_exceeded"), code == "organization_usage_limit_exceeded":
		e.Code = CodeNoCredit
	case code == "model_not_found", status == http.StatusNotFound:
		e.Code = CodeModelNotFound
	case code == "context_length_exceeded":
		e.Code = CodeContextTooLong
	case status == http.StatusTooManyRequests, code == "rate_limit_exceeded", code == "slow_down":
		e.Code = CodeRateLimited
	case status == http.StatusServiceUnavailable, code == "server_is_overloaded", code == "server_error" && status == 0:
		e.Code = CodeOverloaded
	case status == http.StatusForbidden:
		e.Code = CodeKeyRefused
	}
	return e
}
