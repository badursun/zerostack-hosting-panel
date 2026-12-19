package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// Errors returned by the store.
var (
	ErrNoAdmin         = errors.New("no administrator has been created")
	ErrAdminExists     = errors.New("an administrator already exists")
	ErrBadCredentials  = errors.New("invalid username or password")
	ErrSessionInvalid  = errors.New("session invalid or expired")
	ErrInvalidUsername = errors.New("username must be 3–64 letters, digits, dots, dashes or underscores")
)

// Admin is the single administrator.
type Admin struct {
	Username          string
	PasswordChangedAt time.Time
}

// Session is an authenticated session.
type Session struct {
	IDHash    []byte
	CreatedAt time.Time
	LastSeen  time.Time
	ExpiresAt time.Time
	IP        string
	UserAgent string
	Current   bool
}

// Store persists the administrator and sessions.
type Store struct {
	w, r    *sql.DB
	csrfKey []byte
	Params  Params
	IdleTTL time.Duration
	MaxTTL  time.Duration
	now     func() time.Time
}

// NewStore creates a store. csrfKey must be a dedicated derived key.
func NewStore(w, r *sql.DB, csrfKey []byte, idle, max time.Duration) *Store {
	return &Store{w: w, r: r, csrfKey: csrfKey, Params: DefaultParams, IdleTTL: idle, MaxTTL: max, now: time.Now}
}

// ValidUsername checks the username format.
func ValidUsername(u string) bool {
	if len(u) < 3 || len(u) > 64 {
		return false
	}
	for _, c := range u {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-", c)) {
			return false
		}
	}
	return true
}

// HasAdmin reports whether the administrator exists.
func (s *Store) HasAdmin(ctx context.Context) (bool, error) {
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT count(*) FROM admin`).Scan(&n)
	return n > 0, err
}

// CreateAdmin creates the single administrator; it fails if one exists.
func (s *Store) CreateAdmin(ctx context.Context, username, password string) error {
	if !ValidUsername(username) {
		return ErrInvalidUsername
	}
	if err := CheckPasswordPolicy(password); err != nil {
		return err
	}
	hash := HashPassword(password, s.Params)
	now := s.now().UnixMilli()
	_, err := s.w.ExecContext(ctx, `INSERT INTO admin (id, username, password_hash, password_changed_at, created_at) VALUES (1, ?, ?, ?, ?)`,
		username, hash, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrAdminExists
	}
	return err
}

// SetPassword replaces the password and ends every session.
func (s *Store) SetPassword(ctx context.Context, password string) error {
	if err := CheckPasswordPolicy(password); err != nil {
		return err
	}
	hash := HashPassword(password, s.Params)
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE admin SET password_hash = ?, password_changed_at = ? WHERE id = 1`, hash, s.now().UnixMilli())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoAdmin
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return err
	}
	return tx.Commit()
}

// GetAdmin returns the administrator.
func (s *Store) GetAdmin(ctx context.Context) (Admin, error) {
	var a Admin
	var changed int64
	err := s.r.QueryRowContext(ctx, `SELECT username, password_changed_at FROM admin WHERE id = 1`).Scan(&a.Username, &changed)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNoAdmin
	}
	a.PasswordChangedAt = time.UnixMilli(changed).UTC()
	return a, err
}

