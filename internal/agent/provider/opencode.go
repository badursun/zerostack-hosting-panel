package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// OpenCodeBase is OpenCode Go, opencode.ai's subscription to many models.
const OpenCodeBase = "https://opencode.ai/inference/go"

// Paths of the three wire formats under the base. Which format each model prefers comes from the
// models list; the docs say every text model also works through the other formats.
var openCodePaths = map[string]string{
	WireMessages:  "/anthropic/v1/messages",
	WireResponses: "/openai/v1/responses",
	WireChat:      "/openai/v1/chat/completions",
}

// OpenCode is OpenCode Go with the user's Go key. Every model call carries the session id in
// x-opencode-session: Go refuses its models without it.
type OpenCode struct {
	id string
	t  *transport

	mu       sync.Mutex
	wires    map[string]string // model -> wire, from the last models list
	override map[string]string // model -> wire, from the settings
}

// NewOpenCode returns the provider. wires overrides a model's wire format (settings); base and hc
// are for tests.
func NewOpenCode(id, key, base string, hc *http.Client, wires map[string]string) *OpenCode {
	if base == "" {
		base = OpenCodeBase
	}
	return &OpenCode{id: id, override: wires,
		t: newTransport(base, map[string]string{"Authorization": "Bearer " + key}, key, hc)}
}

func (o *OpenCode) ID() string   { return o.id }
func (o *OpenCode) Kind() string { return KindOpenCode }

// supported reads a capability that is either a boolean or {"supported": bool}.
type supported bool

