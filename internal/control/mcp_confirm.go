package control

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"


	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// Confirm in the panel before publish (ADR-0027): a token with confirm_publish does not change a
// site by itself. Its publishing calls are kept with their arguments; the administrator confirms
// or rejects each one in the panel, and a confirmed call runs exactly as the tool would have.

const (
	mcpConfirmTTL      = 7 * 24 * time.Hour
	mcpConfirmWaitMax  = 20 // waiting calls per token
	mcpConfirmListMax  = 50 // decided calls shown in the panel
	mcpConfirmResult   = 64 << 10
	mcpSummaryValueMax = 200
)

type mcpConfirmationView struct {
	ID        string         `json:"id"`
	TokenID   string         `json:"token_id"`
	TokenName string         `json:"token_name"`
	Tool      string         `json:"tool"`
	Site      string         `json:"site"`
	Summary   map[string]any `json:"summary"`
	State     string         `json:"state"`
	CreatedAt int64          `json:"created_at"`
	DecidedAt *int64         `json:"decided_at"`
	Result    any            `json:"result"`
}

func (s *Server) mcpConfirmRoutes() []route {
	return []route{
		{http.MethodGet, "/api/mcp/confirmations", true, s.listMCPConfirmations},
		{http.MethodPost, "/api/mcp/confirmations/{confirmation}/confirm", true, s.confirmMCPCall},
		{http.MethodPost, "/api/mcp/confirmations/{confirmation}/reject", true, s.rejectMCPCall},
	}
}

// mcpSummary keeps what the panel shows of a call's arguments: long values (file contents,
// archives) become their size.
func mcpSummary(args []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil || m == nil {
		return map[string]any{}
	}
	for k, v := range m {
		if str, ok := v.(string); ok && len(str) > mcpSummaryValueMax {
			m[k] = map[string]any{"bytes": len(str)}
		}
	}
	return m
}

func (s *Server) queueMCPConfirmation(ctx context.Context, p *mcpPrincipal, tool, site string, in any) (string, error) {
	args, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	summary, _ := json.Marshal(mcpSummary(args))
	b := make([]byte, 8)
	rand.Read(b)
	id := "c_" + hex.EncodeToString(b)
	err = s.db.Tx(ctx, func(t *sql.Tx) error {
		var waiting int
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM mcp_confirmations WHERE token_id = ? AND state = 'waiting' AND created_at > ?`,
			p.ID, s.nowTime().Add(-mcpConfirmTTL).UnixMilli()).Scan(&waiting); err != nil {
			return err
		}
		if waiting >= mcpConfirmWaitMax {
			return refuseMCP("mcp.confirmation_limit", map[string]any{"max": mcpConfirmWaitMax})
		}
		_, err := t.ExecContext(ctx, `INSERT INTO mcp_confirmations (id, token_id, token_name, tool, site_id, args, summary, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, p.ID, p.Name, tool, site, args, string(summary), s.nowTime().UnixMilli())
		return err
	})
	return id, err
}

// expireMCPConfirmations ends waiting calls older than a week.
func (s *Server) expireMCPConfirmations(ctx context.Context) error {
	now := s.nowTime()
	_, err := s.db.W.ExecContext(ctx, `UPDATE mcp_confirmations SET state = 'expired', decided_at = ? WHERE state = 'waiting' AND created_at <= ?`,
		now.UnixMilli(), now.Add(-mcpConfirmTTL).UnixMilli())
	return err
}

const mcpConfirmColumns = `id, token_id, token_name, tool, site_id, summary, state, created_at, decided_at, result`

func scanMCPConfirmation(row interface{ Scan(...any) error }) (mcpConfirmationView, error) {
	var v mcpConfirmationView
	var summary, result string
	err := row.Scan(&v.ID, &v.TokenID, &v.TokenName, &v.Tool, &v.Site, &summary, &v.State, &v.CreatedAt, &v.DecidedAt, &result)
	if err != nil {
		return v, err
	}
	v.Summary = map[string]any{}
	_ = json.Unmarshal([]byte(summary), &v.Summary)
	if result != "" {
		_ = json.Unmarshal([]byte(result), &v.Result)
	}
	return v, nil
}

