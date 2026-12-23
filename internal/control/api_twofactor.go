package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"rsc.io/qr"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// Two-factor sign-in (TOTP) for the administrator. The secret is stored encrypted in the secrets
// table (so `admin rotate-key` re-encrypts it); while it is being set up it waits under its own
// name until a code from the app confirms it.
const (
	totpSecretName  = "auth.totp"
	totpPendingName = "auth.totp.pending"
	totpPendingTTL  = 15 * time.Minute
)

func (s *Server) twoFactorRoutes() []route {
	return []route{
		{http.MethodGet, "/api/account/2fa", true, s.getTwoFactor},
		{http.MethodPost, "/api/account/2fa/setup", true, s.setupTwoFactor},
		{http.MethodPost, "/api/account/2fa/enable", true, s.enableTwoFactor},
		{http.MethodPost, "/api/account/2fa/disable", true, s.disableTwoFactor},
		{http.MethodPost, "/api/account/2fa/recovery", true, s.newRecoveryCodes},
	}
}

type twoFactorView struct {
	Enabled      bool  `json:"enabled"`
	EnabledAt    int64 `json:"enabled_at,omitempty"`
	RecoveryLeft int   `json:"recovery_left"`
}

func (s *Server) getTwoFactor(w http.ResponseWriter, r *http.Request) {
	tf, err := s.auth.GetTwoFactor(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	v := twoFactorView{Enabled: tf.Enabled, RecoveryLeft: tf.RecoveryLeft}
	if tf.Enabled {
		v.EnabledAt = tf.EnabledAt.UnixMilli()
	}
	writeJSON(w, http.StatusOK, v)
}

// checkPassword confirms the administrator's current password through the sign-in limiter.
// It writes the answer and returns false when the request cannot go on.
func (s *Server) checkPassword(w http.ResponseWriter, r *http.Request, password, action string) bool {
	a, err := s.auth.GetAdmin(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return false
	}
	attempt, wait, ok := s.beginAuthAttempt(r.Context(), s.clientIP(r))
	if !ok {
		writeRateLimited(w, wait)
		return false
	}
	if s.auth.Authenticate(r.Context(), a.Username, password) != nil {
		attempt.Fail()
		s.record(r, action, "", audit.Failed, map[string]any{"reason": "password"})
		writeError(w, http.StatusUnprocessableEntity, "auth.invalid_current_password", nil)
		return false
	}
	attempt.Succeed()
	return true
}

type twoFactorSetup struct {
	Password string `json:"password"`
}

type twoFactorSecret struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
	QR     string `json:"qr_svg"`
}

func (s *Server) setupTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req twoFactorSetup
	if !readJSON(w, r, &req) {
		return
	}
	tf, err := s.auth.GetTwoFactor(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if tf.Enabled {
		writeError(w, http.StatusConflict, "auth.2fa_already_on", nil)
		return
	}
	if !s.checkPassword(w, r, req.Password, "auth.2fa_setup") {
		return
	}
	a, err := s.auth.GetAdmin(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	secret := auth.NewTOTPSecret()
	if err := s.secrets.Set(r.Context(), totpPendingName, fmt.Sprintf("%d|%s", time.Now().UnixMilli(), secret)); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	uri := auth.TOTPURI(s.totpIssuer(), a.Username, secret)
	svg, err := qrSVG(uri)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, twoFactorSecret{Secret: secret, URI: uri, QR: svg})
}

func (s *Server) totpIssuer() string {
	if s.cfg.PanelHost == "" || s.cfg.PanelHost == "localhost" {
		return "ZeroStack"
	}
	return "ZeroStack " + s.cfg.PanelHost
}

type twoFactorCode struct {
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
	Password     string `json:"password"`
}

type recoveryCodes struct {
	Codes []string `json:"recovery_codes"`
}

