package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

// The Anthropic Messages wire format: Anthropic itself and OpenCode's Claude models.

// messagesCaps are the per-model request settings a Messages call needs (from the models list).
type messagesCaps struct {
	adaptive bool // thinking {type: adaptive} is accepted
	effort   bool // output_config.effort is accepted
}

type msgBlock = map[string]any

func cacheControl() map[string]string { return map[string]string{"type": "ephemeral"} }

// messagesBody builds the request body. Cache breakpoints: the last tool and the system prompt
// (the byte-stable prefix), and the last block of the last message (the conversation so far).
func messagesBody(req Request, caps messagesCaps) ([]byte, error) {
	body := map[string]any{
		"model":      req.Model,
		"max_tokens": req.MaxTokens,
		"stream":     true,
	}
	if req.System != "" {
		body["system"] = []msgBlock{{"type": "text", "text": req.System, "cache_control": cacheControl()}}
	}
	if len(req.Tools) > 0 {
		tools := make([]msgBlock, len(req.Tools))
		for i, t := range req.Tools {
			schema := t.Schema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object"}`)
			}
			tools[i] = msgBlock{"name": t.Name, "description": t.Description, "input_schema": schema}
		}
		tools[len(tools)-1]["cache_control"] = cacheControl()
		body["tools"] = tools
	}
	if caps.adaptive {
		body["thinking"] = map[string]string{"type": "adaptive", "display": "summarized"}
	}
	if caps.effort && req.Effort != "" {
		body["output_config"] = map[string]string{"effort": req.Effort}
	}
	msgs, err := messagesHistory(req.Messages)
	if err != nil {
		return nil, err
	}
	body["messages"] = msgs
	return json.Marshal(body)
}

type wireMsg struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

// messagesHistory converts the conversation. Tool results become user content; consecutive
// messages of one role are joined, as the API expects them to alternate.
func messagesHistory(in []Message) ([]wireMsg, error) {
	var out []wireMsg
	add := func(role string, blocks []any) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
			return
		}
		out = append(out, wireMsg{Role: role, Content: blocks})
	}
	for _, m := range in {
		var blocks []any
		role := "user"
		if m.Role == RoleAssistant {
			role = "assistant"
			if len(m.Raw) > 0 && m.Wire == WireMessages {
				for _, r := range m.Raw {
					blocks = append(blocks, r)
				}
				add(role, blocks)
				continue
			}
		}
		for _, p := range m.Parts {
			switch p.Type {
			case PartText:
				if p.Text != "" {
					blocks = append(blocks, msgBlock{"type": "text", "text": p.Text})
				}
			case PartImage:
				if p.Image != nil {
					blocks = append(blocks, msgBlock{"type": "image", "source": msgBlock{
						"type": "base64", "media_type": p.Image.MediaType, "data": base64.StdEncoding.EncodeToString(p.Image.Data)}})
				}
			case PartToolCall:
				if p.ToolCall != nil {
					input := p.ToolCall.Input
					if len(input) == 0 {
						input = json.RawMessage(`{}`)
					}
					blocks = append(blocks, msgBlock{"type": "tool_use", "id": p.ToolCall.ID, "name": p.ToolCall.Name, "input": input})
				}
			case PartToolResult:
				if r := p.ToolResult; r != nil {
					b := msgBlock{"type": "tool_result", "tool_use_id": r.CallID, "content": r.Output}
					if r.IsError {
						b["is_error"] = true
					}
					blocks = append(blocks, b)
				}
			}
		}
		add(role, blocks)
	}
	if n := len(out); n > 0 {
		last := out[n-1].Content
		if b, ok := last[len(last)-1].(msgBlock); ok {
			b["cache_control"] = cacheControl()
		}
	}
	return out, nil
}