func (s *Server) mcpConfirmation(ctx context.Context, id string) (mcpConfirmationView, error) {
	v, err := scanMCPConfirmation(s.db.R.QueryRowContext(ctx, `SELECT `+mcpConfirmColumns+` FROM mcp_confirmations WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return v, &publish.Error{Code: "mcp.confirmation.not_found"}
	}
	return v, err
}

func (s *Server) listMCPConfirmations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := s.expireMCPConfirmations(ctx); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+mcpConfirmColumns+` FROM (
			SELECT * FROM mcp_confirmations WHERE state = 'waiting'
			UNION ALL
			SELECT * FROM (SELECT * FROM mcp_confirmations WHERE state <> 'waiting' ORDER BY decided_at DESC LIMIT ?)
		) ORDER BY state <> 'waiting', created_at DESC`, mcpConfirmListMax)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer rows.Close()
	out := []mcpConfirmationView{}
	for rows.Next() {
		v, err := scanMCPConfirmation(rows)
		if err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"confirmations": out})
}

// confirmMCPCall runs a waiting call as its token, if the token is still valid and still allows
// it, and keeps its answer.
func (s *Server) confirmMCPCall(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	ctx := r.Context()
	id := r.PathValue("confirmation")
	view, err := s.decideMCPCall(ctx, id, "running")
	if err != nil {
		s.audited(r, "mcp.confirmation_confirmed", view.Site, err, map[string]any{"confirmation": id})
		s.writeDomainError(w, r, err)
		return
	}
	s.audited(r, "mcp.confirmation_confirmed", view.Site, nil, map[string]any{"confirmation": id, "tool": view.Tool, "token": view.TokenID})
	state, result := "done", s.runMCPConfirmation(ctx, view, s.clientIP(r))
	if result.err != nil {
		state = "failed"
	}
	body, _ := json.Marshal(result.answer)
	if len(body) > mcpConfirmResult {
		body, _ = json.Marshal(map[string]any{"truncated": true})
	}
	if _, err := s.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE mcp_confirmations SET state = ?, decided_at = ?, result = ?, args = x'' WHERE id = ?`,
		state, s.nowTime().UnixMilli(), string(body), id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	view, err = s.mcpConfirmation(ctx, id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"confirmation": view})
}

func (s *Server) rejectMCPCall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("confirmation")
	view, err := s.decideMCPCall(ctx, id, "rejected")
	s.audited(r, "mcp.confirmation_rejected", view.Site, err, map[string]any{"confirmation": id, "tool": view.Tool, "token": view.TokenID})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE mcp_confirmations SET args = x'' WHERE id = ?`, id); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	view, err = s.mcpConfirmation(ctx, id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"confirmation": view})
}

// decideMCPCall moves a waiting call to state; only one decision can win.
func (s *Server) decideMCPCall(ctx context.Context, id, state string) (mcpConfirmationView, error) {
	if err := s.expireMCPConfirmations(ctx); err != nil {
		return mcpConfirmationView{}, err
	}
	view, err := s.mcpConfirmation(ctx, id)
	if err != nil {
		return view, err
	}
	res, err := s.db.W.ExecContext(ctx, `UPDATE mcp_confirmations SET state = ?, decided_at = ? WHERE id = ? AND state = 'waiting'`,
		state, s.nowTime().UnixMilli(), id)
	if err != nil {
		return view, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return view, &publish.Error{Code: "mcp.confirmation.decided", Params: map[string]any{"state": view.State}}
	}
	return view, nil
}

type mcpConfirmOutcome struct {
	answer any
	err    error
}

// runMCPConfirmation runs a confirmed call: the token must still exist, be valid and allow the
// tool on the site. The call is audited like any tool call, with who confirmed it.
func (s *Server) runMCPConfirmation(ctx context.Context, view mcpConfirmationView, ip string) mcpConfirmOutcome {
	refused := func(err error) mcpConfirmOutcome {
		var refusal *mcpRefusal
		if !errors.As(err, &refusal) {
			refusal = &mcpRefusal{Code: "internal"}
		}
		return mcpConfirmOutcome{answer: map[string]apiError{"error": {Code: refusal.Code, Params: refusal.Params}}, err: err}
	}
	var args []byte
	if err := s.db.R.QueryRowContext(ctx, `SELECT args FROM mcp_confirmations WHERE id = ?`, view.ID).Scan(&args); err != nil {
		return refused(err)
	}
	p, err := s.mcpTokenPrincipal(ctx, view.TokenID, ip)
	if err != nil {
		s.log.Warn("mcp confirmation without a valid token", "confirmation", view.ID)
		return refused(refuseMCP("mcp.token_gone", nil))
	}
	ctx = context.WithValue(ctx, mcpPrincipalKey, p)
	s.mcpRunnersMu.Lock()
	runner, ok := s.mcpRunners[view.Tool]
	s.mcpRunnersMu.Unlock()
	details := map[string]any{"confirmation": view.ID, "confirmed": true}
	if !ok {
		_, _, _ = s.finishMCPCall(ctx, p, view.Tool, view.Site, details, nil, refuseMCP("mcp.tool_unknown", nil))
		return refused(refuseMCP("mcp.tool_unknown", nil))
	}
	err = mcpAllowed(p, runner.scope, view.Site != "", runner.site(args))
	var out any
	if err == nil {
		out, err = runner.run(ctx, p, args)
	}
	_, _, _ = s.finishMCPCall(ctx, p, view.Tool, view.Site, details, out, err)
	if err != nil {
		return refused(err)
	}
	return mcpConfirmOutcome{answer: out}
}

// mcpTokenPrincipal loads a token that is still valid, without its secret: for a call the
// administrator confirmed.
func (s *Server) mcpTokenPrincipal(ctx context.Context, id, ip string) (*mcpPrincipal, error) {
	var p mcpPrincipal
	var scopes, sites string
	var expires *int64
	err := s.db.R.QueryRowContext(ctx, `SELECT id, name, scopes, sites, confirm_publish, expires_at FROM mcp_tokens WHERE id = ?`, id).
		Scan(&p.ID, &p.Name, &scopes, &sites, &p.ConfirmPublish, &expires)
	if err != nil {
		return nil, err
	}
	if expires != nil && *expires <= s.nowTime().UnixMilli() {
		return nil, errMCPToken
	}
	p.Scopes, p.Sites, p.IP = splitScopes(scopes), parseSites(sites), ip
	return &p, nil
}

type mcpConfirmationIn struct {
	Confirmation string `json:"confirmation" jsonschema:"the id a waiting call answered with"`
}

// addMCPConfirmationTool lets a client follow its waiting calls.
func (s *Server) addMCPConfirmationTool(server mcpToolset) {
	addMCPTool(s, server, mcpTool[mcpConfirmationIn]{
		name: "confirmation_status", scope: scopeRead,
		description: "State of a call that waits for the administrator's confirmation in the panel: waiting, done (with the tool's answer), failed, rejected or expired.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpConfirmationIn) (any, error) {
			if err := s.expireMCPConfirmations(ctx); err != nil {
				return nil, err
			}
			view, err := s.mcpConfirmation(ctx, in.Confirmation)
			if err != nil || view.TokenID != p.ID {
				return nil, refuseMCP("mcp.confirmation.not_found", nil)
			}
			return map[string]any{"confirmation": view}, nil
		},
	})
}
