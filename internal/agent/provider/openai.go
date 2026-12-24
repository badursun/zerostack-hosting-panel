package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// OpenAIBase is the OpenAI API.
const OpenAIBase = "https://api.openai.com"

// OpenAI is the OpenAI API with the user's own key, through the Responses API.
type OpenAI struct {
	id string
	t  *transport
}

// NewOpenAI returns the provider. base and hc are for tests; empty and nil mean the real API.
func NewOpenAI(id, key, base string, hc *http.Client) *OpenAI {
	if base == "" {
		base = OpenAIBase
	}
	return &OpenAI{id: id, t: newTransport(base, map[string]string{"Authorization": "Bearer " + key}, key, hc)}
}

func (o *OpenAI) ID() string   { return o.id }
func (o *OpenAI) Kind() string { return KindOpenAI }

// openAIChatModel says whether a listed id is a chat model that calls tools through the Responses
// API. OpenAI's list names ids only, without capabilities. So that a new model shows up on its own,
// every GPT and o-series id passes except those whose name marks them as something else: realtime,
// audio, speech, image, embedding, moderation, search and the open-weight gpt-oss models. One that
// passes by mistake ends honestly with model_not_found when used.
var openAIChatFamily = regexp.MustCompile(`^(gpt-|o[0-9])`)

func openAIChatModel(id string) bool {
	if !openAIChatFamily.MatchString(id) {
		return false
	}
	for _, not := range []string{"live", "realtime", "audio", "tts", "transcribe", "image", "dall-e", "embedding",
		"moderation", "search", "oss", "instruct", "codex-mini-latest", "deep-research", "computer-use"} {
		if strings.Contains(id, not) {
			return false
		}
	}
	return true
}

// openAIReasoning: GPT-5 and later and the o-series take reasoning settings.
var openAIReasoningFamily = regexp.MustCompile(`^(o[0-9]|gpt-([5-9]|[1-9][0-9]))`)

func openAIReasoning(id string) bool { return openAIReasoningFamily.MatchString(id) }

// Models lists the key's chat models. Limits are not in OpenAI's list (0 = unknown), and there is
// no price: a cost needs the user's own price in the settings.
func (o *OpenAI) Models(ctx context.Context) ([]Model, error) {
	body, _, err := o.t.getJSON(ctx, "/v1/models", classifyOpenAI)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, &Error{Code: CodeFailed, Detail: "models list: " + err.Error()}
	}
	var out []Model
	for _, m := range list.Data {
		if !openAIChatModel(m.ID) {
			continue
		}
		r := openAIReasoning(m.ID)
		images := r || strings.HasPrefix(m.ID, "gpt-4o") || strings.HasPrefix(m.ID, "gpt-4.1")
		out = append(out, Model{ID: m.ID, Name: m.ID, Tools: true, Reasoning: r, Images: images, Wire: WireResponses})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// Check lists the models: the list needs a valid key and costs nothing.
func (o *OpenAI) Check(ctx context.Context) error {
	_, _, err := o.t.getJSON(ctx, "/v1/models", classifyOpenAI)
	return err
}

// Stream runs one Responses call.
func (o *OpenAI) Stream(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	body, err := responsesBody(req, responsesCaps{reasoning: openAIReasoning(req.Model)})
	if err != nil {
		return Result{}, &Error{Code: CodeFailed, Detail: err.Error()}
	}
	return responsesStream(ctx, o.t, "/v1/responses", body, nil, emit, classifyOpenAI)
}

// Quota: OpenAI has no balance endpoint for an inference key; the remaining requests and tokens
// per minute come with every answer in Result.RateLimit.
func (o *OpenAI) Quota(context.Context) ([]Meter, error) { return nil, ErrNotProvided }
