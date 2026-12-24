package control

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// AI providers of the site agent (ADR-0028, contract 1): added and tested in Settings like the
// mail services. The key is an encrypted secret (re-encrypted by admin rotate-key); the model
// list always comes from the vendor.

func agentKeySecret(id string) string { return "agent.provider." + id + ".key" }

const (
	codeAgentProviderNotFound = "agent.provider_not_found"
	agentModelsTTL            = 10 * time.Minute
	agentCheckTimeout         = 45 * time.Second
)

// agentProviderState is the Server's part for providers: tests point the vendors at fake servers.
type agentProviderState struct {
	mu     sync.Mutex
	base   map[string]string // kind -> vendor URL (tests)
	client *http.Client      // tests
	models map[string]agentModelsEntry
}

type agentModelsEntry struct {
	at     time.Time
	models []provider.Model
}

// agentLimits are the user's own optional limits for one provider; 0 = none.
type agentLimits struct {
	TokensPerDay int64   `json:"tokens_per_day"`
	USDPerDay    float64 `json:"usd_per_day"`
}

// agentPrice is the user's own price for a model, per million tokens in US dollars.
type agentPrice struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
	Date       string  `json:"date"`
}

type agentProviderRow struct {
	ID, Kind, Name, KeyHint string
	Limits                  agentLimits
	Prices                  map[string]agentPrice
	Wires                   map[string]string
	CheckedAt               int64
	CheckCode               string
	CreatedAt, UpdatedAt    int64
}

type agentProviderView struct {
	ID        string                `json:"id"`
	Kind      string                `json:"kind"`
	Name      string                `json:"name"`
	KeyHint   string                `json:"key_hint"`
	State     string                `json:"state"` // unchecked | ok | a provider error code
	CheckedAt int64                 `json:"checked_at"`
	Limits    agentLimits           `json:"limits"`
	Prices    map[string]agentPrice `json:"prices"`
	Wires     map[string]string     `json:"wires"`
	CreatedAt int64                 `json:"created_at"`
	// Today is what the provider used today (business time zone), against the limits.
	Today agentDayUsage `json:"today"`
}

func (p agentProviderRow) view() agentProviderView {
	state := p.CheckCode
	if p.CheckedAt == 0 {
		state = "unchecked"
	}
	return agentProviderView{ID: p.ID, Kind: p.Kind, Name: p.Name, KeyHint: p.KeyHint, State: state,
		CheckedAt: p.CheckedAt, Limits: p.Limits, Prices: p.Prices, Wires: p.Wires, CreatedAt: p.CreatedAt}
}

func (s *Server) agentProviderRoutes() []route {
	return []route{
		{http.MethodGet, "/api/agent/providers", true, s.listAgentProviders},
		{http.MethodPost, "/api/agent/providers", true, s.addAgentProvider},
		{http.MethodPatch, "/api/agent/providers/{id}", true, s.patchAgentProvider},
		{http.MethodDelete, "/api/agent/providers/{id}", true, s.removeAgentProvider},
		{http.MethodPost, "/api/agent/providers/{id}/check", true, s.checkAgentProvider},
		{http.MethodGet, "/api/agent/providers/{id}/models", true, s.agentProviderModels},
		{http.MethodGet, "/api/agent/providers/{id}/quota", true, s.agentProviderQuota},
	}
}

const agentProviderColumns = `id, kind, name, key_hint, limits, prices, wires, last_check_at, last_check_code, created_at, updated_at`

func scanAgentProvider(scan func(...any) error) (agentProviderRow, error) {
	var p agentProviderRow
	var limits, prices, wires string
	if err := scan(&p.ID, &p.Kind, &p.Name, &p.KeyHint, &limits, &prices, &wires, &p.CheckedAt, &p.CheckCode, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(limits), &p.Limits)
	_ = json.Unmarshal([]byte(prices), &p.Prices)
	_ = json.Unmarshal([]byte(wires), &p.Wires)
	if p.Prices == nil {
		p.Prices = map[string]agentPrice{}
	}
	if p.Wires == nil {
		p.Wires = map[string]string{}
	}
	return p, nil
}

