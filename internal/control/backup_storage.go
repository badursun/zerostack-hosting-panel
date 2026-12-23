package control

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// storageSettings is where backups go. It comes from the environment or, if that is empty,
// from the panel (the secret key then lives in the encrypted secrets table).
type storageSettings struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key,omitempty"`
}

const (
	storageSetting = "backup_storage"
	storageSecret  = "backup.s3.secret"
)

// BackupStore builds the storage client from the environment's configuration.
func BackupStore(cfg *config.Config) *backup.S3 {
	return storageSettings{cfg.S3Endpoint, cfg.S3Region, cfg.S3Bucket, cfg.S3Prefix, cfg.S3AccessKey, cfg.S3SecretKey.Reveal()}.client()
}

func (st storageSettings) client() *backup.S3 {
	return &backup.S3{Endpoint: st.Endpoint, Region: st.Region, Bucket: st.Bucket, AccessKey: st.AccessKey, SecretKey: st.SecretKey}
}

// storageVersion hashes the stored storage configuration and, for panel-managed storage, the
// revision token of its secret row (derived from the nonce, never from the secret value). An
// environment-configured storage carries no secret material in its version.
func (s *Server) storageVersion(ctx context.Context, st storageSettings, source string) (string, error) {
	rev := "none"
	switch source {
	case "env":
		rev = "env"
	case "panel":
		var err error
		if rev, err = s.secrets.Revision(ctx, storageSecret); err != nil {
			return "", err
		}
	}
	return revision.Of(struct {
		Endpoint       string `json:"endpoint"`
		Region         string `json:"region"`
		Bucket         string `json:"bucket"`
		Prefix         string `json:"prefix"`
		AccessKey      string `json:"access_key"`
		SecretRevision string `json:"secret_revision"`
	}{st.Endpoint, st.Region, st.Bucket, st.Prefix, st.AccessKey, rev}), nil
}

// writeBackupStorageConflict answers a stale storage save with the complete current overview.
func (s *Server) writeBackupStorageConflict(w http.ResponseWriter, r *http.Request) {
	current, err := s.backupsOverview(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeConflict(w, current)
}

var errStorageStale = errors.New("backup storage changed elsewhere")

// backupStorage returns the storage in use and its source: "env", "panel" or "".
func (s *Server) backupStorage(ctx context.Context) (storageSettings, string, error) {
	if s.cfg.Backups() {
		return storageSettings{s.cfg.S3Endpoint, s.cfg.S3Region, s.cfg.S3Bucket, s.cfg.S3Prefix, s.cfg.S3AccessKey, s.cfg.S3SecretKey.Reveal()}, "env", nil
	}
	var st storageSettings
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, storageSetting).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return st, "", nil
	}
	if err != nil {
		return st, "", err
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return st, "", err
	}
	st.SecretKey, err = s.secrets.Get(ctx, storageSecret)
	if errors.Is(err, secrets.ErrOtherKey) {
		// Stored under a key that is gone: the storage has to be connected again.
		s.log.Warn("backup storage was saved with another secret key; connect it again in Settings > Backups", "error", err)
		return storageSettings{}, "", nil
	}
	return st, "panel", err
}

// loadBackupStorage connects the storage at start.
func (s *Server) loadBackupStorage(ctx context.Context) error {
	st, source, err := s.backupStorage(ctx)
	if err != nil {
		return err
	}
	if source != "" {
		s.useStorage(st)
	}
	return nil
}

func (s *Server) useStorage(st storageSettings) {
	m := backup.New(st.client(), st.Prefix, s.db, s.pub, filepath.Join(s.cfg.DataDir, "control", "tmp"), s.key, s.log)
	m.AllowExternal = s.cfg.AllowExternalRedirects
	s.backups.Store(m)
}

// storageCode is the code of a storage failure; provider texts stay in the log.
func storageCode(err error) string {
	if diskfull.IsFull(err) {
		return "disk_full"
	}
	if code := backup.ErrorCode(err); code != "internal" {
		return code
	}
	return "backup.storage"
}

// writeStorageError reports refusals as they are and everything else as a storage problem.
func (s *Server) writeStorageError(w http.ResponseWriter, r *http.Request, err error) {
	if s.writeDiskFull(w, r, err) {
		return
	}
	var pe *publish.Error
	if errors.As(err, &pe) {
		s.writeDomainError(w, r, err)
		return
	}
	s.log.Error("backup storage", "error", err)
	writeError(w, http.StatusBadGateway, storageCode(err), nil)
}

var (
	errStorageInvalid = &publish.Error{Code: "backup.storage_invalid"}
	errStorageEnv     = &publish.Error{Code: "backup.storage_env"}
)

