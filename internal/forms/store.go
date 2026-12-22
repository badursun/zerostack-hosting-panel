package forms

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Storage bounds from P12 §1.
const (
	MaxMessagesPerSite        = 200
	MaxBytesPerSite           = 2 << 20
	MaxBytesAllSites          = 100 << 20
	MaxQuarantinePerSite      = 100
	MaxQuarantineBytesPerSite = 1 << 20
)

// Message states.
const (
	StateWaiting    = "waiting"
	StateSending    = "sending"
	StateSent       = "sent"
	StateFailed     = "failed"
	StateQuarantine = "quarantine"
)

// Field is one submitted field, in the order the form sent it.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ErrStorageFull means the forms database is at its bound even after removing the oldest
// sent messages.
var ErrStorageFull = errors.New("forms storage is full")

// Store is the separate forms database (control/forms.db).
type Store struct {
	W    *sql.DB
	R    *sql.DB
	Path string
}

func dsn(path string, readOnly bool) string {
	q := "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_txlock=immediate"
	if readOnly {
		q = "mode=ro&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=temp_store(MEMORY)"
	}
	return "file:" + filepath.ToSlash(path) + "?" + q
}

// Open opens (creating if needed) the forms database at path and applies its migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.PingContext(ctx); err != nil {
		w.Close()
		return nil, fmt.Errorf("open forms database: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		w.Close()
		return nil, err
	}
	if err := migrateForms(ctx, w); err != nil {
		w.Close()
		return nil, err
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(2)
	return &Store{W: w, R: r, Path: path}, nil
}

// Close closes both pools.
func (d *Store) Close() error { return errors.Join(d.R.Close(), d.W.Close()) }

type formMigration struct {
	version             int
	name, sql, checksum string
}