func (s *Server) loadAgentProvider(ctx context.Context, id string) (agentProviderRow, error) {
	row := s.db.R.QueryRowContext(ctx, `SELECT `+agentProviderColumns+` FROM agent_providers WHERE id = ?`, id)
	p, err := scanAgentProvider(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errAgentProviderNotFound
	}
	return p, err
}

// errAgentProviderNotFound carries its code to the agent sessions (agentCodeError, api_agent.go).
var errAgentProviderNotFound error = agentCodeError(codeAgentProviderNotFound)

func (s *Server) listAgentProviders(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.QueryContext(r.Context(), `SELECT `+agentProviderColumns+` FROM agent_providers ORDER BY created_at, id`)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	defer rows.Close()
	out := []agentProviderView{}
	for rows.Next() {
		p, err := scanAgentProvider(rows.Scan)
		if err != nil {
			s.writeInternal(w, r, err)
			return
		}
		out = append(out, p.view())
	}
	if err := rows.Err(); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	rows.Close()
	for i := range out {
		if out[i].Today, err = s.agentUsageToday(r.Context(), out[i].ID); err != nil {
			s.writeInternal(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": out})
}

// agentKindNames are the vendors' own names, used when a provider is added without one.
var agentKindNames = map[string]string{provider.KindAnthropic: "Anthropic", provider.KindOpenAI: "OpenAI", provider.KindOpenCode: "OpenCode Go"}

func validAgentName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 60 && !strings.ContainsAny(name, "\r\n\t")
}

// freeAgentProviderName returns base, or "base 2", "base 3", … when that name is taken.
func freeAgentProviderName(ctx context.Context, tx *sql.Tx, base string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM agent_providers`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	taken := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return "", err
		}
		taken[n] = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	name := base
	for i := 2; taken[name]; i++ {
		name = base + " " + strconv.Itoa(i)
	}
	return name, nil
}

func validAgentKey(key string) bool {
	return len(key) >= 8 && len(key) <= 500 && !strings.ContainsAny(key, " \t\r\n")
}

func (s *Server) addAgentProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Key = strings.TrimSpace(in.Key)
	details := map[string]any{"kind": in.Kind, "name": in.Name}
	switch {
	case in.Kind != provider.KindAnthropic && in.Kind != provider.KindOpenAI && in.Kind != provider.KindOpenCode:
		writeError(w, http.StatusUnprocessableEntity, "agent.provider_kind_invalid", nil)
		return
	case in.Name != "" && !validAgentName(in.Name):
		writeError(w, http.StatusUnprocessableEntity, "agent.provider_name_invalid", nil)
		return
	case !validAgentKey(in.Key):
		writeError(w, http.StatusUnprocessableEntity, "agent.provider_key_invalid", nil)
		return
	}
	ctx := r.Context()
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id := "ap_" + hex.EncodeToString(b)
	now := time.Now().UnixMilli()
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if in.Name == "" {
			// The vendor is the name; a second account of the same vendor is numbered.
			name, err := freeAgentProviderName(ctx, tx, agentKindNames[in.Kind])
			if err != nil {
				return err
			}
			in.Name, details["name"] = name, name
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_providers (id, kind, name, key_hint, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)`, id, in.Kind, in.Name, secrets.Hint(in.Key), now, now); err != nil {
			return err
		}
		return s.secrets.SetTx(ctx, tx, agentKeySecret(id), in.Key)
	})
	s.audited(r, "agent.provider_added", id, err, details)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	p, err := s.loadAgentProvider(ctx, id)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, p.view())
}