// normalize fills defaults and accepts an address that ends with the bucket, the way
// Cloudflare R2 displays it.
func (st *storageSettings) normalize() error {
	for _, f := range []*string{&st.Endpoint, &st.Region, &st.Bucket, &st.Prefix, &st.AccessKey, &st.SecretKey} {
		*f = strings.TrimSpace(*f)
	}
	st.Prefix = strings.Trim(st.Prefix, "/")
	if u, err := url.Parse(st.Endpoint); err == nil {
		path := strings.Trim(u.Path, "/")
		if path != "" && !strings.Contains(path, "/") && (st.Bucket == "" || st.Bucket == path) {
			st.Bucket = path
			u.Path = ""
		}
		st.Endpoint = strings.TrimSuffix(u.String(), "/")
	}
	if st.Region == "" {
		st.Region = "auto"
	}
	if st.Prefix == "" {
		st.Prefix = "zerostack"
	}
	if !config.ValidStorage(st.Endpoint, st.Bucket, st.Prefix) || st.AccessKey == "" || st.SecretKey == "" {
		return errStorageInvalid
	}
	return nil
}

// putBackupStorage connects storage after proving that it can be listed, written, read and
// cleaned with the given keys.
func (s *Server) putBackupStorage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		storageSettings
		Version string `json:"version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	err := s.connectStorage(r.Context(), &in.storageSettings, in.Version)
	s.audited(r, "backup.storage", in.Bucket, err, map[string]any{"endpoint": in.Endpoint, "bucket": in.Bucket, "prefix": in.Prefix})
	if err != nil {
		if errors.Is(err, errStorageStale) {
			s.writeBackupStorageConflict(w, r)
			return
		}
		s.writeStorageError(w, r, err)
		return
	}
	s.listBackups(w, r)
}

func (s *Server) connectStorage(ctx context.Context, in *storageSettings, version string) error {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	cur, source, err := s.backupStorage(ctx)
	if err != nil {
		return err
	}
	if source == "env" {
		return errStorageEnv
	}
	curVersion, err := s.storageVersion(ctx, cur, source)
	if err != nil {
		return err
	}
	if version == "" || version != curVersion {
		return errStorageStale
	}
	expectedRaw := ""
	if cur.Endpoint != "" {
		pub := cur
		pub.SecretKey = ""
		b, err := json.Marshal(pub)
		if err != nil {
			return err
		}
		expectedRaw = string(b)
	}
	keep := strings.TrimSpace(in.SecretKey) == "" && source == "panel"
	if keep {
		in.SecretKey = cur.SecretKey
	}
	if err := in.normalize(); err != nil {
		return err
	}
	if keep && (in.Endpoint != cur.Endpoint || in.AccessKey != cur.AccessKey) {
		return errStorageInvalid // the stored secret only goes where it was entered for
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := s.probeStorage(ctx, *in); err != nil {
		return err
	}
	public := *in
	public.SecretKey = ""
	raw, err := json.Marshal(public)
	if err != nil {
		return err
	}
	// The setting and its secret update in one transaction; the stored value is checked again
	// inside it so a concurrent change cannot be overwritten.
	if err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var nowRaw sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, storageSetting).Scan(&nowRaw); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if nowRaw.String != expectedRaw {
			return errStorageStale
		}
		if err := s.secrets.SetTx(ctx, tx, storageSecret, in.SecretKey); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, storageSetting, string(raw), time.Now().UnixMilli())
		return err
	}); err != nil {
		return err
	}
	s.useStorage(*in)
	return nil
}

func (s *Server) probeStorage(ctx context.Context, st storageSettings) error {
	b := make([]byte, 8)
	rand.Read(b)
	return st.client().Probe(ctx, st.Prefix+"/test-"+hex.EncodeToString(b))
}

func (s *Server) deleteBackupStorage(w http.ResponseWriter, r *http.Request) {
	version := ""
	if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" {
		var in struct {
			Version string `json:"version"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		version = in.Version
	}
	err := func() error {
		s.storageMu.Lock()
		defer s.storageMu.Unlock()
		if s.cfg.Backups() {
			return errStorageEnv
		}
		cur, source, err := s.backupStorage(r.Context())
		if err != nil {
			return err
		}
		curVersion, err := s.storageVersion(r.Context(), cur, source)
		if err != nil {
			return err
		}
		if version == "" || version != curVersion {
			return errStorageStale
		}
		expectedRaw := ""
		if source == "panel" && cur.Endpoint != "" {
			pub := cur
			pub.SecretKey = ""
			b, err := json.Marshal(pub)
			if err != nil {
				return err
			}
			expectedRaw = string(b)
		}
		if err := s.db.Tx(r.Context(), func(tx *sql.Tx) error {
			var nowRaw sql.NullString
			if err := tx.QueryRowContext(r.Context(), `SELECT value FROM settings WHERE key = ?`, storageSetting).Scan(&nowRaw); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if nowRaw.String != expectedRaw {
				return errStorageStale
			}
			if _, err := tx.ExecContext(r.Context(), `DELETE FROM settings WHERE key = ?`, storageSetting); err != nil {
				return err
			}
			return s.secrets.DeleteTx(r.Context(), tx, storageSecret)
		}); err != nil {
			return err
		}
		s.backups.Store(nil)
		return nil
	}()
	s.audited(r, "backup.storage_removed", "", err, nil)
	if err != nil {
		if errors.Is(err, errStorageStale) {
			s.writeBackupStorageConflict(w, r)
			return
		}
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}
