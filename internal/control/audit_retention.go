package control

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/backup"
)

// Audit retention settings and archive job (owner request, 2026-12-18).
const (
	auditSettingRetention      = "audit_retention_days"
	auditSettingWithoutStorage = "audit_without_storage"
	// JobAuditRetention archives expired audit rows and deletes them in chunks.
	JobAuditRetention         = "audit.retention"
	defaultAuditRetentionDays = 365
)

// auditDeleteBatch is a variable so tests can exercise partial chunked deletion.
var auditDeleteBatch = 1000

var auditAllowedDays = []int{30, 90, 180, 365}

// auditArchiveName is the file name of an encrypted audit archive:
// YYYY-MM-<lowest entry id>-<highest entry id>.jsonl.gz.enc
var auditArchiveName = regexp.MustCompile(`^(\d{4}-\d{2})-(\d+)-(\d+)\.jsonl\.gz\.enc$`)

func validAuditArchiveName(name string) bool {
	m := auditArchiveName.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	_, err := time.Parse("2006-01", m[1])
	return err == nil
}

// auditRetentionSetting returns the panel settings (defaults 365 days, keep without storage).
func (s *Server) auditRetentionSetting(ctx context.Context) (days int, without string, err error) {
	days, without = defaultAuditRetentionDays, "keep"
	var raw string
	err = s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, auditSettingRetention).Scan(&raw)
	if err == nil {
		if n, e := strconv.Atoi(raw); e == nil && slices.Contains(auditAllowedDays, n) {
			days = n
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return days, without, err
	}
	var policy string
	err = s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, auditSettingWithoutStorage).Scan(&policy)
	if err == nil && (policy == "keep" || policy == "delete") {
		without = policy
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return days, without, err
	}
	return days, without, nil
}

func (s *Server) effectiveAuditRetention(ctx context.Context) (time.Duration, int, string, error) {
	if s.cfg.AuditRetention > 0 {
		return s.cfg.AuditRetention, int(s.cfg.AuditRetention / (24 * time.Hour)), "env", nil
	}
	days, _, err := s.auditRetentionSetting(ctx)
	if err != nil {
		return 0, 0, "", err
	}
	return time.Duration(days) * 24 * time.Hour, days, "panel", nil
}

type auditRetentionResult struct {
	Months   int
	Archived int64
	Deleted  int64
	Failed   int
}

// auditRetentionJob is the daily retention/archival job, also queued (with full=true) when
// the retention is shortened or the no-storage policy changes in the panel.
func (s *Server) auditRetentionJob(ctx context.Context, payload json.RawMessage) error {
	var p struct {
		Full bool `json:"full"`
	}
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &p)
	}
	res, err := s.runAuditRetention(ctx, p.Full)
	if err != nil {
		return err
	}
	if res.Archived+res.Deleted > 0 {
		s.log.Info("audit retention done", "months", res.Months, "archived", res.Archived, "deleted", res.Deleted)
	}
	return nil
}

// runAuditRetention archives expired audit rows to the backup storage (when configured),
// verifies the uploaded single copy, and only then deletes them in small batches. Without
// storage configured the administrator's policy decides between keeping the rows and
// deleting them without an archive. When storage is configured but unreachable or an
// archive cannot be verified, nothing is deleted for that month.
//
// full=false is the daily run: only months whose end is already past the cutoff are
// archived, so a month produces one archive file per month (rows in the cutoff month wait a
// few more days, at most one month). full=true (retention shortened or policy changed in the
// panel) archives every expired row, including the partial cutoff month. Without storage
// configured the delete policy always removes all expired rows, daily or not.
func (s *Server) runAuditRetention(ctx context.Context, full bool) (auditRetentionResult, error) {
	var res auditRetentionResult
	retention, _, _, err := s.effectiveAuditRetention(ctx)
	if err != nil {
		return res, err
	}
	cutoffMs := s.nowTime().UTC().Add(-retention).UnixMilli()
	_, without, err := s.auditRetentionSetting(ctx)
	if err != nil {
		return res, err
	}
	m := s.backups.Load()
	if m == nil {
		if without != "delete" {
			if n, err := s.audit.CountOlderThan(ctx, cutoffMs); err == nil && n > 0 {
				s.log.Info("audit retention waiting for backup storage", "expired", n)
			}
			return res, nil
		}
		n, err := s.audit.DeleteBefore(ctx, cutoffMs, auditDeleteBatch)
		res.Deleted = n
		return res, err
	}
	months, err := s.audit.ExpiredMonths(ctx, cutoffMs)
	if err != nil {
		return res, err
	}
	var errs []error
	for _, month := range months {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		fromMs, toMs, err := auditMonthRange(month, cutoffMs)
		if err != nil {
			res.Failed++
			errs = append(errs, err)
			continue
		}
		if toMs <= fromMs {
			continue
		}
		if !full {
			// Daily run: skip a month that is not completely past the cutoff yet.
			monthStart, err := time.Parse("2006-01", month)
			if err != nil {
				res.Failed++
				errs = append(errs, err)
				continue
			}
			if monthStart.UTC().AddDate(0, 1, 0).UnixMilli() > cutoffMs {
				continue
			}
		}
		archived, deleted, err := s.archiveAuditMonth(ctx, m, month, fromMs, toMs)
		res.Archived += archived
		res.Deleted += deleted
		if archived > 0 {
			res.Months++
		}
		if err != nil {
			res.Failed++
			s.log.Error("audit archive failed", "month", month, "error", err)
			errs = append(errs, fmt.Errorf("%s: %w", month, err))
		}
	}
	return res, errors.Join(errs...)
}

