package session

import (
	"encoding/json"
	"fmt"
)

// UIMessage is a message in the AI SDK UI shape (useChat's initial messages). Raw provider items
// never appear here.
type UIMessage struct {
	ID    string           `json:"id"`
	Role  string           `json:"role"` // user | assistant
	Parts []map[string]any `json:"parts"`
}

// UIMessages turns a transcript into what the panel shows: one user message per user entry, and
// one assistant message per turn with its steps, text and tool calls (each tool call with its
// result).
func UIMessages(sessionID string, list []StoredMessage) []UIMessage {
	out := []UIMessage{}
	results := map[string]*ToolResult{}
	for _, m := range list {
		if m.Role == "tool" {
			for _, p := range m.Parts {
				if p.ToolResult != nil {
					results[p.ToolResult.CallID] = p.ToolResult
				}
			}
		}
	}
	var current *UIMessage
	for _, m := range list {
		switch m.Role {
		case "user":
			current = nil
			msg := UIMessage{ID: fmt.Sprintf("%s-u%d", sessionID, m.Seq), Role: "user", Parts: []map[string]any{}}
			for _, p := range m.Parts {
				switch {
				case p.Text != "":
					msg.Parts = append(msg.Parts, map[string]any{"type": "text", "text": p.Text})
				case p.Upload != "":
					msg.Parts = append(msg.Parts, map[string]any{"type": "data-zs-upload", "data": map[string]any{"id": p.Upload}})
				case p.Note != nil:
					msg.Parts = append(msg.Parts, map[string]any{"type": "data-zs-note", "data": map[string]any{"kind": p.Note.Kind, "files": nonNil(p.Note.Files)}})
				}
			}
			out = append(out, msg)
		case "assistant":
			if current == nil || current.ID != fmt.Sprintf("%s-%d", sessionID, m.Turn) {
				out = append(out, UIMessage{ID: fmt.Sprintf("%s-%d", sessionID, m.Turn), Role: "assistant", Parts: []map[string]any{}})
				current = &out[len(out)-1]
			}
			current.Parts = append(current.Parts, map[string]any{"type": "step-start"})
			for _, p := range m.Parts {
				switch {
				case p.Text != "":
					current.Parts = append(current.Parts, map[string]any{"type": "text", "text": p.Text, "state": "done"})
				case p.Reasoning != "":
					current.Parts = append(current.Parts, map[string]any{"type": "reasoning", "text": p.Reasoning, "state": "done"})
				case p.ToolCall != nil:
					part := map[string]any{"type": "tool-" + p.ToolCall.Name, "toolCallId": p.ToolCall.ID, "input": json.RawMessage(nonEmpty(p.ToolCall.Input))}
					switch res := results[p.ToolCall.ID]; {
					case res == nil:
						part["state"] = "input-available"
					case res.IsError:
						part["state"], part["errorText"] = "output-error", res.Output
					default:
						part["state"], part["output"] = "output-available", res.Output
					}
					current.Parts = append(current.Parts, part)
				}
			}
		}
	}
	return out
}

func nonEmpty(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("{}")
	}
	return b
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