func validPrice(p agentPrice) bool {
	for _, v := range []float64{p.Input, p.Output, p.CacheRead, p.CacheWrite} {
		if v < 0 || v > 10000 || math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return len(p.Date) <= 10
}

func (s *Server) patchAgentProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   *string                `json:"name"`
		Key    *string                `json:"key"`
		Limits *agentLimits           `json:"limits"`
		Prices *map[string]agentPrice `json:"prices"`
		Wires  *map[string]string     `json:"wires"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := s.loadAgentProvider(ctx, id)
	if errors.Is(err, errAgentProviderNotFound) {
		writeError(w, http.StatusNotFound, codeAgentProviderNotFound, nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	details := map[string]any{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if !validAgentName(name) {
			writeError(w, http.StatusUnprocessableEntity, "agent.provider_name_invalid", nil)
			return
		}
		p.Name, details["name"] = name, name
	}
	key := ""
	if in.Key != nil {
		key = strings.TrimSpace(*in.Key)
		if !validAgentKey(key) {
			writeError(w, http.StatusUnprocessableEntity, "agent.provider_key_invalid", nil)
			return
		}
		p.KeyHint, p.CheckedAt, p.CheckCode = secrets.Hint(key), 0, ""
		details["key"] = "changed"
	}
	if in.Limits != nil {
		l := *in.Limits
		if l.TokensPerDay < 0 || l.USDPerDay < 0 || math.IsNaN(l.USDPerDay) || math.IsInf(l.USDPerDay, 0) {
			writeError(w, http.StatusUnprocessableEntity, "agent.provider_limits_invalid", nil)
			return
		}
		p.Limits, details["limits"] = l, l
	}
	if in.Prices != nil {
		if len(*in.Prices) > 500 {
			writeError(w, http.StatusUnprocessableEntity, "agent.provider_price_invalid", nil)
			return
		}
		for model, price := range *in.Prices {
			if model == "" || len(model) > 200 || !validPrice(price) {
				writeError(w, http.StatusUnprocessableEntity, "agent.provider_price_invalid", nil)
				return
			}
		}
		p.Prices, details["prices"] = *in.Prices, len(*in.Prices)
	}
	if in.Wires != nil {
		if p.Kind != provider.KindOpenCode && len(*in.Wires) > 0 {
			writeError(w, http.StatusUnprocessableEntity, "agent.provider_wire_invalid", nil)
			return
		}
		for model, wire := range *in.Wires {
			if model == "" || len(model) > 200 || !provider.ValidWire(wire) {
				writeError(w, http.StatusUnprocessableEntity, "agent.provider_wire_invalid", nil)
				return
			}
		}
		p.Wires, details["wires"] = *in.Wires, *in.Wires
	}
	if p.Prices == nil {
		p.Prices = map[string]agentPrice{}
	}
	if p.Wires == nil {
		p.Wires = map[string]string{}
	}
	limits, _ := json.Marshal(p.Limits)
	prices, _ := json.Marshal(p.Prices)
	wires, _ := json.Marshal(p.Wires)
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE agent_providers SET name = ?, key_hint = ?, limits = ?, prices = ?, wires = ?,
			last_check_at = ?, last_check_code = ?, updated_at = ? WHERE id = ?`,
			p.Name, p.KeyHint, string(limits), string(prices), string(wires), p.CheckedAt, p.CheckCode, time.Now().UnixMilli(), id); err != nil {
			return err
		}
		if key != "" {
			return s.secrets.SetTx(ctx, tx, agentKeySecret(id), key)
		}
		return nil
	})
	s.audited(r, "agent.provider_changed", id, err, details)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.forgetAgentModels(id)
	p, err = s.loadAgentProvider(ctx, id)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p.view())
}

