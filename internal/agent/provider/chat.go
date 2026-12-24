package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
)

// The OpenAI Chat Completions wire format: OpenCode's open-weight models.

func chatBody(req Request) ([]byte, error) {
	body := map[string]any{
		"model":          req.Model,
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			schema := t.Schema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object"}`)
			}
			tools[i] = map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": schema}}
		}
		body["tools"] = tools
	}
	var msgs []any
	if req.System != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleAssistant:
			if len(m.Raw) == 1 && m.Wire == WireChat {
				msgs = append(msgs, m.Raw[0])
				continue
			}
			msgs = append(msgs, chatAssistant(m.Parts))
		default:
			var content []any
			for _, p := range m.Parts {
				switch {
				case p.Type == PartText && p.Text != "":
					content = append(content, map[string]string{"type": "text", "text": p.Text})
				case p.Type == PartImage && p.Image != nil:
					content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{
						"url": "data:" + p.Image.MediaType + ";base64," + base64.StdEncoding.EncodeToString(p.Image.Data)}})
				case p.Type == PartToolResult && p.ToolResult != nil:
					msgs = append(msgs, map[string]string{"role": "tool", "tool_call_id": p.ToolResult.CallID, "content": p.ToolResult.Output})
				}
			}
			if len(content) > 0 {
				msgs = append(msgs, map[string]any{"role": "user", "content": content})
			}
		}
	}
	body["messages"] = msgs
	return json.Marshal(body)
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatMessage struct {
	Role      string         `json:"role"`
	Content   string         `json:"content"`
	ToolCalls []chatToolCall `json:"tool_calls,omitempty"`
}

func chatAssistant(parts []Part) chatMessage {
	m := chatMessage{Role: "assistant"}
	for _, p := range parts {
		switch {
		case p.Type == PartText:
			m.Content += p.Text
		case p.Type == PartToolCall && p.ToolCall != nil:
			c := chatToolCall{ID: p.ToolCall.ID, Type: "function"}
			c.Function.Name = p.ToolCall.Name
			c.Function.Arguments = string(p.ToolCall.Input)
			if c.Function.Arguments == "" {
				c.Function.Arguments = "{}"
			}
			m.ToolCalls = append(m.ToolCalls, c)
		}
	}
	return m
}

type chatUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	Cost *float64 `json:"cost"`
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chatUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

func chatStream(ctx context.Context, t *transport, path string, body []byte, extra map[string]string, emit func(Event), classify classifier) (Result, error) {
	res, err := t.do(ctx, http.MethodPost, path, body, extra, classify)
	if err != nil {
		return Result{}, err
	}
	defer res.Body.Close()
	result := Result{Message: Message{Role: RoleAssistant, Wire: WireChat}, RateLimit: rateLimitHeaders(res.Header)}
	var (
		text    strings.Builder
		calls   = map[int]*chatToolCall{}
		finish  string
		failure *Error
		ended   bool
	)
	err = readSSE(res.Body, func(ev sseEvent) bool {
		if string(ev.Data) == "[DONE]" {
			ended = true
			return false
		}
		var c chatChunk
		if json.Unmarshal(ev.Data, &c) != nil {
			return true
		}
		if c.Error != nil {
			code, _ := c.Error.Code.(string)
			failure = openAICodeError(0, c.Error.Type, code, t.clean(c.Error.Message))
			return false
		}
		if c.Usage != nil {
			u := c.Usage
			result.Usage.CacheRead = u.PromptTokensDetails.CachedTokens
			result.Usage.CacheWrite = u.PromptTokensDetails.CacheWriteTokens
			result.Usage.Input = max(u.PromptTokens-result.Usage.CacheRead-result.Usage.CacheWrite, 0)
			result.Usage.Output = u.CompletionTokens
			result.Usage.Reasoning = u.CompletionTokensDetails.ReasoningTokens
			if u.Cost != nil {
				cost := *u.Cost
				result.Usage.Cost, result.Usage.CostSource = &cost, PriceAPI
			}
		}
		for _, ch := range c.Choices {
			if d := ch.Delta.Content; d != "" {
				text.WriteString(d)
				emit(Event{TextDelta: d})
			}
			if d := ch.Delta.ReasoningContent + ch.Delta.Reasoning; d != "" {
				emit(Event{ReasoningDelta: d})
			}
			for _, tc := range ch.Delta.ToolCalls {
				call, ok := calls[tc.Index]
				if !ok {
					call = &chatToolCall{Type: "function"}
					calls[tc.Index] = call
				}
				if tc.ID != "" {
					call.ID = tc.ID
				}
				if tc.Function.Name != "" {
					call.Function.Name += tc.Function.Name
				}
				if !ok {
					emit(Event{ToolStart: &ToolCall{ID: call.ID, Name: call.Function.Name}})
				}
				if a := tc.Function.Arguments; a != "" {
					call.Function.Arguments += a
					emit(Event{ToolInputDelta: a})
				}
			}
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
		}
		return true
	})
	if failure != nil {
		return Result{Usage: result.Usage}, failure
	}
	if err != nil {
		return Result{Usage: result.Usage}, t.networkError(ctx, err)
	}
	if !ended && finish == "" {
		return Result{Usage: result.Usage}, &Error{Code: CodeNetwork, Detail: "stream ended before [DONE]"}
	}
	msg := chatMessage{Role: "assistant", Content: text.String()}
	if text.Len() > 0 {
		result.Message.Parts = append(result.Message.Parts, Part{Type: PartText, Text: text.String()})
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		c := calls[i]
		input, ok := jsonObject(c.Function.Arguments)
		if !ok {
			return Result{}, &Error{Code: CodeFailed, Detail: "tool input is not a JSON object"}
		}
		c.Function.Arguments = string(input)
		msg.ToolCalls = append(msg.ToolCalls, *c)
		tc := &ToolCall{ID: c.ID, Name: c.Function.Name, Input: input}
		emit(Event{ToolCall: tc})
		result.Message.Parts = append(result.Message.Parts, Part{Type: PartToolCall, ToolCall: tc})
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return Result{}, &Error{Code: CodeFailed, Detail: err.Error()}
	}
	result.Message.Raw = []json.RawMessage{raw}
	switch finish {
	case "tool_calls", "function_call":
		result.StopReason = StopToolUse
	case "length":
		result.StopReason = StopMaxTokens
	case "content_filter":
		result.StopReason = StopRefusal
	case "stop", "":
		result.StopReason = StopEnd
		if len(msg.ToolCalls) > 0 {
			result.StopReason = StopToolUse
		}
	default:
		result.StopReason = StopOther
	}
	return result, nil
}
