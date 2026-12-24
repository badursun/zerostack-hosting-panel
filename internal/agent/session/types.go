// Package session runs the site agent's conversations (ADR-0028, contract 3). A session belongs
// to one site; its turns run in the background, independent of any browser; every step is stored
// as an event with a monotonic id, so a browser that reconnects gets what it missed over SSE.
//
// The package reaches models and files through two narrow interfaces, Model and Tools. The
// provider gateway (internal/agent/provider) and the operation layer (internal/siteops) are
// adapted to them in control, so this package depends on neither.
package session

import (
	"context"
	"encoding/json"
)

// Part is one piece of a transcript message; exactly one field is set.
type Part struct {
	Text       string      `json:"text,omitempty"`
	Reasoning  string      `json:"reasoning,omitempty"`
	ToolCall   *ToolCall   `json:"tool_call,omitempty"`
	ToolResult *ToolResult `json:"tool_result,omitempty"`
	Upload     string      `json:"upload,omitempty"` // upload id attached to a user message
	Note       *Note       `json:"note,omitempty"`   // something the panel did, told to the model
}

// Note is an event of the panel the model must know at its next turn, such as the draft being
// moved onto the live site. Text is what the model reads; Kind and Files are for the chat.
type Note struct {
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`
	Files []string `json:"files,omitempty"`
}

type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type ToolResult struct {
	CallID  string `json:"call_id"`
	Output  string `json:"output"`
	IsError bool   `json:"is_error,omitempty"`
}

// Message is one transcript entry as the model sees it.
type Message struct {
	Role  string            `json:"role"` // user | assistant | tool
	Parts []Part            `json:"parts"`
	Raw   []json.RawMessage `json:"-"` // provider-native items of an assistant message, sent back unchanged
	Wire  string            `json:"-"` // the wire format Raw belongs to; another wire ignores Raw and reads Parts
}

// Usage of one model call, as the provider reported it. Cost is nil when not known.
type Usage struct {
	Input      int      `json:"input"`
	Output     int      `json:"output"`
	CacheRead  int      `json:"cache_read"`
	CacheWrite int      `json:"cache_write"`
	Reasoning  int      `json:"reasoning"`
	Cost       *float64 `json:"cost,omitempty"`
	CostSource string   `json:"cost_source,omitempty"` // api | table | user
}

func (u *Usage) add(o Usage) {
	u.Input += o.Input
	u.Output += o.Output
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.Reasoning += o.Reasoning
	if o.Cost != nil {
		c := *o.Cost
		if u.Cost != nil {
			c += *u.Cost
		}
		u.Cost = &c
		if u.CostSource == "" || o.CostSource != "api" {
			u.CostSource = o.CostSource // an estimate anywhere makes the total an estimate
		}
	}
}

// ModelRequest is one model call.
type ModelRequest struct {
	Provider, Model string
	System          string
	Tools           []ToolSpec
	Messages        []Message
	SessionID       string // cache key and the OpenCode session header
}

// ModelEvent is one streamed piece of a model answer; exactly one field is set.
type ModelEvent struct {
	TextDelta      string
	ReasoningDelta string
	ToolCall       *ToolCall // complete and validated
}

// ModelResult is the complete answer of one call.
type ModelResult struct {
	StopReason string // end | tool_use | max_tokens | refusal | other
	Message    Message
	Usage      Usage
}

// Model streams one model call (an adapter over provider.Provider).
type Model interface {
	Stream(ctx context.Context, req ModelRequest, emit func(ModelEvent)) (ModelResult, error)
}

// ToolSpec is a tool the model may call, with a JSON Schema input.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Input       json.RawMessage `json:"input_schema"`
}

// ToolOutcome is what a tool call did: the text the model reads, and the files it changed.
type ToolOutcome struct {
	Output  string
	IsError bool
	Files   *FileChanges
}

// FileChanges lists draft paths a tool created, changed or deleted.
type FileChanges struct {
	Created []string `json:"created,omitempty"`
	Changed []string `json:"changed,omitempty"`
	Deleted []string `json:"deleted,omitempty"`
}

// Scope names what a session may touch; the tools adapter turns it into a siteops principal.
type Scope struct {
	SessionID, SiteID, DraftID string
}

// Tools runs the agent's tools (an adapter over siteops with the agent principal).
type Tools interface {
	Specs() []ToolSpec
	Run(ctx context.Context, scope Scope, call ToolCall) ToolOutcome
}
