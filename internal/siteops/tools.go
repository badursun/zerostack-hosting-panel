package siteops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// The site agent's tools (ADR-0028). They always work on the session's own draft; there is no
// tool that publishes, reaches another site, the live files or anything outside the site.
// One table gives both the list for the model and the dispatch, so they cannot drift apart.

type agentTool struct {
	name, description, schema string
	run                       func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error)
}

// decode reads a tool's input strictly: unknown fields are an error the model can correct.
func decode[T any](in json.RawMessage) (T, error) {
	var v T
	if len(bytes.TrimSpace(in)) == 0 {
		in = json.RawMessage("{}")
	}
	d := json.NewDecoder(bytes.NewReader(in))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return v, &publish.Error{Code: "tool.invalid_input", Params: map[string]any{"detail": err.Error()}}
	}
	return v, nil
}

var agentTools = []agentTool{
	{
		name:        "list_files",
		description: "List the files of the site's draft, in path order, at most 500 per call. Use offset from the previous answer's next to see more.",
		schema:      `{"type":"object","properties":{"dir":{"type":"string","description":"Only files below this folder, e.g. /gallery"},"offset":{"type":"integer","minimum":0}},"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Dir    string `json:"dir"`
				Offset int    `json:"offset"`
			}](in)
			if err != nil {
				return nil, err
			}
			return l.List(ctx, p, t, v.Dir, Page{Offset: v.Offset})
		},
	},
	{
		name:        "search",
		description: "Find lines in the draft's text files (HTML, CSS, JS, …) that contain the query, case-insensitive. At most 100 hits.",
		schema:      `{"type":"object","properties":{"query":{"type":"string","minLength":1}},"required":["query"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Query string `json:"query"`
			}](in)
			if err != nil {
				return nil, err
			}
			hits, truncated, err := l.Search(ctx, p, t, v.Query, SearchOpts{})
			return map[string]any{"hits": hits, "truncated": truncated}, err
		},
	},
	{
		name:        "read_file",
		description: "Read a text file of the draft, at most 48 KB per call; when the answer has next, call again with that offset for the rest. Other files give their size and type only.",
		schema:      `{"type":"object","properties":{"path":{"type":"string","description":"Site path, e.g. /index.html"},"offset":{"type":"integer","minimum":0}},"required":["path"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
			}](in)
			if err != nil {
				return nil, err
			}
			return l.Read(ctx, p, t, v.Path, &Range{Offset: v.Offset, Length: AgentReadChunk})
		},
	},
	{
		name:        "write_file",
		description: "Create or replace a text file of the draft with the whole new content.",
		schema:      `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}](in)
			if err != nil {
				return nil, err
			}
			return l.Write(ctx, p, t, v.Path, []byte(v.Content))
		},
	},
	{
		name: "edit_file",
		description: "Change a text file of the draft by replacing an exact piece of its text: old_text must appear exactly once " +
			"(include enough of the lines around it), or set replace_all to change every occurrence. Use it for small changes, " +
			"above all in large files; write_file replaces a whole file.",
		schema: `{"type":"object","properties":{"path":{"type":"string"},"old_text":{"type":"string","minLength":1},` +
			`"new_text":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["path","old_text","new_text"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Path       string `json:"path"`
				OldText    string `json:"old_text"`
				NewText    string `json:"new_text"`
				ReplaceAll bool   `json:"replace_all"`
			}](in)
			if err != nil {
				return nil, err
			}
			c, n, err := l.Edit(ctx, p, t, v.Path, v.OldText, v.NewText, v.ReplaceAll)
			if err != nil {
				return nil, err
			}
			return map[string]any{"path": c.Path, "kind": c.Kind, "size": c.Size, "replacements": n}, nil
		},
	},
	{
		name:        "delete_file",
		description: "Delete a file, or a folder with everything below it, from the draft.",
		schema:      `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Path string `json:"path"`
			}](in)
			if err != nil {
				return nil, err
			}
			return l.Delete(ctx, p, t, v.Path)
		},
	},
	{
		name:        "move_file",
		description: "Rename or move a file or folder of the draft.",
		schema:      `{"type":"object","properties":{"from":{"type":"string"},"to":{"type":"string"}},"required":["from","to"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				From string `json:"from"`
				To   string `json:"to"`
			}](in)
			if err != nil {
				return nil, err
			}
			return l.Move(ctx, p, t, v.From, v.To)
		},
	},
	{
		name:        "list_uploads",
		description: "List the files the user gave in this conversation (photos, documents), with their id, name, size and type.",
		schema:      `{"type":"object","properties":{},"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			if _, err := decode[struct{}](in); err != nil {
				return nil, err
			}
			list, err := l.Uploads(ctx, p, p.ID)
			if err != nil {
				return nil, err
			}
			type item struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				Size      int64  `json:"size"`
				MediaType string `json:"media_type"`
			}
			out := make([]item, 0, len(list))
			for _, u := range list {
				if u.SiteID == t.SiteID { // only what can be placed into this draft
					out = append(out, item{u.ID, u.Name, u.Size, u.MediaType})
				}
			}
			return map[string]any{"uploads": out}, nil
		},
	},
	{
		name:        "place_upload",
		description: "Put one of the user's files into the draft at a path, e.g. /gallery/photo-12.jpg. Replaces a file at that path.",
		schema:      `{"type":"object","properties":{"upload_id":{"type":"string"},"path":{"type":"string"}},"required":["upload_id","path"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				UploadID string `json:"upload_id"`
				Path     string `json:"path"`
			}](in)
			if err != nil {
				return nil, err
			}
			return l.PlaceUpload(ctx, p, t, v.UploadID, v.Path)
		},
	},
	{
		name: "resize_images",
		description: "Make JPEG and PNG files of the draft at most max_side pixels on their longest side, turned upright (about 1600 suits a photo shown full width). " +
			"Prefer webp true for new photos: much smaller files that every current browser shows; a .webp file is written beside each, the original stays, so point the pages at the .webp. " +
			"Without webp the file is replaced in its own format. Each result gives width and height: put them on the img tag so the page does not jump while it loads.",
		schema: `{"type":"object","properties":{"paths":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":50},` +
			`"max_side":{"type":"integer","minimum":64,"maximum":8192},"webp":{"type":"boolean"}},"required":["paths","max_side"],"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			v, err := decode[struct {
				Paths   []string `json:"paths"`
				MaxSide int      `json:"max_side"`
				WebP    bool     `json:"webp"`
			}](in)
			if err != nil {
				return nil, err
			}
			res, err := l.ResizeImages(ctx, p, t, v.Paths, ImageOpts{MaxSide: v.MaxSide, WebP: v.WebP})
			return map[string]any{"images": res}, err
		},
	},
	{
		name:        "list_changes",
		description: "List what the draft adds, changes and deletes compared with the live site.",
		schema:      `{"type":"object","properties":{},"additionalProperties":false}`,
		run: func(ctx context.Context, l *Layer, p Principal, t Target, in json.RawMessage) (any, error) {
			if _, err := decode[struct{}](in); err != nil {
				return nil, err
			}
			changes, err := l.Changes(ctx, p, t.DraftID)
			return map[string]any{"changes": changes}, err
		},
	},
}

// AgentReadChunk is how much text one read_file call of the agent returns. With its JSON around it
// the answer stays under what the agent runtime hands to the model in one tool result (64 KB),
// so the offset of the rest (next) always arrives.
const AgentReadChunk = 48 << 10

// AgentTools is the site agent's tool list with JSON Schema inputs, byte-stable for prompt
// caching.
func (l *Layer) AgentTools() []provider.Tool {
	out := make([]provider.Tool, 0, len(agentTools))
	for _, t := range agentTools {
		out = append(out, provider.Tool{Name: t.name, Description: t.description, Schema: json.RawMessage(t.schema)})
	}
	return out
}

// RunAgentTool runs one tool call of an agent session on its draft and returns the result as
// JSON. A refusal comes back as a *publish.Error with a code for the model and the panel.
func (l *Layer) RunAgentTool(ctx context.Context, p Principal, draftID, name string, input json.RawMessage) (json.RawMessage, error) {
	if p.Kind != KindAgent || len(p.SiteIDs) != 1 {
		return nil, ErrDenied
	}
	t := Target{SiteID: p.SiteIDs[0], DraftID: draftID}
	if err := l.ownDraft(ctx, p, t.SiteID, draftID); err != nil {
		return nil, err
	}
	for _, tool := range agentTools {
		if tool.name != name {
			continue
		}
		res, err := tool.run(ctx, l, p, t, input)
		if err != nil {
			return nil, err
		}
		// Without HTML escaping: a page's < > & would each grow to six bytes and push a read
		// over what the model may get at once.
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(res); err != nil {
			return nil, fmt.Errorf("tool %s: %w", name, err)
		}
		return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
	}
	return nil, &publish.Error{Code: "tool.unknown", Params: map[string]any{"name": name}}
}
