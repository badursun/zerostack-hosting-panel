package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
)

// AnthropicBase is the Claude API.
const AnthropicBase = "https://api.anthropic.com"

// anthropicVersion is the API version this adapter is written for.
const anthropicVersion = "2026-10-21"

// Anthropic is the Claude API with the user's own key.
type Anthropic struct {
	id string
	t  *transport

	mu   sync.Mutex
	caps map[string]messagesCaps // from the last models list
}

// NewAnthropic returns the provider. base and hc are for tests; empty and nil mean the real API.
func NewAnthropic(id, key, base string, hc *http.Client) *Anthropic {
	if base == "" {
		base = AnthropicBase
	}
	return &Anthropic{id: id, t: newTransport(base, map[string]string{
		"x-api-key":         key,
		"anthropic-version": anthropicVersion,
	}, key, hc)}
}

func (a *Anthropic) ID() string   { return a.id }
func (a *Anthropic) Kind() string { return KindAnthropic }

type anthropicSupported struct {
	Supported bool `json:"supported"`
}

type anthropicModel struct {
	ID             string `json:"id"`
	DisplayName    string `json:"display_name"`
	MaxInputTokens int    `json:"max_input_tokens"`
	MaxTokens      int    `json:"max_tokens"`
	Capabilities   *struct {
		ImageInput anthropicSupported `json:"image_input"`
		Thinking   struct {
			Supported bool `json:"supported"`
			Types     struct {
				Adaptive anthropicSupported `json:"adaptive"`
			} `json:"types"`
		} `json:"thinking"`
		Effort anthropicSupported `json:"effort"`
	} `json:"capabilities"`
}

// Models lists the models of the key's workspace, page by page.
func (a *Anthropic) Models(ctx context.Context) ([]Model, error) {
	var out []Model
	caps := map[string]messagesCaps{}
	after := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"limit": {"1000"}}
		if after != "" {
			q.Set("after_id", after)
		}
		body, _, err := a.t.getJSON(ctx, "/v1/models?"+q.Encode(), classifyMessages)
		if err != nil {
			return nil, err
		}
		var list struct {
			Data    []anthropicModel `json:"data"`
			HasMore bool             `json:"has_more"`
			LastID  string           `json:"last_id"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, &Error{Code: CodeFailed, Detail: "models list: " + err.Error()}
		}
		for _, m := range list.Data {
			model := Model{ID: m.ID, Name: m.DisplayName, Context: m.MaxInputTokens, MaxOutput: m.MaxTokens,
				Tools: true, Wire: WireMessages, Price: TablePrice(m.ID)}
			var c messagesCaps
			if m.Capabilities != nil {
				model.Images = m.Capabilities.ImageInput.Supported
				model.Reasoning = m.Capabilities.Thinking.Supported
				c = messagesCaps{adaptive: m.Capabilities.Thinking.Types.Adaptive.Supported, effort: m.Capabilities.Effort.Supported}
			}
			caps[m.ID] = c
			out = append(out, model)
		}
		if !list.HasMore || list.LastID == "" {
			break
		}
		after = list.LastID
	}
	a.mu.Lock()
	a.caps = caps
	a.mu.Unlock()
	return out, nil
}

// Check lists the models: the list needs a valid key and costs nothing.
func (a *Anthropic) Check(ctx context.Context) error {
	_, err := a.Models(ctx)
	return err
}

// Stream runs one Messages call. Thinking and effort are sent only where the models list said
// the model takes them; before the first list, the list is read once.
func (a *Anthropic) Stream(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	c, err := a.capsFor(ctx, req.Model)
	if err != nil {
		return Result{}, err
	}
	body, err := messagesBody(req, c)
	if err != nil {
		return Result{}, &Error{Code: CodeFailed, Detail: err.Error()}
	}
	res, err := messagesStream(ctx, a.t, "/v1/messages", body, nil, emit, classifyMessages)
	if err != nil {
		return res, err
	}
	Estimate(&res.Usage, req.Model, TablePrice(req.Model))
	return res, nil
}

func (a *Anthropic) capsFor(ctx context.Context, model string) (messagesCaps, error) {
	a.mu.Lock()
	c, ok := a.caps[model]
	known := a.caps != nil
	a.mu.Unlock()
	if ok || known {
		return c, nil
	}
	if _, err := a.Models(ctx); err != nil {
		return messagesCaps{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.caps[model], nil
}

// Quota: the Claude API has no balance or quota endpoint for an inference key.
func (a *Anthropic) Quota(context.Context) ([]Meter, error) { return nil, ErrNotProvided }