func (s *Server) removeAgentProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	var gone bool
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM agent_providers WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			gone = true
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_provider_usage WHERE provider_id = ?`, id); err != nil {
			return err
		}
		return s.secrets.DeleteTx(ctx, tx, agentKeySecret(id))
	})
	if gone {
		writeError(w, http.StatusNotFound, codeAgentProviderNotFound, nil)
		return
	}
	s.audited(r, "agent.provider_removed", id, err, nil)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.forgetAgentModels(id)
	w.WriteHeader(http.StatusNoContent)
}

// agentProvider builds the provider with its key for the agent's sessions. A model's price set
// by the user replaces the table's estimate in Usage (CostSource "user"); a cost the vendor
// reports is kept as it is.
func (s *Server) agentProvider(ctx context.Context, id string) (provider.Provider, error) {
	return s.buildAgentProvider(ctx, id, nil)
}

func (s *Server) buildAgentProvider(ctx context.Context, id string, hc *http.Client) (provider.Provider, error) {
	p, err := s.loadAgentProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	key, err := s.secrets.Get(ctx, agentKeySecret(id))
	if err != nil {
		return nil, err
	}
	s.agentProv.mu.Lock()
	base := s.agentProv.base[p.Kind]
	if hc == nil {
		hc = s.agentProv.client
	}
	s.agentProv.mu.Unlock()
	vp, err := provider.New(p.Kind, p.ID, key, provider.Options{Base: base, HTTP: hc, Wires: p.Wires})
	if err != nil {
		return nil, err
	}
	return &pricedProvider{Provider: vp, prices: p.Prices, limits: p.Limits, s: s}, nil
}

// pricedProvider applies the user's own model prices and daily limits: before every model call the
// day's usage is checked against the limits, after it the call's usage is added.
type pricedProvider struct {
	provider.Provider
	prices map[string]agentPrice
	limits agentLimits
	s      *Server
}

func (p *pricedProvider) userPrice(model string) *provider.Price {
	up, ok := p.prices[model]
	if !ok {
		return nil
	}
	return &provider.Price{Input: up.Input, Output: up.Output, CacheRead: up.CacheRead, CacheWrite: up.CacheWrite,
		Source: provider.PriceUser, Date: up.Date}
}

func (p *pricedProvider) Stream(ctx context.Context, req provider.Request, emit func(provider.Event)) (provider.Result, error) {
	if err := p.s.checkAgentDailyLimit(ctx, p.ID(), p.limits); err != nil {
		return provider.Result{}, err
	}
	res, err := p.Provider.Stream(ctx, req, emit)
	// A failed or stopped call counts too, with what the vendor reported until then.
	u := res.Usage
	if u.Input+u.Output+u.CacheRead+u.CacheWrite == 0 {
		return res, err
	}
	if up := p.userPrice(req.Model); up != nil && res.Usage.CostSource != provider.PriceAPI {
		res.Usage.Cost = nil
		provider.Estimate(&res.Usage, req.Model, up)
	}
	p.s.addAgentUsage(context.WithoutCancel(ctx), p.ID(), res.Usage)
	return res, err
}

// agentUsageDay is today's date in the business time zone.
func (s *Server) agentUsageDay() string {
	loc := s.cfg.Location
	if loc == nil {
		loc = time.UTC
	}
	return time.Now().In(loc).Format("2006-01-02")
}

type agentDayUsage struct {
	Tokens        int64   `json:"tokens"`
	USD           float64 `json:"usd"`
	UnpricedCalls int64   `json:"unpriced_calls"`
}

func (s *Server) agentUsageToday(ctx context.Context, id string) (agentDayUsage, error) {
	var u agentDayUsage
	err := s.db.R.QueryRowContext(ctx, `SELECT tokens, usd, unpriced_calls FROM agent_provider_usage WHERE provider_id = ? AND day = ?`,
		id, s.agentUsageDay()).Scan(&u.Tokens, &u.USD, &u.UnpricedCalls)
	if errors.Is(err, sql.ErrNoRows) {
		return agentDayUsage{}, nil
	}
	return u, err
}

// checkAgentDailyLimit refuses a model call once the day's tokens or money reached the user's
// limit. Money counts the vendor's reported cost or, where the vendor reports none, the estimate
// from the user's or the table's price; calls without any price do not count in money.
func (s *Server) checkAgentDailyLimit(ctx context.Context, id string, l agentLimits) error {
	if l.TokensPerDay <= 0 && l.USDPerDay <= 0 {
		return nil
	}
	u, err := s.agentUsageToday(ctx, id)
	if err != nil {
		return err
	}
	if l.TokensPerDay > 0 && u.Tokens >= l.TokensPerDay {
		return &provider.Error{Code: provider.CodeDailyLimit, Detail: "tokens per day reached"}
	}
	if l.USDPerDay > 0 && u.USD >= l.USDPerDay {
		return &provider.Error{Code: provider.CodeDailyLimit, Detail: "money per day reached"}
	}
	return nil
}

func (s *Server) addAgentUsage(ctx context.Context, id string, u provider.Usage) {
	tokens := int64(u.Input + u.Output + u.CacheRead + u.CacheWrite)
	usd, unpriced := 0.0, 0
	if u.Cost != nil {
		usd = *u.Cost
	} else {
		unpriced = 1
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO agent_provider_usage (provider_id, day, tokens, usd, unpriced_calls) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (provider_id, day) DO UPDATE SET tokens = tokens + excluded.tokens, usd = usd + excluded.usd,
		unpriced_calls = unpriced_calls + excluded.unpriced_calls`, id, s.agentUsageDay(), tokens, usd, unpriced)
	if err != nil {
		s.log.Warn("agent usage not recorded", "provider", id, "error", err)
	}
}