// Authenticate checks credentials in constant time with respect to the username.
func (s *Store) Authenticate(ctx context.Context, username, password string) error {
	if len(password) > MaxPasswordLength {
		return ErrBadCredentials
	}
	var stored, hash string
	err := s.r.QueryRowContext(ctx, `SELECT username, password_hash FROM admin WHERE id = 1`).Scan(&stored, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	userOK := err == nil && subtle.ConstantTimeCompare([]byte(stored), []byte(username)) == 1
	if !userOK {
		hash = dummyHash
	}
	ok, rehash, verr := VerifyPassword(password, hash, s.Params)
	if verr != nil {
		return verr
	}
	if !ok || !userOK {
		return ErrBadCredentials
	}
	if rehash {
		_, _ = s.w.ExecContext(ctx, `UPDATE admin SET password_hash = ? WHERE id = 1`, HashPassword(password, s.Params))
	}
	return nil
}

func hashID(id string) []byte {
	sum := sha256.Sum256([]byte(id))
	return sum[:]
}

// NewSession creates a session and returns its secret ID (for the cookie).
func (s *Store) NewSession(ctx context.Context, ip, userAgent string) (string, error) {
	raw := make([]byte, 32)
	rand.Read(raw)
	id := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}
	_, err := s.w.ExecContext(ctx, `INSERT INTO sessions (id_hash, created_at, last_seen_at, expires_at, ip, user_agent) VALUES (?, ?, ?, ?, ?, ?)`,
		hashID(id), now.UnixMilli(), now.UnixMilli(), now.Add(s.MaxTTL).UnixMilli(), ip, userAgent)
	return id, err
}

// Touch validates a session ID, enforcing idle and absolute timeouts, and refreshes its
// last-seen time (at most once a minute, to avoid a write per request).
func (s *Store) Touch(ctx context.Context, id string) error {
	if id == "" || len(id) > 128 {
		return ErrSessionInvalid
	}
	h := hashID(id)
	var last, expires int64
	err := s.r.QueryRowContext(ctx, `SELECT last_seen_at, expires_at FROM sessions WHERE id_hash = ?`, h).Scan(&last, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSessionInvalid
	}
	if err != nil {
		return err
	}
	now := s.now()
	if now.UnixMilli() >= expires || now.Sub(time.UnixMilli(last)) >= s.IdleTTL {
		_, _ = s.w.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, h)
		return ErrSessionInvalid
	}
	if now.Sub(time.UnixMilli(last)) > time.Minute {
		// A failed freshness update (for example a full disk) must not invalidate a session
		// that was just read as valid; the user still needs to reach the panel to free space.
		_, _ = s.w.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, now.UnixMilli(), h)
	}
	return nil
}

// EndSession deletes one session.
func (s *Store) EndSession(ctx context.Context, id string) error {
	_, err := s.w.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, hashID(id))
	return err
}

// EndOtherSessions deletes every session except id.
func (s *Store) EndOtherSessions(ctx context.Context, id string) (int64, error) {
	res, err := s.w.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash != ?`, hashID(id))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Sessions lists active sessions, marking the current one.
func (s *Store) Sessions(ctx context.Context, currentID string) ([]Session, error) {
	cur := hashID(currentID)
	rows, err := s.r.QueryContext(ctx, `SELECT id_hash, created_at, last_seen_at, expires_at, ip, user_agent FROM sessions WHERE expires_at > ? ORDER BY last_seen_at DESC`, s.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		var c, l, e int64
		if err := rows.Scan(&x.IDHash, &c, &l, &e, &x.IP, &x.UserAgent); err != nil {
			return nil, err
		}
		x.CreatedAt, x.LastSeen, x.ExpiresAt = time.UnixMilli(c).UTC(), time.UnixMilli(l).UTC(), time.UnixMilli(e).UTC()
		x.Current = subtle.ConstantTimeCompare(x.IDHash, cur) == 1
		out = append(out, x)
	}
	return out, rows.Err()
}

// PruneSessions removes expired and idle sessions.
func (s *Store) PruneSessions(ctx context.Context) (int64, error) {
	now := s.now()
	res, err := s.w.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR last_seen_at <= ?`,
		now.UnixMilli(), now.Add(-s.IdleTTL).UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CSRFToken returns the CSRF token bound to a session ID.
func (s *Store) CSRFToken(sessionID string) string {
	m := hmac.New(sha256.New, s.csrfKey)
	m.Write([]byte(sessionID))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// CheckCSRF verifies a token for a session in constant time.
func (s *Store) CheckCSRF(sessionID, token string) bool {
	return token != "" && hmac.Equal([]byte(s.CSRFToken(sessionID)), []byte(token))
}
