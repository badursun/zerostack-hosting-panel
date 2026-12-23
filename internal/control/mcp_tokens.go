package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// MCP access tokens (ADR-0027): the administrator makes them in the panel for their own AI
// clients. A token is not a session: it never opens the panel, only POST /mcp, and only for the
// tools its scopes allow on the sites it lists.

const (
	mcpTokenPrefix  = "zs_mcp_"
	mcpTokenMax     = 50
	mcpNameMax      = 60
	mcpExpiryMax    = 365
	mcpTouchEvery   = time.Minute
	mcpSecretBytes  = 32
	mcpTokenIDBytes = 6
)

// Scopes, in the order the panel shows them. publish and lifecycle do not include content; every
// token can read.
const (
	scopeRead      = "read"
	scopeContent   = "content"
	scopePublish   = "publish"
	scopeLifecycle = "lifecycle"
)

var mcpScopes = []string{scopeRead, scopeContent, scopePublish, scopeLifecycle}

type mcpTokenView struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Scopes         []string `json:"scopes"`
	Sites          []string `json:"sites"`
	ConfirmPublish bool     `json:"confirm_publish"`
	CreatedAt      int64    `json:"created_at"`
	ExpiresAt      *int64   `json:"expires_at"`
	LastUsedAt     *int64   `json:"last_used_at"`
	LastUsedIP     string   `json:"last_used_ip"`
	Hint           string   `json:"hint"`
	State          string   `json:"state"`
}

// mcpPrincipal is who calls /mcp: a token that is valid now.
type mcpPrincipal struct {
	ID             string
	Name           string
	Scopes         []string
	Sites          []string // empty: every site
	ConfirmPublish bool
	IP             string
}

func (p *mcpPrincipal) has(scope string) bool { return slices.Contains(p.Scopes, scope) }

// allows tells whether the token may act on a site.
func (p *mcpPrincipal) allows(site string) bool {
	return len(p.Sites) == 0 || slices.Contains(p.Sites, site)
}

const mcpPrincipalKey ctxKey = 2

func mcpPrincipalFrom(ctx context.Context) *mcpPrincipal {
	p, _ := ctx.Value(mcpPrincipalKey).(*mcpPrincipal)
	return p
}

func (s *Server) mcpTokenRoutes() []route {
	return []route{
		{http.MethodGet, "/api/mcp/tokens", true, s.listMCPTokens},
		{http.MethodPost, "/api/mcp/tokens", true, s.createMCPToken},
		{http.MethodDelete, "/api/mcp/tokens/{token}", true, s.revokeMCPToken},
	}
}

// mcpEndpoint is the address clients are configured with.
func (s *Server) mcpEndpoint() string {
	scheme := "https"
	if s.cfg.DevMode {
		scheme = "http"
	}
	return scheme + "://" + s.cfg.PanelHost + "/mcp"
}

func mcpHint(id string) string { return mcpTokenPrefix + id + "_…" }