// auditMonthRange returns the UTC millisecond range of expired entries of a month: the whole
// month, or up to the cutoff when the cutoff falls inside this month.
func auditMonthRange(month string, cutoffMs int64) (fromMs, toMs int64, err error) {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return 0, 0, fmt.Errorf("audit archive month %q: %w", month, err)
	}
	from := t.UTC()
	end := from.AddDate(0, 1, 0)
	if cutoffMs < end.UnixMilli() {
		end = time.UnixMilli(cutoffMs).UTC()
	}
	if end.Before(from) {
		end = from
	}
	return from.UnixMilli(), end.UnixMilli(), nil
}

// archiveAuditMonth writes the entries of one month range to an encrypted JSONL.gz archive,
// uploads it, verifies the stored bytes by downloading them, and then deletes the rows in
// chunks. A failure before verification leaves every row in place, so a retry re-uploads the
// same rows under the same deterministic name (the object is overwritten). If the chunked
// deletion is interrupted part-way, the first archive still holds every row and the retry
// archives the remaining rows under a new name (their first id changed): nothing is lost and
// no row is deleted without being in an uploaded, verified archive.
func (s *Server) archiveAuditMonth(ctx context.Context, m *backup.Manager, month string, fromMs, toMs int64) (archived int64, deleted int64, err error) {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return 0, 0, err
	}
	work, err := os.MkdirTemp(m.Dir, "audit-archive-*")
	if err != nil {
		return 0, 0, err
	}
	defer os.RemoveAll(work)
	encPath := filepath.Join(work, "archive.enc")
	out, err := os.OpenFile(encPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return 0, 0, err
	}
	h := sha256.New()
	// Sealed for the audit purpose and bound to its month: it never opens as another file.
	enc, err := backup.EncryptStream(io.MultiWriter(out, h), s.key, backup.PurposeAudit, month)
	if err != nil {
		out.Close()
		return 0, 0, err
	}
	gz := gzip.NewWriter(enc)
	bw := bufio.NewWriterSize(gz, 64<<10)
	// The stream is ordered by (at, id), not by id alone: rows inserted late with an old
	// timestamp can have a higher id than rows with a newer timestamp. Track the lowest and
	// highest ids so the archive name and the delete bound cover every streamed row.
	var minID, maxID int64
	streamErr := s.audit.StreamRange(ctx, fromMs, toMs, func(e audit.Entry) error {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if minID == 0 || e.ID < minID {
			minID = e.ID
		}
		if e.ID > maxID {
			maxID = e.ID
		}
		archived++
		if _, err := bw.Write(line); err != nil {
			return err
		}
		_, err = bw.Write([]byte{'\n'})
		return err
	})
	closeErr := errors.Join(bw.Flush(), gz.Close(), enc.Close(), out.Close())
	if streamErr != nil || closeErr != nil {
		return 0, 0, errors.Join(streamErr, closeErr)
	}
	if archived == 0 {
		return 0, 0, nil
	}
	st, err := os.Stat(encPath)
	if err != nil {
		return 0, 0, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	name := fmt.Sprintf("%s-%d-%d.jsonl.gz.enc", month, minID, maxID)
	key := m.Prefix + "/audit/" + name
	if err := s.verifyAuditUpload(ctx, m, key, encPath, sum, st.Size()); err != nil {
		return archived, 0, err
	}
	n, err := s.audit.DeleteRangeUpTo(ctx, fromMs, toMs, maxID, auditDeleteBatch)
	return archived, n, err
}

// verifyAuditUpload uploads the archive and downloads the single stored copy again, comparing
// size and SHA-256 before the rows are allowed to be deleted.
func (s *Server) verifyAuditUpload(ctx context.Context, m *backup.Manager, key, path, sum string, size int64) error {
	if err := m.Store.PutFile(ctx, key, path, sum); err != nil {
		return err
	}
	gotSize, err := m.Store.Size(ctx, key)
	if err != nil {
		return fmt.Errorf("verify upload %s: %w", key, err)
	}
	if gotSize != size {
		return fmt.Errorf("storage has %d bytes of %s instead of %d", gotSize, key, size)
	}
	check := filepath.Join(filepath.Dir(path), "verify.enc")
	gotSum, readSize, err := m.Store.GetFile(ctx, key, check, size)
	_ = os.Remove(check)
	if err != nil {
		return fmt.Errorf("verify upload %s: %w", key, err)
	}
	if readSize != size || gotSum != sum {
		return fmt.Errorf("stored copy of %s does not match the uploaded archive", key)
	}
	return nil
}