func (s *supported) UnmarshalJSON(b []byte) error {
	var v bool
	if json.Unmarshal(b, &v) == nil {
		*s = supported(v)
		return nil
	}
	var o struct {
		Supported bool `json:"supported"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return nil // an unknown shape counts as not reported
	}
	*s = supported(o.Supported)
	return nil
}

// openCodeNumber reads a price that is a JSON number, or an object whose "price" is one. Any other
// shape (tiers, say) is unknown, not zero; a missing or null price stays 0 (not reported).
type openCodeNumber struct {
	v       float64
	unknown bool
}

func (n *openCodeNumber) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if json.Unmarshal(b, &n.v) == nil {
		return nil
	}
	var o struct {
		Price *float64 `json:"price"`
	}
	if json.Unmarshal(b, &o) == nil && o.Price != nil {
		n.v = *o.Price
		return nil
	}
	n.v, n.unknown = 0, true
	return nil
}

type openCodePrice struct {
	Price openCodeNumber `json:"price"`
	Cache struct {
		Read  openCodeNumber `json:"read"`
		Write openCodeNumber `json:"write"`
	} `json:"cache"`
}

type openCodeModel struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Capabilities struct {
		Tools     supported `json:"tools"`
		Reasoning supported `json:"reasoning"`
	} `json:"capabilities"`
	Modalities struct {
		Input []string `json:"input"`
	} `json:"modalities"`
	Limit struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Cost           json.RawMessage `json:"cost"` // read by openCodeCost: an odd price must not drop the model
	RecommendedAPI string          `json:"recommended_api"`
}

// openCodeCost is a model's price from the list, or nil when the list has none or gives it in a
// shape this code does not read: then the panel says "no price" and the user's own figure applies,
// rather than showing a made-up 0.
func openCodeCost(raw json.RawMessage) *Price {
	var c struct {
		Text struct {
			Input  openCodePrice `json:"input"`
			Output openCodePrice `json:"output"`
		} `json:"text"`
	}
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &c) != nil {
		return nil
	}
	in, out := c.Text.Input, c.Text.Output
	if slices.ContainsFunc([]openCodeNumber{in.Price, out.Price, in.Cache.Read, in.Cache.Write},
		func(n openCodeNumber) bool { return n.unknown }) {
		return nil
	}
	return &Price{Input: in.Price.v, Output: out.Price.v, CacheRead: in.Cache.Read.v, CacheWrite: in.Cache.Write.v, Source: PriceAPI}
}

// openCodeWire maps the list's format names onto ours; others (Gemini's own formats) fall back to
// chat, as every text model also works through it.
func openCodeWire(name string) string {
	switch strings.ToLower(name) {
	case "messages", "anthropic":
		return WireMessages
	case "responses":
		return WireResponses
	}
	return WireChat
}

// Models lists the Go catalog's chat models with their limits, capabilities and prices.
func (o *OpenCode) Models(ctx context.Context) ([]Model, error) {
	body, _, err := o.t.getJSON(ctx, "/v1/models", classifyOpenCode)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, &Error{Code: CodeFailed, Detail: "models list: " + err.Error()}
	}
	wires := map[string]string{}
	var out []Model
	for _, raw := range list.Data {
		var m openCodeModel
		if json.Unmarshal(raw, &m) != nil || m.ID == "" {
			continue // one odd entry must not hide the others
		}
		if m.Type != "" && m.Type != "chat" {
			continue
		}
		w := openCodeWire(m.RecommendedAPI)
		wires[m.ID] = w
		model := Model{ID: m.ID, Name: m.Name, Context: m.Limit.Context, MaxOutput: m.Limit.Output,
			Tools: bool(m.Capabilities.Tools), Reasoning: bool(m.Capabilities.Reasoning), Wire: o.wireFor(m.ID, w)}
		if model.Name == "" {
			model.Name = m.ID
		}
		for _, in := range m.Modalities.Input {
			if in == "image" {
				model.Images = true
			}
		}
		model.Price = openCodeCost(m.Cost)
		out = append(out, model)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	o.mu.Lock()
	o.wires = wires
	o.mu.Unlock()
	return out, nil
}

func (o *OpenCode) wireFor(model, listed string) string {
	if w, ok := o.override[model]; ok && openCodePaths[w] != "" {
		return w
	}
	if listed == "" {
		return WireChat
	}
	return listed
}

// Check reads the plan's usage: it needs a valid Go key and runs no model.
func (o *OpenCode) Check(ctx context.Context) error {
	_, err := o.Quota(ctx)
	return err
}

// Stream runs one model call in the model's wire format. Thinking, reasoning and effort settings
// are not sent: which of them Go's translation passes on is not verified yet.
func (o *OpenCode) Stream(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	if req.SessionID == "" {
		return Result{}, &Error{Code: CodeFailed, Detail: "OpenCode Go needs a session id"}
	}
	o.mu.Lock()
	listed, known := o.wires[req.Model]
	haveList := o.wires != nil
	o.mu.Unlock()
	if !known && !haveList {
		if _, err := o.Models(ctx); err != nil {
			return Result{}, err
		}
		o.mu.Lock()
		listed = o.wires[req.Model]
		o.mu.Unlock()
	}
	wire := o.wireFor(req.Model, listed)
	extra := map[string]string{"x-opencode-session": req.SessionID}
	var (
		body []byte
		err  error
	)
	switch wire {
	case WireMessages:
		extra["anthropic-version"] = anthropicVersion
		body, err = messagesBody(req, messagesCaps{})
	case WireResponses:
		body, err = responsesBody(req, responsesCaps{})
	default:
		body, err = chatBody(req)
	}
	if err != nil {
		return Result{}, &Error{Code: CodeFailed, Detail: err.Error()}
	}
	path := openCodePaths[wire]
	switch wire {
	case WireMessages:
		return messagesStream(ctx, o.t, path, body, extra, emit, classifyOpenCode)
	case WireResponses:
		return responsesStream(ctx, o.t, path, body, extra, emit, classifyOpenCode)
	}
	return chatStream(ctx, o.t, path, body, extra, emit, classifyOpenCode)
}

type openCodeMeter struct {
	Status   string    `json:"status"`
	Percent  float64   `json:"percent"`
	ResetsAt time.Time `json:"resetsAt"`
}

// Quota reads the plan's meters: 5 hours (rolling), week and month, as Go reports them.
func (o *OpenCode) Quota(ctx context.Context) ([]Meter, error) {
	body, _, err := o.t.getJSON(ctx, "/v1/usage", classifyOpenCode)
	if err != nil {
		return nil, err
	}
	var u map[string]json.RawMessage
	if err := json.Unmarshal(body, &u); err != nil {
		return nil, &Error{Code: CodeFailed, Detail: "usage: " + err.Error()}
	}
	var out []Meter
	for _, name := range []string{"rolling", "weekly", "monthly"} {
		raw, ok := u[name]
		if !ok {
			continue
		}
		var m openCodeMeter
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		out = append(out, Meter{Name: name, Status: m.Status, Percent: m.Percent, ResetsAt: m.ResetsAt})
	}
	return out, nil
}

// classifyOpenCode reads both error shapes Go may answer with: Anthropic-style
// {"type":"error","error":{"type","message"}} and OpenAI-style {"error":{"message","type","code"}}.
func classifyOpenCode(status int, h http.Header, body []byte) *Error {
	var env struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	if env.Error.Type == "EntitlementError" || status == http.StatusUnauthorized {
		msg := env.Error.Message
		if msg == "" {
			msg = string(bytes.TrimSpace(body))
		}
		return &Error{Code: CodeKeyRefused, Detail: msg}
	}
	if _, ok := env.Error.Code.(string); ok {
		return classifyOpenAI(status, h, body)
	}
	return classifyMessages(status, h, body)
}
