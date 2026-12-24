package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/agent/session"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
)

// The agent runtime reaches models, tools and drafts through narrow interfaces
// (internal/agent/session); this file adapts the provider gateway and the shared operation layer
// to them.

// agentMaxTokens is the output limit of one model call.
const agentMaxTokens = 32000

func agentPrincipal(sessionID, siteID string) siteops.Principal {
	return siteops.Principal{Kind: siteops.KindAgent, ID: sessionID, SiteIDs: []string{siteID}}
}

// providerModel streams one model call through the provider the session names.
type providerModel struct {
	resolve func(ctx context.Context, providerID string) (provider.Provider, error)
}

func (m providerModel) Stream(ctx context.Context, req session.ModelRequest, emit func(session.ModelEvent)) (session.ModelResult, error) {
	if m.resolve == nil || req.Provider == "" {
		return session.ModelResult{}, agentCodeError("agent.no_provider")
	}
	p, err := m.resolve(ctx, req.Provider)
	if err != nil {
		var coded interface{ AgentCode() string }
		if errors.As(err, &coded) {
			return session.ModelResult{}, err
		}
		return session.ModelResult{}, agentCodeError("agent.provider_not_found")
	}
	tools := make([]provider.Tool, len(req.Tools))
	for i, t := range req.Tools {
		tools[i] = provider.Tool{Name: t.Name, Description: t.Description, Schema: t.Input}
	}
	res, err := p.Stream(ctx, provider.Request{
		Model: req.Model, System: req.System, Tools: tools, Messages: toProviderMessages(req.Messages),
		MaxTokens: agentMaxTokens, SessionID: req.SessionID,
	}, func(e provider.Event) {
		switch {
		case e.TextDelta != "":
			emit(session.ModelEvent{TextDelta: e.TextDelta})
		case e.ReasoningDelta != "":
			emit(session.ModelEvent{ReasoningDelta: e.ReasoningDelta})
		case e.ToolCall != nil:
			emit(session.ModelEvent{ToolCall: &session.ToolCall{ID: e.ToolCall.ID, Name: e.ToolCall.Name, Input: e.ToolCall.Input}})
		}
	})
	u := res.Usage
	usage := session.Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Reasoning: u.Reasoning, Cost: u.Cost, CostSource: u.CostSource}
	if err != nil {
		// A call that was stopped or broke off has still used tokens.
		if ctx.Err() != nil {
			return session.ModelResult{Usage: usage}, ctx.Err()
		}
		return session.ModelResult{Usage: usage}, agentCodeError("agent." + provider.CodeOf(err))
	}
	return session.ModelResult{StopReason: res.StopReason, Message: fromProviderMessage(res.Message), Usage: usage}, nil
}

func toProviderMessages(list []session.Message) []provider.Message {
	names := map[string]string{} // tool call id → tool name, for results that need it
	out := make([]provider.Message, 0, len(list))
	for _, m := range list {
		pm := provider.Message{Role: m.Role, Raw: m.Raw, Wire: m.Wire}
		for _, p := range m.Parts {
			switch {
			case p.Text != "":
				pm.Parts = append(pm.Parts, provider.Part{Type: provider.PartText, Text: p.Text})
			case p.ToolCall != nil:
				names[p.ToolCall.ID] = p.ToolCall.Name
				pm.Parts = append(pm.Parts, provider.Part{Type: provider.PartToolCall, ToolCall: &provider.ToolCall{ID: p.ToolCall.ID, Name: p.ToolCall.Name, Input: p.ToolCall.Input}})
			case p.ToolResult != nil:
				pm.Parts = append(pm.Parts, provider.Part{Type: provider.PartToolResult, ToolResult: &provider.ToolResult{
					CallID: p.ToolResult.CallID, Name: names[p.ToolResult.CallID], Output: p.ToolResult.Output, IsError: p.ToolResult.IsError}})
			case p.Note != nil:
				pm.Parts = append(pm.Parts, provider.Part{Type: provider.PartText, Text: "[Note from the panel, not from the owner: " + p.Note.Text + "]"})
			case p.Upload != "":
				// The file itself stays in the session's uploads; the model places it with its tools.
				pm.Parts = append(pm.Parts, provider.Part{Type: provider.PartText, Text: fmt.Sprintf("[The owner attached a file: upload %s. See list_uploads and place_upload.]", p.Upload)})
			}
		}
		// Two user messages in a row (a panel note, then the owner's message) go as one.
		if last := len(out) - 1; last >= 0 && pm.Role == provider.RoleUser && out[last].Role == provider.RoleUser && len(out[last].Raw) == 0 {
			out[last].Parts = append(out[last].Parts, pm.Parts...)
			continue
		}
		out = append(out, pm)
	}
	return out
}

