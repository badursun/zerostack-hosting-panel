package control

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/netx"
)

const sessionCookie = "__Host-zs_session"

// devSessionCookie is used only with ZEROSTACK_DEV (panel host localhost over plain HTTP):
// some browsers refuse Secure cookies on http://localhost, and __Host- requires Secure.
const devSessionCookie = "zs_session_dev"

func (s *Server) cookieName() string {
	if s.cfg.DevMode {
		return devSessionCookie
	}
	return sessionCookie
}

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"font-src 'self'; worker-src 'self' blob:; connect-src 'self'; object-src 'none'; " +
	"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// pageCSP is the policy of the panel page itself: like csp, plus <style> elements carrying
// the page's nonce and inline style attributes, both needed by the code editor (Monaco renders
// lines with positioned style attributes and creates its theme styles at runtime). Scripts
// stay restricted to 'self'. The preview host may be framed for site thumbnails, which are
// sandboxed documents of another origin (ADR-0016).
func (s *Server) pageCSP(nonce string) string {
	policy := strings.Replace(csp, "style-src 'self'", "style-src 'self' 'nonce-"+nonce+"'; style-src-attr 'unsafe-inline'", 1)
	// Same-origin frames are the holding page preview (the document has no script); the
	// preview host stays allowed for site thumbnails (ADR-0016).
	policy += "; frame-src 'self'"
	if s.cfg.PreviewHost != "" {
		policy += " " + s.cfg.PreviewURL
	}
	return policy
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if s.cfg.HSTS && !s.cfg.DevMode {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func hostname(hostport string) string {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	}
	return strings.TrimSuffix(strings.ToLower(h), ".")
}

// hostLock answers 404 to anything not addressed to the panel host. X-Forwarded-Host is only
// considered from a trusted proxy, and then must also name the panel host.
func (s *Server) hostLock(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.addressedToPanel(r) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// addressedToPanel reports whether a request names the panel host (ZEROSTACK_PANEL_HOST), in
// Host and, from a trusted proxy, in X-Forwarded-Host.
func (s *Server) addressedToPanel(r *http.Request) bool {
	ok := hostname(r.Host) == s.cfg.PanelHost
	if fwd := r.Header.Get("X-Forwarded-Host"); ok && fwd != "" && s.proxies.IsTrustedPeer(r) {
		first, _, _ := strings.Cut(fwd, ",")
		ok = hostname(strings.TrimSpace(first)) == s.cfg.PanelHost
	}
	return ok
}

// originAllowed implements the strict Origin check for state-changing requests.
func (s *Server) originAllowed(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if origin == "https://"+s.cfg.PanelHost {
		return true
	}
	if s.cfg.DevMode {
		u, err := url.Parse(origin)
		return err == nil && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
	}
	return false
}

type ctxKey int

const sessionKey ctxKey = 1

func sessionID(r *http.Request) string {
	v, _ := r.Context().Value(sessionKey).(string)
	return v
}

func (s *Server) clientIP(r *http.Request) string {
	return netx.Truncate(s.proxies.ClientIP(r))
}

// guard wraps a route with the protections its definition asks for.
func (s *Server) guard(rt route) http.Handler {
	mutating := rt.method != http.MethodGet && rt.method != http.MethodHead
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mutating && !s.originAllowed(r) {
			writeError(w, http.StatusForbidden, "request.origin", nil)
			return
		}
		if rt.auth {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				writeError(w, http.StatusForbidden, "request.origin", nil)
				return
			}
			c, err := r.Cookie(s.cookieName())
			if err != nil || s.auth.Touch(r.Context(), c.Value) != nil {
				writeError(w, http.StatusUnauthorized, "auth.required", nil)
				return
			}
			if mutating && !s.auth.CheckCSRF(c.Value, r.Header.Get("X-CSRF-Token")) {
				writeError(w, http.StatusForbidden, "request.csrf", nil)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), sessionKey, c.Value))
		}
		rt.handler(w, r)
	})
}

func (s *Server) setSessionCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: id, Path: "/", Secure: !s.cfg.DevMode, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(s.cfg.SessionMax.Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: "", Path: "/", Secure: !s.cfg.DevMode, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
}
