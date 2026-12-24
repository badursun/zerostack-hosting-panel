package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// TwoFactor is the administrator's second sign-in step as stored here; the secret lives in the
// encrypted secrets table and is handled by the caller.
type TwoFactor struct {
	Enabled       bool
	EnabledAt     time.Time
	LastStep      int64
	RecoveryLeft  int
	RecoveryTotal int
}

// GetTwoFactor reads whether the second step is on, its last used step and the codes left.
func (s *Store) GetTwoFactor(ctx context.Context) (TwoFactor, error) {
	var tf TwoFactor
	var at int64
	err := s.r.QueryRowContext(ctx, `SELECT totp_enabled_at, totp_last_step FROM admin WHERE id = 1`).Scan(&at, &tf.LastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return tf, ErrNoAdmin
	}
	if err != nil {
		return tf, err
	}
	tf.Enabled = at > 0
	if tf.Enabled {
		tf.EnabledAt = time.UnixMilli(at).UTC()
	}
	err = s.r.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE used_at IS NULL) FROM totp_recovery`).Scan(&tf.RecoveryTotal, &tf.RecoveryLeft)
	return tf, err
}

// EnableTwoFactorTx turns the second step on with fresh recovery codes, inside the caller's
// transaction (which also stores the secret). step is the step of the code that confirmed it.
func (s *Store) EnableTwoFactorTx(ctx context.Context, tx *sql.Tx, step int64, codes []string) error {
	now := s.now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `UPDATE admin SET totp_enabled_at = ?, totp_last_step = ? WHERE id = 1`, now, step); err != nil {
		return err
	}
	return replaceRecoveryTx(ctx, tx, codes, now)
}

// ReplaceRecoveryCodes makes the given codes the only valid ones.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, codes []string) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := replaceRecoveryTx(ctx, tx, codes, s.now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceRecoveryTx(ctx context.Context, tx *sql.Tx, codes []string, now int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM totp_recovery`); err != nil {
		return err
	}
	for _, c := range codes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO totp_recovery (code_hash, created_at) VALUES (?, ?)`, HashRecoveryCode(c), now); err != nil {
			return err
		}
	}
	return nil
}

// DisableTwoFactorTx turns the second step off and forgets the recovery codes.
func DisableTwoFactorTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `UPDATE admin SET totp_enabled_at = 0, totp_last_step = 0 WHERE id = 1`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM totp_recovery`)
	return err
}

// UseTOTPStep records a step as used, only if it is newer than the last one: of two requests
// with the same code, only one wins.
func (s *Store) UseTOTPStep(ctx context.Context, step int64) (bool, error) {
	res, err := s.w.ExecContext(ctx, `UPDATE admin SET totp_last_step = ? WHERE id = 1 AND totp_last_step < ?`, step, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UseRecoveryCode marks a recovery code as used; false when it is unknown or was used before.
func (s *Store) UseRecoveryCode(ctx context.Context, code string) (bool, error) {
	if NormalizeRecoveryCode(code) == "" || len(code) > 64 {
		return false, nil
	}
	res, err := s.w.ExecContext(ctx, `UPDATE totp_recovery SET used_at = ? WHERE code_hash = ? AND used_at IS NULL`, s.now().UnixMilli(), HashRecoveryCode(code))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// W is the store's writer, for callers that combine its changes with their own in one
// transaction (the encrypted secret and the admin row).
func (s *Store) W() *sql.DB { return s.w }
