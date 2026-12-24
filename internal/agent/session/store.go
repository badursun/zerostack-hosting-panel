package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Errors the panel maps to its own codes.
var (
	ErrNotFound = errors.New("agent session not found")
	ErrBusy     = errors.New("agent session is busy") // a turn runs in this session
	ErrFull     = errors.New("too many agent turns are running")
	ErrEmpty    = errors.New("empty message")
)

// Session states.
const (
	StateIdle        = "idle"
	StateRunning     = "running"
	StateStopping    = "stopping"
	StateInterrupted = "interrupted"
	StateFailed      = "failed"
)

// Session is one conversation about one site.
type Session struct {
	ID        string `json:"id"`
	SiteID    string `json:"site_id"`
	Provider  string `json:"provider_id"`
	Model     string `json:"model"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Turn      int    `json:"turn"`
	DraftID   string `json:"draft_id"`
	Usage     Usage  `json:"usage"`
	Error     string `json:"error"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Running reports whether a turn is in progress.
func (s Session) Running() bool { return s.State == StateRunning || s.State == StateStopping }

// Event is one stored stream part.
type Event struct {
	ID   int64
	Turn int
	Part json.RawMessage
}

const sessionCols = `id, site_id, provider_id, model, title, state, turn, draft_id, usage, error, created_at, updated_at`

type rowScanner interface{ Scan(...any) error }

func scanSession(row rowScanner) (Session, error) {
	var s Session
	var usage string
	err := row.Scan(&s.ID, &s.SiteID, &s.Provider, &s.Model, &s.Title, &s.State, &s.Turn, &s.DraftID, &usage, &s.Error, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal([]byte(usage), &s.Usage)
	return s, nil
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Create opens a new session for a site.
func (r *Runtime) Create(ctx context.Context, siteID, provider, model string) (Session, error) {
	now := r.now().UnixMilli()
	s := Session{ID: newID(), SiteID: siteID, Provider: provider, Model: model, State: StateIdle, CreatedAt: now, UpdatedAt: now}
	_, err := r.db.W.ExecContext(ctx, `INSERT INTO agent_sessions (id, site_id, provider_id, model, state, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, s.ID, siteID, provider, model, StateIdle, now, now)
	return s, err
}

// Get returns one session.
func (r *Runtime) Get(ctx context.Context, id string) (Session, error) {
	return scanSession(r.db.R.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM agent_sessions WHERE id = ?`, id))
}

// List returns sessions, newest first.
func (r *Runtime) List(ctx context.Context, limit int) ([]Session, error) {
	rows, err := r.db.R.QueryContext(ctx, `SELECT `+sessionCols+` FROM agent_sessions ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SetModel changes the provider and model used from the next turn on.
func (r *Runtime) SetModel(ctx context.Context, id, provider, model string) error {
	res, err := r.db.W.ExecContext(ctx, `UPDATE agent_sessions SET provider_id = ?, model = ?, updated_at = ? WHERE id = ?`,
		provider, model, r.now().UnixMilli(), id)
	return affected(res, err)
}

// Delete removes a session with its messages, events and uploads. A running session must be
// stopped first.
func (r *Runtime) Delete(ctx context.Context, id string) error {
	res, err := r.db.W.ExecContext(ctx, `DELETE FROM agent_sessions WHERE id = ? AND state NOT IN (?, ?)`, id, StateRunning, StateStopping)
	if err := affected(res, err); errors.Is(err, ErrNotFound) {
		if _, gerr := r.Get(ctx, id); gerr == nil {
			return ErrBusy
		}
		return ErrNotFound
	} else if err != nil {
		return err
	}
	r.notify(id)
	return nil
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Messages returns the transcript in order.
func (r *Runtime) Messages(ctx context.Context, id string) ([]StoredMessage, error) {
	rows, err := r.db.R.QueryContext(ctx, `SELECT seq, turn, role, parts, raw, usage FROM agent_messages WHERE session_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredMessage
	for rows.Next() {
		var m StoredMessage
		var parts, usage string
		var raw []byte
		if err := rows.Scan(&m.Seq, &m.Turn, &m.Role, &parts, &raw, &usage); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(parts), &m.Parts); err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			var stored storedRaw
			if err := json.Unmarshal(raw, &stored); err != nil {
				return nil, err
			}
			m.Raw, m.Wire = stored.Items, stored.Wire
		}
		_ = json.Unmarshal([]byte(usage), &m.Usage)
		out = append(out, m)
	}
	return out, rows.Err()
}

// storedRaw is the raw column: provider items with the wire format they belong to.
type storedRaw struct {
	Wire  string            `json:"wire"`
	Items []json.RawMessage `json:"items"`
}

// StoredMessage is a transcript row.
type StoredMessage struct {
	Message
	Seq   int
	Turn  int
	Usage Usage
}

func (r *Runtime) addMessage(ctx context.Context, id string, turn int, m Message, u Usage) error {
	parts, err := json.Marshal(m.Parts)
	if err != nil {
		return err
	}
	var raw []byte
	if len(m.Raw) > 0 {
		if raw, err = json.Marshal(storedRaw{Wire: m.Wire, Items: m.Raw}); err != nil {
			return err
		}
	}
	usage, _ := json.Marshal(u)
	_, err = r.db.W.ExecContext(ctx, `INSERT INTO agent_messages (session_id, seq, turn, role, parts, raw, usage, created_at)
		VALUES (?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM agent_messages WHERE session_id = ?), ?, ?, ?, ?, ?, ?)`,
		id, id, turn, m.Role, string(parts), raw, string(usage), r.now().UnixMilli())
	return err
}

// Events returns stored parts after an event id, oldest first.
func (r *Runtime) Events(ctx context.Context, id string, after int64, limit int) ([]Event, error) {
	rows, err := r.db.R.QueryContext(ctx, `SELECT id, turn, part FROM agent_events WHERE session_id = ? AND id > ? ORDER BY id LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var part string
		if err := rows.Scan(&e.ID, &e.Turn, &part); err != nil {
			return nil, err
		}
		e.Part = json.RawMessage(part)
		out = append(out, e)
	}
	return out, rows.Err()
}

// LastEvent is the newest event id of a session (0 when none).
func (r *Runtime) LastEvent(ctx context.Context, id string) (int64, error) {
	var last int64
	err := r.db.R.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM agent_events WHERE session_id = ?`, id).Scan(&last)
	return last, err
}

// TurnStart is the event id just before the first event of a turn. When the turn has stored
// nothing yet, it is the newest event id, so a stream starts with what comes next. The newest id
// is read first: an event stored in between is then found as the turn's first.
func (r *Runtime) TurnStart(ctx context.Context, id string, turn int) (int64, error) {
	last, err := r.LastEvent(ctx, id)
	if err != nil {
		return 0, err
	}
	var first sql.NullInt64
	if err := r.db.R.QueryRowContext(ctx, `SELECT MIN(id) FROM agent_events WHERE session_id = ? AND turn = ?`, id, turn).Scan(&first); err != nil {
		return 0, err
	}
	if first.Valid {
		return first.Int64 - 1, nil
	}
	return last, nil
}

func (r *Runtime) addEvent(ctx context.Context, id string, turn int, part map[string]any) {
	b, err := json.Marshal(part)
	if err == nil {
		_, err = r.db.W.ExecContext(ctx, `INSERT INTO agent_events (session_id, turn, part, created_at) VALUES (?, ?, ?, ?)`,
			id, turn, string(b), r.now().UnixMilli())
	}
	if err != nil {
		r.log.Error("cannot store an agent event", "session", id, "error", err)
	}
	r.notify(id)
}

func title(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= 60 {
		return text
	}
	return string([]rune(text)[:59]) + "…"
}

// AddNote puts something the panel did into the conversation: the model reads it at its next
// turn, and an open chat shows it as a short line. A running session gets no note (the caller
// refuses to change the draft while a turn runs).
func (r *Runtime) AddNote(ctx context.Context, id string, note Note) error {
	s, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := r.addMessage(ctx, id, s.Turn, Message{Role: "user", Parts: []Part{{Note: &note}}}, Usage{}); err != nil {
		return err
	}
	list, err := r.Messages(ctx, id)
	if err != nil || len(list) == 0 {
		return err
	}
	ui := UIMessages(id, list[len(list)-1:])
	if len(ui) == 1 {
		r.addEvent(ctx, id, s.Turn, map[string]any{"type": "data-zs-note", "data": ui[0]})
	}
	return nil
}