func (s *Server) listMCPTokens(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.QueryContext(r.Context(), `SELECT id, name, scopes, sites, confirm_publish, created_at, expires_at,
		last_used_at, last_used_ip FROM mcp_tokens ORDER BY created_at, id`)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer rows.Close()
	now := s.nowTime().UnixMilli()
	out := []mcpTokenView{}
	for rows.Next() {
		var t mcpTokenView
		var scopes, sites string
		if err := rows.Scan(&t.ID, &t.Name, &scopes, &sites, &t.ConfirmPublish, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.LastUsedIP); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		t.Scopes = splitScopes(scopes)
		t.Sites = parseSites(sites)
		t.Hint = mcpHint(t.ID)
		t.State = "active"
		if t.ExpiresAt != nil && *t.ExpiresAt <= now {
			t.State = "expired"
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoint": s.mcpEndpoint(), "tokens": out})
}

func splitScopes(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

func parseSites(s string) []string {
	var out []string
	if json.Unmarshal([]byte(s), &out) != nil || out == nil {
		return []string{}
	}
	return out
}

func (s *Server) createMCPToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name           string   `json:"name"`
		Scopes         []string `json:"scopes"`
		Sites          []string `json:"sites"`
		ExpiresInDays  *int     `json:"expires_in_days"`
		ConfirmPublish bool     `json:"confirm_publish"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	view, secret, err := s.newMCPToken(r.Context(), in.Name, in.Scopes, in.Sites, in.ExpiresInDays, in.ConfirmPublish)
	details := map[string]any{"name": strings.TrimSpace(in.Name), "scopes": view.Scopes, "sites": len(view.Sites), "expires_at": view.ExpiresAt}
	s.audited(r, "mcp.token_created", "", err, details)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": view, "secret": secret, "endpoint": s.mcpEndpoint()})
}

func (s *Server) newMCPToken(ctx context.Context, name string, scopes, sites []string, days *int, confirm bool) (mcpTokenView, string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return mcpTokenView{}, "", &publish.Error{Code: "mcp.token.name_required"}
	case utf8.RuneCountInString(name) > mcpNameMax || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return mcpTokenView{}, "", &publish.Error{Code: "mcp.token.name_too_long", Params: map[string]any{"max": mcpNameMax}}
	}
	wanted := map[string]bool{scopeRead: true}
	for _, sc := range scopes {
		if !slices.Contains(mcpScopes, sc) {
			return mcpTokenView{}, "", &publish.Error{Code: "mcp.token.scope_invalid", Params: map[string]any{"scope": sc}}
		}
		wanted[sc] = true
	}
	var granted []string
	for _, sc := range mcpScopes {
		if wanted[sc] {
			granted = append(granted, sc)
		}
	}
	var expires *int64
	if days != nil {
		if *days < 1 || *days > mcpExpiryMax {
			return mcpTokenView{}, "", &publish.Error{Code: "mcp.token.expiry_invalid", Params: map[string]any{"max": mcpExpiryMax}}
		}
		at := s.nowTime().Add(time.Duration(*days) * 24 * time.Hour).UnixMilli()
		expires = &at
	}
	siteList := []string{}
	for _, id := range sites {
		if slices.Contains(siteList, id) {
			continue
		}
		var one int
		err := s.db.R.QueryRowContext(ctx, `SELECT 1 FROM sites WHERE id = ? AND deleted_at IS NULL`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return mcpTokenView{}, "", &publish.Error{Code: "mcp.token.site_not_found", Params: map[string]any{"site": id}}
		}
		if err != nil {
			return mcpTokenView{}, "", err
		}
		siteList = append(siteList, id)
	}
	idBytes := make([]byte, mcpTokenIDBytes)
	secretBytes := make([]byte, mcpSecretBytes)
	rand.Read(idBytes)
	rand.Read(secretBytes)
	id, secret := hex.EncodeToString(idBytes), hex.EncodeToString(secretBytes)
	hash := sha256.Sum256([]byte(secret))
	sitesJSON, _ := json.Marshal(siteList)
	now := s.nowTime().UnixMilli()
	view := mcpTokenView{ID: id, Name: name, Scopes: granted, Sites: siteList, ConfirmPublish: confirm, CreatedAt: now,
		ExpiresAt: expires, Hint: mcpHint(id), State: "active"}
	err := s.db.Tx(ctx, func(t *sql.Tx) error {
		var count, taken int
		if err := t.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(name = ?), 0) FROM mcp_tokens`, name).Scan(&count, &taken); err != nil {
			return err
		}
		if taken > 0 {
			return &publish.Error{Code: "mcp.token.name_taken"}
		}
		if count >= mcpTokenMax {
			return &publish.Error{Code: "mcp.token.limit", Params: map[string]any{"max": mcpTokenMax}}
		}
		_, err := t.ExecContext(ctx, `INSERT INTO mcp_tokens (id, name, secret_hash, scopes, sites, confirm_publish, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, name, hash[:], strings.Join(granted, ","), string(sitesJSON), confirm, now, expires)
		return err
	})
	if err != nil {
		return mcpTokenView{Scopes: granted, Sites: siteList, ExpiresAt: expires}, "", err
	}
	return view, mcpTokenPrefix + id + "_" + secret, nil
}

func (s *Server) revokeMCPToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("token")
	var name string
	err := s.db.W.QueryRowContext(r.Context(), `DELETE FROM mcp_tokens WHERE id = ? RETURNING name`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		err = &publish.Error{Code: "mcp.token.not_found"}
	}
	s.audited(r, "mcp.token_revoked", "", err, map[string]any{"token": id, "name": name})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

var errMCPToken = errors.New("mcp: invalid token")

// verifyMCPToken checks a bearer token: known, secret right, not expired. A token whose secret
// does not match is refused like an unknown one.
func (s *Server) verifyMCPToken(ctx context.Context, raw, ip string) (*mcpPrincipal, error) {
	rest, ok := strings.CutPrefix(raw, mcpTokenPrefix)
	if !ok {
		return nil, errMCPToken
	}
	id, secret, ok := strings.Cut(rest, "_")
	if !ok || len(id) != 2*mcpTokenIDBytes || len(secret) != 2*mcpSecretBytes {
		return nil, errMCPToken
	}
	var p mcpPrincipal
	var hash []byte
	var scopes, sites string
	var expires, lastUsed *int64
	err := s.db.R.QueryRowContext(ctx, `SELECT id, name, secret_hash, scopes, sites, confirm_publish, expires_at, last_used_at
		FROM mcp_tokens WHERE id = ?`, id).Scan(&p.ID, &p.Name, &hash, &scopes, &sites, &p.ConfirmPublish, &expires, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errMCPToken
	}
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(sum[:], hash) != 1 {
		return nil, errMCPToken
	}
	now := s.nowTime()
	if expires != nil && *expires <= now.UnixMilli() {
		return nil, errMCPToken
	}
	p.Scopes, p.Sites, p.IP = splitScopes(scopes), parseSites(sites), ip
	// Last use is shown in the panel; once a minute is enough and spares the writer.
	if lastUsed == nil || now.Sub(time.UnixMilli(*lastUsed)) >= mcpTouchEvery {
		if _, err := s.db.W.ExecContext(ctx, `UPDATE mcp_tokens SET last_used_at = ?, last_used_ip = ? WHERE id = ?`,
			now.UnixMilli(), ip, p.ID); err != nil {
			s.log.Warn("mcp token last use not stored", "error", err)
		}
	}
	return &p, nil
}