func fromProviderMessage(m provider.Message) session.Message {
	out := session.Message{Role: m.Role, Raw: m.Raw, Wire: m.Wire}
	for _, p := range m.Parts {
		switch {
		case p.Type == provider.PartText && p.Text != "":
			out.Parts = append(out.Parts, session.Part{Text: p.Text})
		case p.ToolCall != nil:
			out.Parts = append(out.Parts, session.Part{ToolCall: &session.ToolCall{ID: p.ToolCall.ID, Name: p.ToolCall.Name, Input: p.ToolCall.Input}})
		}
	}
	return out
}

// opsTools runs the agent's tools on its draft through the shared operation layer.
type opsTools struct{ ops *siteops.Layer }

// Tools that change the draft; after them the stream gets the draft's change list.
var draftChangingTools = map[string]bool{"write_file": true, "delete_file": true, "move_file": true, "place_upload": true, "resize_images": true}

func (t opsTools) Specs() []session.ToolSpec {
	list := t.ops.AgentTools()
	out := make([]session.ToolSpec, len(list))
	for i, tool := range list {
		out[i] = session.ToolSpec{Name: tool.Name, Description: tool.Description, Input: tool.Schema}
	}
	return out
}

func (t opsTools) Run(ctx context.Context, scope session.Scope, call session.ToolCall) session.ToolOutcome {
	p := agentPrincipal(scope.SessionID, scope.SiteID)
	res, err := t.ops.RunAgentTool(ctx, p, scope.DraftID, call.Name, call.Input)
	if err != nil {
		body := map[string]any{"error": "tool.failed"}
		var pe *publish.Error
		if errors.As(err, &pe) {
			body = map[string]any{"error": pe.Code}
			if len(pe.Params) > 0 {
				body["params"] = pe.Params
			}
		} else if errors.Is(err, siteops.ErrDenied) {
			body = map[string]any{"error": "access.denied"}
		}
		b, _ := json.Marshal(body)
		return session.ToolOutcome{Output: string(b), IsError: true}
	}
	out := session.ToolOutcome{Output: string(res)}
	if draftChangingTools[call.Name] {
		if changes, err := t.ops.Changes(ctx, p, scope.DraftID); err == nil {
			files := &session.FileChanges{}
			for _, c := range changes {
				switch c.Kind {
				case "created":
					files.Created = append(files.Created, c.Path)
				case "deleted":
					files.Deleted = append(files.Deleted, c.Path)
				default:
					files.Changed = append(files.Changed, c.Path)
				}
			}
			out.Files = files
		}
	}
	return out
}

// opsDrafts gives a session its draft on first use.
type opsDrafts struct{ ops *siteops.Layer }

func (d opsDrafts) EnsureDraft(ctx context.Context, s session.Session) (string, error) {
	p := agentPrincipal(s.ID, s.SiteID)
	if s.DraftID != "" {
		// A published, discarded or expired draft is not worked on again: the next change starts
		// a new one from the live site.
		if draft, err := d.ops.GetDraft(ctx, p, s.DraftID); err == nil && draft.State == "open" {
			return s.DraftID, nil
		}
	}
	draft, err := d.ops.CreateDraft(ctx, p, s.SiteID)
	if err != nil {
		return "", err
	}
	return draft.ID, nil
}