// messagesUsage is the usage object of message_start and message_delta.
type messagesUsage struct {
	Input      *int     `json:"input_tokens"`
	Output     *int     `json:"output_tokens"`
	CacheRead  *int     `json:"cache_read_input_tokens"`
	CacheWrite *int     `json:"cache_creation_input_tokens"`
	Cost       *float64 `json:"cost"` // OpenCode reports the cost here
	Details    *struct {
		Thinking int `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

func (m messagesUsage) into(u *Usage) {
	set := func(dst *int, v *int) {
		if v != nil {
			*dst = *v
		}
	}
	set(&u.Input, m.Input)
	set(&u.Output, m.Output)
	set(&u.CacheRead, m.CacheRead)
	set(&u.CacheWrite, m.CacheWrite)
	if m.Details != nil {
		u.Reasoning = m.Details.Thinking
	}
	if m.Cost != nil {
		c := *m.Cost
		u.Cost, u.CostSource = &c, PriceAPI
	}
}

type messagesEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage messagesUsage `json:"usage"`
	} `json:"message"`
	ContentBlock json.RawMessage `json:"content_block"`
	Delta        struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage messagesUsage `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// messagesStream reads one Messages stream into events and a Result.
func messagesStream(ctx context.Context, t *transport, path string, body []byte, extra map[string]string, emit func(Event), classify classifier) (Result, error) {
	res, err := t.do(ctx, http.MethodPost, path, body, extra, classify)
	if err != nil {
		return Result{}, err
	}
	defer res.Body.Close()
	var (
		result  = Result{Message: Message{Role: RoleAssistant, Wire: WireMessages}}
		blocks  []map[string]any
		inputs  []*strings.Builder
		failure *Error
		stopped bool
	)
	err = readSSE(res.Body, func(ev sseEvent) bool {
		var e messagesEvent
		if json.Unmarshal(ev.Data, &e) != nil {
			return true
		}
		switch e.Type {
		case "message_start":
			e.Message.Usage.into(&result.Usage)
		case "content_block_start":
			var b map[string]any
			if json.Unmarshal(e.ContentBlock, &b) != nil {
				return true
			}
			for len(blocks) <= e.Index {
				blocks = append(blocks, nil)
				inputs = append(inputs, &strings.Builder{})
			}
			blocks[e.Index] = b
			if b["type"] == "tool_use" {
				id, _ := b["id"].(string)
				name, _ := b["name"].(string)
				emit(Event{ToolStart: &ToolCall{ID: id, Name: name}})
			}
		case "content_block_delta":
			if e.Index >= len(blocks) || blocks[e.Index] == nil {
				return true
			}
			b := blocks[e.Index]
			switch e.Delta.Type {
			case "text_delta":
				b["text"] = str(b["text"]) + e.Delta.Text
				emit(Event{TextDelta: e.Delta.Text})
			case "thinking_delta":
				b["thinking"] = str(b["thinking"]) + e.Delta.Thinking
				if e.Delta.Thinking != "" {
					emit(Event{ReasoningDelta: e.Delta.Thinking})
				}
			case "signature_delta":
				b["signature"] = str(b["signature"]) + e.Delta.Signature
			case "input_json_delta":
				inputs[e.Index].WriteString(e.Delta.PartialJSON)
				if e.Delta.PartialJSON != "" {
					emit(Event{ToolInputDelta: e.Delta.PartialJSON})
				}
			}
		case "content_block_stop":
			if e.Index >= len(blocks) || blocks[e.Index] == nil || blocks[e.Index]["type"] != "tool_use" {
				return true
			}
			b := blocks[e.Index]
			input, ok := jsonObject(inputs[e.Index].String())
			if !ok {
				failure = &Error{Code: CodeFailed, Detail: "tool input is not a JSON object"}
				return false
			}
			b["input"] = input
			emit(Event{ToolCall: &ToolCall{ID: str(b["id"]), Name: str(b["name"]), Input: input}})
		case "message_delta":
			e.Usage.into(&result.Usage)
			result.StopReason = messagesStop(e.Delta.StopReason)
		case "message_stop":
			stopped = true
			return false
		case "error":
			failure = messagesStreamError(e.Error.Type, t.clean(e.Error.Message))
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
	if !stopped {
		return Result{Usage: result.Usage}, &Error{Code: CodeNetwork, Detail: "stream ended before message_stop"}
	}
	for _, b := range blocks {
		if b == nil {
			continue
		}
		raw, err := json.Marshal(b)
		if err != nil {
			return Result{}, &Error{Code: CodeFailed, Detail: err.Error()}
		}
		result.Message.Raw = append(result.Message.Raw, raw)
		switch b["type"] {
		case "text":
			result.Message.Parts = append(result.Message.Parts, Part{Type: PartText, Text: str(b["text"])})
		case "tool_use":
			input, _ := b["input"].(json.RawMessage)
			result.Message.Parts = append(result.Message.Parts, Part{Type: PartToolCall,
				ToolCall: &ToolCall{ID: str(b["id"]), Name: str(b["name"]), Input: input}})
		}
	}
	return result, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// jsonObject checks that s is a JSON object; an empty input is {}.
func jsonObject(s string) (json.RawMessage, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return json.RawMessage(`{}`), true
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &m) != nil || m == nil {
		return nil, false
	}
	return json.RawMessage(s), true
}

func messagesStop(s string) string {
	switch s {
	case "end_turn", "stop_sequence":
		return StopEnd
	case "tool_use":
		return StopToolUse
	case "max_tokens", "model_context_window_exceeded":
		return StopMaxTokens
	case "refusal":
		return StopRefusal
	case "":
		return ""
	}
	return StopOther
}

func messagesStreamError(kind, msg string) *Error {
	switch kind {
	case "overloaded_error":
		return &Error{Code: CodeOverloaded, Status: 529, Detail: msg}
	case "rate_limit_error":
		return &Error{Code: CodeRateLimited, Status: 429, Detail: msg}
	}
	return &Error{Code: CodeFailed, Detail: msg}
}

// classifyMessages maps an Anthropic error answer.
func classifyMessages(status int, _ http.Header, body []byte) *Error {
	var env struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	msg := env.Error.Message
	if msg == "" {
		msg = string(bytes.TrimSpace(body))
	}
	lower := strings.ToLower(msg)
	e := &Error{Code: CodeFailed, Detail: msg}
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden && env.Error.Type == "permission_error",
		env.Error.Type == "authentication_error":
		e.Code = CodeKeyRefused
	case strings.Contains(lower, "credit balance"), env.Error.Type == "billing_error":
		e.Code = CodeNoCredit
	case status == http.StatusTooManyRequests:
		e.Code = CodeRateLimited
	case status == 529, status == http.StatusServiceUnavailable, env.Error.Type == "overloaded_error":
		e.Code = CodeOverloaded
	case status == http.StatusNotFound, env.Error.Type == "not_found_error":
		e.Code = CodeModelNotFound
	case strings.Contains(lower, "prompt is too long"), strings.Contains(lower, "context window"):
		e.Code = CodeContextTooLong
	case status == http.StatusForbidden:
		e.Code = CodeKeyRefused
	}
	return e
}