func (s *Server) enableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req twoFactorCode
	if !readJSON(w, r, &req) {
		return
	}
	stored, err := s.secrets.Get(r.Context(), totpPendingName)
	at, secret, ok := strings.Cut(stored, "|")
	var started int64
	fmt.Sscan(at, &started)
	if errors.Is(err, secrets.ErrNotFound) || !ok || time.Since(time.UnixMilli(started)) > totpPendingTTL {
		writeError(w, http.StatusConflict, "auth.2fa_setup_expired", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	attempt, wait, okTry := s.beginAuthAttempt(r.Context(), s.clientIP(r))
	if !okTry {
		writeRateLimited(w, wait)
		return
	}
	step, valid := auth.VerifyTOTP(secret, req.Code, time.Now(), 0)
	if !valid {
		attempt.Fail()
		s.record(r, "auth.2fa_enable", "", audit.Failed, map[string]any{"reason": "code"})
		writeError(w, http.StatusUnprocessableEntity, "auth.invalid_code", nil)
		return
	}
	attempt.Succeed()
	codes := auth.NewRecoveryCodes(auth.RecoveryCodes)
	if err := s.switchTwoFactor(r.Context(), true, secret, step, codes); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.record(r, "auth.2fa_enable", "", audit.OK, nil)
	writeJSON(w, http.StatusOK, recoveryCodes{Codes: codes})
}

// switchTwoFactor turns the second step on (with its secret and codes) or off, in one transaction.
func (s *Server) switchTwoFactor(ctx context.Context, on bool, secret string, step int64, codes []string) error {
	tx, err := s.auth.W().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if on {
		if err := s.secrets.SetTx(ctx, tx, totpSecretName, secret); err != nil {
			return err
		}
		if err := s.auth.EnableTwoFactorTx(ctx, tx, step, codes); err != nil {
			return err
		}
	} else {
		if err := s.secrets.DeleteTx(ctx, tx, totpSecretName); err != nil {
			return err
		}
		if err := auth.DisableTwoFactorTx(ctx, tx); err != nil {
			return err
		}
	}
	if err := s.secrets.DeleteTx(ctx, tx, totpPendingName); err != nil {
		return err
	}
	return tx.Commit()
}

// secondFactor checks a code from the app or a recovery code. It returns "" when one of them is
// right, or the reason it is not: "missing", "code" or "recovery".
func (s *Server) secondFactor(ctx context.Context, code, recovery string) (string, error) {
	if strings.TrimSpace(recovery) != "" {
		ok, err := s.auth.UseRecoveryCode(ctx, recovery)
		if err != nil || !ok {
			return "recovery", err
		}
		return "", nil
	}
	if strings.TrimSpace(code) == "" {
		return "missing", nil
	}
	tf, err := s.auth.GetTwoFactor(ctx)
	if err != nil {
		return "code", err
	}
	secret, err := s.secrets.Get(ctx, totpSecretName)
	if err != nil {
		// A secret saved under another key cannot be read: only a recovery code (or
		// `admin disable-2fa` on the server) gets in.
		if errors.Is(err, secrets.ErrNotFound) {
			return "code", nil
		}
		return "code", err
	}
	step, ok := auth.VerifyTOTP(secret, code, time.Now(), tf.LastStep)
	if !ok {
		return "code", nil
	}
	if used, err := s.auth.UseTOTPStep(ctx, step); err != nil || !used {
		return "code", err
	}
	return "", nil
}

func (s *Server) disableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req twoFactorCode
	if !readJSON(w, r, &req) {
		return
	}
	if !s.checkPassword(w, r, req.Password, "auth.2fa_disable") {
		return
	}
	if !s.requireSecondFactor(w, r, req, "auth.2fa_disable") {
		return
	}
	if err := s.switchTwoFactor(r.Context(), false, "", 0, nil); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.record(r, "auth.2fa_disable", "", audit.OK, nil)
	writeJSON(w, http.StatusOK, twoFactorView{})
}

func (s *Server) newRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var req twoFactorCode
	if !readJSON(w, r, &req) {
		return
	}
	if !s.checkPassword(w, r, req.Password, "auth.2fa_recovery") {
		return
	}
	if !s.requireSecondFactor(w, r, req, "auth.2fa_recovery") {
		return
	}
	codes := auth.NewRecoveryCodes(auth.RecoveryCodes)
	if err := s.auth.ReplaceRecoveryCodes(r.Context(), codes); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.record(r, "auth.2fa_recovery", "", audit.OK, nil)
	writeJSON(w, http.StatusOK, recoveryCodes{Codes: codes})
}

// requireSecondFactor checks the code of a signed-in administrator who changes the second step
// itself, through the sign-in limiter.
func (s *Server) requireSecondFactor(w http.ResponseWriter, r *http.Request, req twoFactorCode, action string) bool {
	tf, err := s.auth.GetTwoFactor(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return false
	}
	if !tf.Enabled {
		writeError(w, http.StatusConflict, "auth.2fa_off", nil)
		return false
	}
	attempt, wait, ok := s.beginAuthAttempt(r.Context(), s.clientIP(r))
	if !ok {
		writeRateLimited(w, wait)
		return false
	}
	reason, err := s.secondFactor(r.Context(), req.Code, req.RecoveryCode)
	if err != nil {
		attempt.Cancel()
		s.writeInternal(w, r, err)
		return false
	}
	if reason != "" {
		attempt.Fail()
		s.record(r, action, "", audit.Failed, map[string]any{"reason": reason})
		writeError(w, http.StatusUnprocessableEntity, "auth.invalid_code", nil)
		return false
	}
	attempt.Succeed()
	return true
}

// qrSVG draws a QR code as a small SVG (black squares on white, four modules of quiet zone).
func qrSVG(text string) (string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 4
	n := c.Size + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n, n, n)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}
