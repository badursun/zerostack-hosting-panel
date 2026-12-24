// Package provider is the agent's model gateway (ADR-0028, contract 1): one interface over the
// vendors' own HTTP APIs, without vendor SDKs. Three wire formats cover the three providers:
// Anthropic Messages, OpenAI Responses and OpenAI Chat Completions.
//
// Keys reach a vendor only in a request header. Vendor error text goes to the log, never to the
// panel; the panel translates Error.Code.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Provider is one configured vendor account.
type Provider interface {
	// ID is the configured provider's id; Kind is "anthropic", "openai" or "opencode".
	ID() string
	Kind() string
	// Models lists the models the vendor offers to this key, as the vendor reports them.
	Models(ctx context.Context) ([]Model, error)
	// Check proves the key works with the cheapest authenticated call.
	Check(ctx context.Context) error
	// Stream runs one model call. emit gets the events in order; Result holds the complete answer,
	// including the vendor's raw items to send back unchanged on the next call.
	// When the call fails or is canceled after the stream started, Result.Usage still holds what
	// the vendor reported until then (Anthropic reports the input at the start, OpenAI only at the
	// end), so it can be counted; nothing is estimated beyond it.
	Stream(ctx context.Context, req Request, emit func(Event)) (Result, error)
	// Quota reads the account's limits where the vendor has an endpoint for them; ErrNotProvided
	// otherwise.
	Quota(ctx context.Context) ([]Meter, error)
}

// Kinds of provider.
const (
	KindAnthropic = "anthropic"
	KindOpenAI    = "openai"
	KindOpenCode  = "opencode"
)

// Wire formats.
const (
	WireMessages  = "messages"
	WireResponses = "responses"
	WireChat      = "chat"
)

// ErrNotProvided means the vendor does not report this (balance, quota, prices).
var ErrNotProvided = errors.New("provider: not provided by the vendor")

// Meter is one of the account's limits, as reported and never estimated.
type Meter struct {
	Name     string // "rolling" (5 h) | "weekly" | "monthly"
	Status   string // "ok" | "rate-limited"
	Percent  float64
	ResetsAt time.Time
}

// Model is one model as the vendor lists it.
type Model struct {
	ID, Name                 string
	Context, MaxOutput       int  // 0 = not reported
	Tools, Reasoning, Images bool // as reported
	Price                    *Price
	Wire                     string
}

// Price is per million tokens, in US dollars.
type Price struct {
	Input, Output, CacheRead, CacheWrite float64
	Source                               string // PriceAPI | PriceTable | PriceUser
	Date                                 string // the table's or the user's date; "" for PriceAPI
}

// Price sources.
const (
	PriceAPI   = "api"   // the vendor's own list
	PriceTable = "table" // the dated table in this binary: an estimate
	PriceUser  = "user"  // the user's own figure in the settings: an estimate
)

// Tool is one tool the model may call: siteops gives its name, description and JSON Schema.
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

// Request is one model call.
type Request struct {
	Model     string
	System    string // byte-stable per release, so the vendor's cache holds
	Tools     []Tool
	Messages  []Message
	MaxTokens int
	Effort    string // "" | low | medium | high; dropped where the model does not take it
	SessionID string // the agent session id: cache key and OpenCode's session header
}

// Roles of a message.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is one turn of the conversation.
type Message struct {
	Role  string
	Parts []Part
	// Raw holds the vendor's own assistant items (Anthropic content blocks with thinking
	// signatures, the OpenAI output array). When set, it is sent back as it is instead of Parts.
	// It is only valid for the same wire format.
	Raw  []json.RawMessage
	Wire string // the wire format Raw came from
}

// Part types.
const (
	PartText       = "text"
	PartImage      = "image"
	PartToolCall   = "tool_call"
	PartToolResult = "tool_result"
)

// Part is one piece of a message; Type says which field is set.
type Part struct {
	Type       string
	Text       string
	Image      *Image
	ToolCall   *ToolCall
	ToolResult *ToolResult
}

// Image is an attachment the user gave; it goes to the model only when the model takes images.
type Image struct {
	MediaType string
	Data      []byte
}

// ToolCall is the model's request to run a tool. Input is a JSON object.
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// ToolResult answers one ToolCall.
type ToolResult struct {
	CallID  string
	Name    string
	Output  string
	IsError bool
}

// Event is one streamed piece of an answer; exactly one field is set.
type Event struct {
	TextDelta      string
	ReasoningDelta string
	ToolStart      *ToolCall // id and name; the input follows
	ToolInputDelta string
	ToolCall       *ToolCall // the complete call; Input is a JSON object
}

// Stop reasons.
const (
	StopEnd       = "end"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
	StopOther     = "other"
)

// Result is the complete answer of one model call.
type Result struct {
	StopReason string
	Message    Message
	Usage      Usage
	RateLimit  map[string]string // remaining requests/tokens headers, as reported (OpenAI)
}

// Usage is what the vendor reported for one call. Cost is nil when it is not known.
type Usage struct {
	Input, Output, CacheRead, CacheWrite, Reasoning int
	Cost                                            *float64
	CostSource                                      string // PriceAPI (vendor reported) | PriceTable | PriceUser (estimates)
	CostDate                                        string // the price's date for an estimate
}

// Error codes; the panel translates them.
const (
	CodeKeyRefused     = "key_refused"
	CodeNoCredit       = "no_credit"
	CodeRateLimited    = "rate_limited"
	CodeOverloaded     = "overloaded"
	CodeModelNotFound  = "model_not_found"
	CodeContextTooLong = "context_too_long"
	CodeRefused        = "refused"
	CodeNetwork        = "network"
	CodeCanceled       = "canceled"
	CodeFailed         = "failed"
	// CodeDailyLimit: the user's own daily limit for the provider is reached (control checks it).
	CodeDailyLimit = "daily_limit"
)

// Error is a failed vendor call. Detail is the vendor's text for the log, with the key removed.
type Error struct {
	Code   string
	Retry  time.Duration
	Status int
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("provider: %s (HTTP %d)", e.Code, e.Status)
	}
	return fmt.Sprintf("provider: %s (HTTP %d): %s", e.Code, e.Status, e.Detail)
}

// CodeOf returns the error's code, CodeFailed for any other error and "" for nil.
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if errors.Is(err, context.Canceled) {
		return CodeCanceled
	}
	return CodeFailed
}
