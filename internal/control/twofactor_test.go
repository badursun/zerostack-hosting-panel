package control

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/auth"
)

func totpAt(t *testing.T, secret string, offset int64) string {
	t.Helper()
	c, err := auth.TOTPCode(secret, auth.TOTPStep(time.Now())+offset)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) auditCount(action, result, like string) int {
	e.t.Helper()
	var n int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = ? AND result = ? AND coalesce(details, '') LIKE ?`, action, result, "%"+like+"%").Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// turnOn2FA sets up two-factor sign-in for the signed-in administrator and returns the secret
// and the recovery codes.
func (e *env) turnOn2FA(c *http.Cookie, csrf string) (string, []string) {
	e.t.Helper()
	rec := e.do(req{method: "POST", path: "/api/account/2fa/setup", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `"}`})
	if rec.Code != 200 {
		e.t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	secret := m["secret"].(string)
	rec = e.do(req{method: "POST", path: "/api/account/2fa/enable", origin: origin, cookie: c, csrf: csrf, body: `{"code":"` + totpAt(e.t, secret, 0) + `"}`})
	if rec.Code != 200 {
		e.t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	var codes []string
	for _, v := range decodeBody(e.t, rec)["recovery_codes"].([]any) {
		codes = append(codes, v.(string))
	}
	return secret, codes
}

func signInBody(code, recovery string) string {
	return fmt.Sprintf(`{"username":"admin","password":%q,"code":%q,"recovery_code":%q}`, password, code, recovery)
}

func TestTwoFactorSetupNeedsPasswordAndACode(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.login()
	rec := e.do(req{method: "POST", path: "/api/account/2fa/setup", origin: origin, cookie: c, csrf: csrf, body: `{"password":"wrong password 123"}`})
	if rec.Code != 422 || errCode(t, rec) != "auth.invalid_current_password" {
		t.Fatalf("wrong password: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "POST", path: "/api/account/2fa/setup", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `"}`})
	if rec.Code != 200 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	secret, uri, svg := m["secret"].(string), m["uri"].(string), m["qr_svg"].(string)
	if len(secret) != 32 || !strings.HasPrefix(uri, "otpauth://totp/ZeroStack%20"+panelHost+":admin?") || !strings.Contains(uri, "secret="+secret) {
		t.Fatalf("secret %q uri %q", secret, uri)
	}
	if !strings.HasPrefix(svg, "<svg ") || !strings.Contains(svg, "<path fill=\"#000\" d=\"M") {
		t.Fatalf("qr %.80s", svg)
	}
	// Not on until a code from the app confirms it.
	if tf := decodeBody(t, e.do(req{method: "GET", path: "/api/account/2fa", cookie: c})); tf["enabled"] != false {
		t.Fatalf("on before confirmation: %v", tf)
	}
	wrong := "000000"
	if totpAt(t, secret, 0) == wrong || totpAt(t, secret, -1) == wrong || totpAt(t, secret, 1) == wrong {
		wrong = "000001"
	}
	rec = e.do(req{method: "POST", path: "/api/account/2fa/enable", origin: origin, cookie: c, csrf: csrf, body: `{"code":"` + wrong + `"}`})
	if rec.Code != 422 || errCode(t, rec) != "auth.invalid_code" {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "POST", path: "/api/account/2fa/enable", origin: origin, cookie: c, csrf: csrf, body: `{"code":"` + totpAt(t, secret, 0) + `"}`})
	if rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	if codes := decodeBody(t, rec)["recovery_codes"].([]any); len(codes) != auth.RecoveryCodes {
		t.Fatalf("%d recovery codes", len(codes))
	}
	tf := decodeBody(t, e.do(req{method: "GET", path: "/api/account/2fa", cookie: c}))
	if tf["enabled"] != true || tf["recovery_left"] != float64(auth.RecoveryCodes) {
		t.Fatalf("after enable: %v", tf)
	}
	// The secret is stored encrypted and only under its final name.
	var names []string
	rows, err := e.s.db.R.Query(`SELECT name, ciphertext FROM secrets WHERE name LIKE 'auth.totp%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		var ct []byte
		if err := rows.Scan(&name, &ct); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(ct), secret) {
			t.Fatal("secret stored in plain text")
		}
		names = append(names, name)
	}
	rows.Close()
	if strings.Join(names, ",") != "auth.totp" {
		t.Fatalf("stored secrets: %v", names)
	}
	if n := e.auditCount("auth.2fa_enable", "ok", ""); n != 1 {
		t.Fatalf("%d enable audit entries", n)
	}
	// A second setup is refused while it is on.
	if rec := e.do(req{method: "POST", path: "/api/account/2fa/setup", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `"}`}); rec.Code != 409 {
		t.Fatalf("setup while on: %d", rec.Code)
	}
}

func TestTwoFactorSetupExpires(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.login()
	secret := auth.NewTOTPSecret()
	old := time.Now().Add(-totpPendingTTL - time.Minute).UnixMilli()
	if err := e.s.secrets.Set(context.Background(), totpPendingName, fmt.Sprintf("%d|%s", old, secret)); err != nil {
		t.Fatal(err)
	}
	rec := e.do(req{method: "POST", path: "/api/account/2fa/enable", origin: origin, cookie: c, csrf: csrf, body: `{"code":"` + totpAt(t, secret, 0) + `"}`})
	if rec.Code != 409 || errCode(t, rec) != "auth.2fa_setup_expired" {
		t.Fatalf("expired setup: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSignInWithTwoFactor(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.login()
	secret, codes := e.turnOn2FA(c, csrf)
	signIn := func(body string) *http.Response {
		return e.do(req{method: "POST", path: "/api/session", origin: origin, body: body}).Result()
	}
	check := func(r *http.Response, status int) {
		t.Helper()
		if r.StatusCode != status {
			t.Fatalf("status %d, want %d", r.StatusCode, status)
		}
	}

	// The right password alone asks for the code; it is not a failed attempt.
	rec := e.do(req{method: "POST", path: "/api/session", origin: origin, body: signInBody("", "")})
	if rec.Code != 401 || errCode(t, rec) != "auth.code_required" || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("no code: %d %s", rec.Code, rec.Body.String())
	}
	// A wrong password never reaches the code question.
	rec = e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"wrong password 123"}`})
	if errCode(t, rec) != "auth.invalid_credentials" {
		t.Fatalf("wrong password: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "POST", path: "/api/session", origin: origin, body: signInBody("12345", "")})
	if rec.Code != 401 || errCode(t, rec) != "auth.invalid_code" {
		t.Fatalf("bad code: %d %s", rec.Code, rec.Body.String())
	}
	if n := e.auditCount("auth.login", "failed", `"reason":"code"`); n != 1 {
		t.Fatalf("%d failed code entries", n)
	}
	// The current code signs in once; the same code a second time does not.
	code := totpAt(t, secret, 1) // the enable step was the current one; a newer step is needed
	check(signIn(signInBody(code, "")), 200)
	rec = e.do(req{method: "POST", path: "/api/session", origin: origin, body: signInBody(code, "")})
	if rec.Code != 401 || errCode(t, rec) != "auth.invalid_code" {
		t.Fatalf("replayed code: %d %s", rec.Code, rec.Body.String())
	}
	// A recovery code works once, typed in any case and without its dash.
	typed := strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))
	check(signIn(signInBody("", typed)), 200)
	if rec := e.do(req{method: "POST", path: "/api/session", origin: origin, body: signInBody("", codes[0])}); rec.Code != 401 {
		t.Fatalf("recovery code used twice: %d", rec.Code)
	}
	if n := e.auditCount("auth.login", "ok", `"second_factor":"recovery_code"`); n != 1 {
		t.Fatalf("%d recovery sign-ins in the audit log", n)
	}
	tf := decodeBody(t, e.do(req{method: "GET", path: "/api/account/2fa", cookie: c}))
	if tf["recovery_left"] != float64(auth.RecoveryCodes-1) {
		t.Fatalf("recovery left %v", tf["recovery_left"])
	}
}

func TestTwoFactorCodesShareTheSignInLimiter(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.login()
	e.turnOn2FA(c, csrf)
	var last int
	for i := 0; i < 8; i++ {
		last = e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "203.0.113.9:1", body: signInBody("99999x", "")}).Code
	}
	if last != 429 {
		t.Fatalf("wrong codes not limited: %d", last)
	}
}

func TestTwoFactorOffAndNewRecoveryCodes(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.login()
	secret, codes := e.turnOn2FA(c, csrf)
	// New codes need the password and a code; the old ones stop working.
	code := totpAt(t, secret, 1) // once: computed again after the 30 seconds roll over, it is a new code
	rec := e.do(req{method: "POST", path: "/api/account/2fa/recovery", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `","code":"` + code + `"}`})
	if rec.Code != 200 {
		t.Fatalf("new codes: %d %s", rec.Code, rec.Body.String())
	}
	fresh := decodeBody(t, rec)["recovery_codes"].([]any)
	if rec := e.do(req{method: "POST", path: "/api/session", origin: origin, body: signInBody("", codes[1])}); rec.Code != 401 {
		t.Fatalf("old recovery code still works: %d", rec.Code)
	}
	// Turning it off: password and a recovery code (the app's code was just used).
	rec = e.do(req{method: "POST", path: "/api/account/2fa/disable", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `","code":"` + code + `"}`})
	if rec.Code != 422 || errCode(t, rec) != "auth.invalid_code" {
		t.Fatalf("replayed code for disable: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "POST", path: "/api/account/2fa/disable", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `","recovery_code":"` + fresh[0].(string) + `"}`})
	if rec.Code != 200 {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	var n int
	if err := e.s.db.R.QueryRow(`SELECT (SELECT count(*) FROM secrets WHERE name LIKE 'auth.totp%') + (SELECT count(*) FROM totp_recovery)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("left after disable: %d %v", n, err)
	}
	if rec := e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"` + password + `"}`}); rec.Code != 200 {
		t.Fatalf("password alone after disable: %d", rec.Code)
	}
}

// A sign-in that succeeded names its user in the audit log; a failed one stays anonymous and
// never records the name that was typed, with or without the second step.
func TestSignInAuditActor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := e.s.auth.CreateAdmin(context.Background(), "owner", password); err != nil {
		t.Fatal(err)
	}
	signIn := func(body string) int {
		return e.do(req{method: "POST", path: "/api/session", origin: origin, body: body}).Code
	}
	if code := signIn(`{"username":"owner","password":"wrong password 123"}`); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	if code := signIn(`{"username":"owner","password":"` + password + `"}`); code != 200 {
		t.Fatalf("sign-in: %d", code)
	}
	actors := func() []string {
		var out []string
		for _, r := range auditRows(t, e, "auth.login") {
			out = append(out, r.actor+" "+r.result)
			if strings.Contains(r.details, "owner") {
				t.Fatalf("the typed name is in the details: %+v", r)
			}
		}
		return out
	}
	if got := strings.Join(actors(), ", "); got != "anonymous failed, owner ok" {
		t.Fatalf("actors: %s", got)
	}

	// With two-factor sign-in on: a wrong code stays anonymous, the right one names the user.
	c := sessionCookieOf(t, e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"owner","password":"` + password + `"}`}))
	csrf := decodeBody(t, e.do(req{method: "GET", path: "/api/session", cookie: c}))["csrf_token"].(string)
	rec := e.do(req{method: "POST", path: "/api/account/2fa/setup", origin: origin, cookie: c, csrf: csrf, body: `{"password":"` + password + `"}`})
	secret := decodeBody(t, rec)["secret"].(string)
	if rec := e.do(req{method: "POST", path: "/api/account/2fa/enable", origin: origin, cookie: c, csrf: csrf, body: `{"code":"` + totpAt(t, secret, 0) + `"}`}); rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	before := len(actors())
	if code := signIn(`{"username":"owner","password":"` + password + `","code":"000000"}`); code != 401 {
		t.Fatalf("wrong code: %d", code)
	}
	// The code used to switch it on works only once: the next step's code signs in.
	if code := signIn(`{"username":"owner","password":"` + password + `","code":"` + totpAt(t, secret, 1) + `"}`); code != 200 {
		t.Fatalf("with code: %d", code)
	}
	// Failed anonymous attempts are summed into the row of the same kind (throttled audit), so
	// the wrong code adds no row of its own; it never adds one naming the user either.
	got := actors()
	if strings.Join(got[before:], ", ") != "owner ok" || strings.Contains(strings.Join(got, ","), "owner failed") {
		t.Fatalf("actors with 2FA: %v", got)
	}
	if e.auditCount("auth.login", "failed", `"count":2`) != 1 {
		t.Fatal("the wrong code was not counted with the earlier failed sign-in")
	}
}
