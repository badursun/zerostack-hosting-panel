package control

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// KeyBackupSettingKey holds the ID of the secret key the administrator confirmed to have copied
// to a safe place. A key rotation removes it, so the new key is asked for again.
const KeyBackupSettingKey = "secret_key_backup_confirmed"

func (s *Server) keyBackupRoutes() []route {
	return []route{
		{http.MethodGet, "/api/key-backup", true, s.getKeyBackup},
		{http.MethodPost, "/api/key-backup", true, s.confirmKeyBackup},
	}
}

type keyBackupView struct {
	KeyID     string `json:"key_id"`
	Confirmed bool   `json:"confirmed"`
	// OtherKey names the stored secrets saved under another key: they read as not set and
	// have to be entered again.
	OtherKey []string `json:"other_key"`
}

func (s *Server) keyBackup(r *http.Request) (keyBackupView, error) {
	id := secrets.KeyID(s.key)
	var confirmed string
	err := s.db.R.QueryRowContext(r.Context(), `SELECT value FROM settings WHERE key = ?`, KeyBackupSettingKey).Scan(&confirmed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return keyBackupView{}, err
	}
	lost, err := s.secrets.Unreadable(r.Context())
	if err != nil {
		return keyBackupView{}, err
	}
	names := []string{}
	for _, u := range lost {
		names = append(names, u.Name)
	}
	return keyBackupView{KeyID: id, Confirmed: confirmed == id, OtherKey: names}, nil
}

// getKeyBackup says which key the installation uses and whether its copy was confirmed.
func (s *Server) getKeyBackup(w http.ResponseWriter, r *http.Request) {
	v, err := s.keyBackup(r)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// confirmKeyBackup records that the key with the given ID was copied to a safe place. The ID
// must be the configured key's, so a confirmation shown for an older key does not count.
func (s *Server) confirmKeyBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		KeyID string `json:"key_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	id := secrets.KeyID(s.key)
	if in.KeyID != id {
		writeError(w, http.StatusConflict, "key_backup.other_key", nil)
		return
	}
	_, err := s.db.W.ExecContext(r.Context(), `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, KeyBackupSettingKey, id, s.now().UnixMilli())
	s.audited(r, "secrets.key_backup_confirmed", "", err, map[string]any{"key_id": id})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	v, err := s.keyBackup(r)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
