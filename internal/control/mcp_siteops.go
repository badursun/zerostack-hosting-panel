package control

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
)

// The MCP file tools go through the shared operation layer (ADR-0028), so its policy applies
// to MCP as to the site agent. Their answers and refusals stay those of the panel's handlers.

// ops is the token as a principal of the layer.
func (p *mcpPrincipal) ops() siteops.Principal {
	return siteops.Principal{Kind: siteops.KindMCP, ID: p.ID, Name: p.Name, Scopes: p.Scopes, SiteIDs: p.Sites}
}

// mcpOpAnswer turns a layer result into the tool answer the panel's handler would have given:
// the same JSON, through the same secret filter, or the same refusal codes.
func (s *Server) mcpOpAnswer(v any, err error) (map[string]any, error) {
	rec := &mcpRecorder{header: http.Header{}}
	if err != nil {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
		s.writeDomainError(rec, req, err)
		return rec.answer("siteops")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	rec.Write(b)
	out, err := rec.answer("siteops")
	if err != nil || rec.over {
		if rec.over {
			return nil, refuseMCP("mcp.answer_too_large", map[string]any{"max": mcpAnswerMax})
		}
		return nil, err
	}
	return withoutSecrets(out).(map[string]any), nil
}