func migrateForms(ctx context.Context, w *sql.DB) error {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return err
	}
	var ms []formMigration
	for _, e := range entries {
		num, name, ok := strings.Cut(strings.TrimSuffix(e.Name(), ".sql"), "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil || v <= 0 {
			return fmt.Errorf("bad forms migration file name %q", e.Name())
		}
		b, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		ms = append(ms, formMigration{v, name, string(b), checksum(b)})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].version < ms[j].version })
	for i, m := range ms {
		if m.version != i+1 {
			return fmt.Errorf("forms migrations must be numbered 1..n without gaps; found %d at position %d", m.version, i+1)
		}
	}
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS form_schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	applied := map[int]string{}
	rows, err := w.QueryContext(ctx, `SELECT version, checksum FROM form_schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var v int
		var sum string
		if err := rows.Scan(&v, &sum); err != nil {
			rows.Close()
			return err
		}
		applied[v] = sum
	}
	rows.Close()
	for v := range applied {
		if v > len(ms) {
			return fmt.Errorf("forms database schema version %d is newer than this build (%d)", v, len(ms))
		}
	}
	for _, m := range ms {
		if sum, ok := applied[m.version]; ok {
			if sum != m.checksum {
				return fmt.Errorf("forms migration %04d_%s was modified after it was applied", m.version, m.name)
			}
			continue
		}
		tx, err := w.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("forms migration %04d_%s: %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO form_schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			m.version, m.name, m.checksum, time.Now().UnixMilli()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// insertMessage stores one message. Real messages are bounded (200 and 2 MB per site,
// 100 MB for all): the oldest sent go first, then quarantine rows from senders that hold
// more than one message. Quarantine has its own bound (100 and 1 MB per site); it never
// removes a real message or a message from a sender with a single queued message. When no
// eligible row can make room the new message is refused with ErrStorageFull.
func (d *Store) insertMessage(ctx context.Context, m *Message, fieldsEnc []byte) (int64, error) {
	var id int64
	err := d.Tx(ctx, func(tx *sql.Tx) error {
		if m.State == StateQuarantine {
			for {
				var qCount int
				var qBytes int64
				if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM form_messages
					WHERE site_id = ? AND state = 'quarantine'`, m.SiteID).Scan(&qCount, &qBytes); err != nil {
					return err
				}
				if qCount+1 <= MaxQuarantinePerSite && qBytes+int64(m.Size) <= MaxQuarantineBytesPerSite {
					break
				}
				removed, err := evictQuarantine(ctx, tx, m.SiteID, false, m.Reason == "no_token")
				if err != nil {
					return err
				}
				if !removed {
					return ErrStorageFull
				}
			}
			for {
				var siteCount, totalCount int
				var siteBytes, totalBytes int64
				if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM form_messages WHERE site_id = ?`, m.SiteID).Scan(&siteCount, &siteBytes); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM form_messages`).Scan(&totalCount, &totalBytes); err != nil {
					return err
				}
				siteOver := siteCount+1 > MaxMessagesPerSite || siteBytes+int64(m.Size) > MaxBytesPerSite
				globalOver := totalBytes+int64(m.Size) > MaxBytesAllSites
				if !siteOver && !globalOver {
					break
				}
				var removed bool
				var err error
				removed, err = evictQuarantine(ctx, tx, m.SiteID, !siteOver, m.Reason == "no_token")
				if err != nil {
					return err
				}
				if !removed {
					return ErrStorageFull
				}
			}
		} else {
			for {
				var siteCount, totalCount int
				var siteBytes, totalBytes int64
				if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM form_messages WHERE site_id = ?`, m.SiteID).Scan(&siteCount, &siteBytes); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM form_messages`).Scan(&totalCount, &totalBytes); err != nil {
					return err
				}
				siteOver := siteCount+1 > MaxMessagesPerSite || siteBytes+int64(m.Size) > MaxBytesPerSite
				globalOver := totalBytes+int64(m.Size) > MaxBytesAllSites
				if !siteOver && !globalOver {
					break
				}
				var removed bool
				var err error
				if siteOver {
					removed, err = deleteOneOldest(ctx, tx, "sent", `site_id = ?`, m.SiteID)
					if err == nil && !removed {
						removed, err = evictQuarantine(ctx, tx, m.SiteID, false, false)
					}
				} else {
					removed, err = deleteOneOldest(ctx, tx, "sent", `1 = 1`)
					if err == nil && !removed {
						removed, err = evictQuarantine(ctx, tx, m.SiteID, true, false)
					}
				}
				if err != nil {
					return err
				}
				if !removed {
					return ErrStorageFull
				}
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO form_messages
			(site_id, received_at, state, reason, page, fields_enc, size, ip_hash, attempts, next_at, sent_at, last_error, text_hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, NULL, '', ?)`,
			m.SiteID, m.ReceivedAt, m.State, m.Reason, m.Page, fieldsEnc, m.Size, m.IPHash, m.NextAt, m.TextHash)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return nil
	})
	return id, err
}

func deleteOneOldest(ctx context.Context, tx *sql.Tx, state, where string, args ...any) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM form_messages WHERE id =
		(SELECT id FROM form_messages WHERE state = ? AND `+where+` ORDER BY received_at, id LIMIT 1)`,
		append([]any{state}, args...)...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// evictQuarantine removes one quarantined message to make room. It only removes from an
// address with more than one quarantined message in scope, picking the one with the most
// rows (ties to the most recently active). Messages from distinct senders are never evicted,
// so every accepted message stays until it is delivered, pruned or removed by its sender.
// Protected site-limit records are skipped for no-token traffic.
func evictQuarantine(ctx context.Context, tx *sql.Tx, site string, global, protectSiteLimit bool) (bool, error) {
	where := `state = 'quarantine'`
	args := []any{}
	if !global {
		where += ` AND site_id = ?`
		args = append(args, site)
	}
	if protectSiteLimit {
		where += ` AND reason <> 'site_limit'`
	}
	var ip string
	err := tx.QueryRowContext(ctx, `SELECT ip_hash FROM form_messages WHERE `+where+`
		GROUP BY ip_hash HAVING count(*) > 1 ORDER BY count(*) DESC, max(id) DESC LIMIT 1`, args...).Scan(&ip)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM form_messages WHERE id =
		(SELECT id FROM form_messages WHERE `+where+` AND ip_hash = ? ORDER BY received_at, id LIMIT 1)`,
		append(args, ip)...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Tx runs fn in a write transaction.
func (d *Store) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