func (p *pricedProvider) Models(ctx context.Context) ([]provider.Model, error) {
	models, err := p.Provider.Models(ctx)
	if err != nil {
		return nil, err
	}
	for i := range models {
		if up := p.userPrice(models[i].ID); up != nil {
			models[i].Price = up
		}
	}
	return models, nil
}

// checkAgentProvider runs Test connection. In development mode with ZEROSTACK_AGENT_SHAPES set,
// it also lists the models, reads the quota and sends one tiny request (to the given model or the
// first tool-capable one), and the shape of every answer is written to that folder.
func (s *Server) checkAgentProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model string `json:"model"`
	}
	if r.ContentLength > 0 && !readJSON(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), agentCheckTimeout)
	defer cancel()
	id := r.PathValue("id")
	row, err := s.loadAgentProvider(ctx, id)
	if errors.Is(err, errAgentProviderNotFound) {
		writeError(w, http.StatusNotFound, codeAgentProviderNotFound, nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var hc *http.Client
	if s.cfg.DevMode && s.cfg.AgentShapes != "" {
		hc = provider.HTTPClient()
		hc.Transport = provider.ShapeRecorder(s.cfg.AgentShapes, row.Kind, hc.Transport)
	}
	p, err := s.buildAgentProvider(ctx, id, hc)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	checkErr := p.Check(ctx)
	if checkErr != nil {
		s.log.Warn("agent provider check failed", "provider", id, "kind", row.Kind, "error", checkErr)
	}
	if hc != nil {
		s.probeAgentShapes(ctx, p, in.Model)
	}
	state := "ok"
	if checkErr != nil {
		state = provider.CodeOf(checkErr)
	}
	now := time.Now().UnixMilli()
	_, err = s.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE agent_providers SET last_check_at = ?, last_check_code = ? WHERE id = ?`, now, state, id)
	s.audited(r, "agent.provider_checked", id, err, map[string]any{"state": state})
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": state, "checked_at": now})
}

// probeAgentShapes exercises the adapter once for the shape recorder (development only).
func (s *Server) probeAgentShapes(ctx context.Context, p provider.Provider, model string) {
	models, err := p.Models(ctx)
	if err != nil {
		s.log.Info("agent shapes: models", "error", err)
	}
	if _, err := p.Quota(ctx); err != nil && !errors.Is(err, provider.ErrNotProvided) {
		s.log.Info("agent shapes: quota", "error", err)
	}
	if model == "" {
		model = probeModel(models)
	}
	if model == "" {
		return
	}
	req := provider.Request{Model: model, MaxTokens: 64, SessionID: "zerostack-shape-check",
		System: "Answer with one word.",
		Tools: []provider.Tool{{Name: "noop", Description: "Does nothing.",
			Schema: json.RawMessage(`{"type":"object","properties":{"word":{"type":"string"}}}`)}},
		Messages: []provider.Message{{Role: provider.RoleUser, Parts: []provider.Part{{Type: provider.PartText, Text: "Say OK."}}}}}
	if _, err := p.Stream(ctx, req, func(provider.Event) {}); err != nil {
		s.log.Info("agent shapes: stream", "model", model, "error", err)
	}
}

// probeModel picks a small, cheap chat model for the shape check: one with tools whose name marks
// it as small (mini, haiku, flash, nano, lite), else the first one with tools.
func probeModel(models []provider.Model) string {
	first := ""
	for _, m := range models {
		if !m.Tools {
			continue
		}
		if first == "" {
			first = m.ID
		}
		id := strings.ToLower(m.ID)
		for _, small := range []string{"mini", "haiku", "flash", "nano", "lite"} {
			if strings.Contains(id, small) {
				return m.ID
			}
		}
	}
	return first
}

func (s *Server) forgetAgentModels(id string) {
	s.agentProv.mu.Lock()
	delete(s.agentProv.models, id)
	s.agentProv.mu.Unlock()
}

type agentModelView struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Context   int             `json:"context"`
	MaxOutput int             `json:"max_output"`
	Tools     bool            `json:"tools"`
	Reasoning bool            `json:"reasoning"`
	Images    bool            `json:"images"`
	Wire      string          `json:"wire"`
	Price     *agentPriceView `json:"price"`
}

type agentPriceView struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
	Source     string  `json:"source"`
	Date       string  `json:"date"`
}

func (s *Server) agentProviderModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	s.agentProv.mu.Lock()
	cached, ok := s.agentProv.models[id]
	s.agentProv.mu.Unlock()
	if !ok || time.Since(cached.at) > agentModelsTTL || r.URL.Query().Get("fresh") == "1" {
		p, err := s.agentProvider(ctx, id)
		if errors.Is(err, errAgentProviderNotFound) {
			writeError(w, http.StatusNotFound, codeAgentProviderNotFound, nil)
			return
		} else if err != nil {
			s.writeInternal(w, r, err)
			return
		}
		models, err := p.Models(ctx)
		if err != nil {
			s.writeAgentProviderError(w, r, id, err)
			return
		}
		cached = agentModelsEntry{at: time.Now(), models: models}
		s.agentProv.mu.Lock()
		if s.agentProv.models == nil {
			s.agentProv.models = map[string]agentModelsEntry{}
		}
		s.agentProv.models[id] = cached
		s.agentProv.mu.Unlock()
	}
	out := make([]agentModelView, 0, len(cached.models))
	for _, m := range cached.models {
		v := agentModelView{ID: m.ID, Name: m.Name, Context: m.Context, MaxOutput: m.MaxOutput, Tools: m.Tools,
			Reasoning: m.Reasoning, Images: m.Images, Wire: m.Wire}
		if p := m.Price; p != nil {
			v.Price = &agentPriceView{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheWrite: p.CacheWrite, Source: p.Source, Date: p.Date}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": out, "listed_at": cached.at.UnixMilli()})
}

func (s *Server) agentProviderQuota(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	p, err := s.agentProvider(ctx, id)
	if errors.Is(err, errAgentProviderNotFound) {
		writeError(w, http.StatusNotFound, codeAgentProviderNotFound, nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	meters, err := p.Quota(ctx)
	if errors.Is(err, provider.ErrNotProvided) {
		writeJSON(w, http.StatusOK, map[string]any{"provided": false})
		return
	}
	if err != nil {
		s.writeAgentProviderError(w, r, id, err)
		return
	}
	type meterView struct {
		Name     string  `json:"name"`
		Status   string  `json:"status"`
		Percent  float64 `json:"percent"`
		ResetsAt int64   `json:"resets_at"`
	}
	out := make([]meterView, 0, len(meters))
	for _, m := range meters {
		out = append(out, meterView{Name: m.Name, Status: m.Status, Percent: m.Percent, ResetsAt: m.ResetsAt.UnixMilli()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"provided": true, "meters": out})
}

// writeAgentProviderError answers a failed vendor call with 502 and the provider's error code;
// the vendor's own text goes to the log only.
func (s *Server) writeAgentProviderError(w http.ResponseWriter, r *http.Request, id string, err error) {
	code := provider.CodeOf(err)
	s.log.Warn("agent provider call failed", "provider", id, "path", r.URL.Path, "error", err)
	if code == provider.CodeCanceled {
		writeError(w, http.StatusRequestTimeout, "request.cancelled", nil)
		return
	}
	writeError(w, http.StatusBadGateway, "agent."+code, nil)
}
