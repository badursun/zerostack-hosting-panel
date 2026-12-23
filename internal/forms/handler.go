package forms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const (
	pathHelper = "/_zerostack/form-helper.js"
	pathToken  = "/_zerostack/form/token"
	pathForm   = "/_zerostack/form"
)

var reservedFields = map[string]bool{
	"_zs_token": true, "_zs_trap": true, "_zs_page": true, "cf-turnstile-response": true,
}

// Handler returns the public forms listener handler. It has no panel routes, sessions or
// cookies; everything is addressed by the site host.
func (s *Service) Handler() http.Handler { return http.HandlerFunc(s.servePublic) }

func (s *Service) servePublic(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")

	if err := s.Unavailable(); err != nil {
		if wantsJSON(r) {
			writeFormJSON(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]string{"code": "form.unavailable"}})
		} else {
			s.writePage(w, r, SiteInfo{PublicLang: i18n.Source}, http.StatusServiceUnavailable, "forms.error.title", "forms.error.unavailable")
		}
		return
	}

	switch r.URL.Path {
	case pathHelper, pathToken, pathForm:
	default:
		http.NotFound(w, r)
		return
	}
	host, ok := normalizeHost(r.Host)
	if !ok {
		http.NotFound(w, r)
		return
	}
	site, ok := s.lookupSite(r.Context(), host)
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch r.URL.Path {
	case pathHelper:
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		if !s.allowStaticRequest(w, r, site) {
			return
		}
		s.serveHelper(w, r)
	case pathToken:
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		if !s.allowStaticRequest(w, r, site) {
			return
		}
		s.serveToken(w, r, site)
	case pathForm:
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		s.serveSubmit(w, r, site, host)
	}
}

// allowStaticRequest limits the token and the helper by address only: 30 at once, then 1 every
// 2 s. Both are answered from memory. A limit shared by the site would let a few addresses that
// ask all the time keep the token from every visitor. Over the limit: 429 with Retry-After.
func (s *Service) allowStaticRequest(w http.ResponseWriter, r *http.Request, site SiteInfo) bool {
	ip := s.visitorIP(r)
	ipKey := "ip:" + ip.String()
	if !ip.IsValid() {
		ipKey = "ip:invalid"
	}
	if ok, wait := s.staticAddr.take(ipKey); !ok {
		writeRetryAfter(w, wait)
		s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
		return false
	}
	return true
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func (s *Service) serveHelper(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("ETag", s.helperETag)
	if matchETag(r.Header.Get("If-None-Match"), s.helperETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method != http.MethodHead {
		_, _ = w.Write(s.helper)
	}
}

func matchETag(header, etag string) bool {
	for part := range strings.SplitSeq(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || part == etag || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}

func (s *Service) serveToken(w http.ResponseWriter, r *http.Request, site SiteInfo) {
	w.Header().Set("Cache-Control", "no-store")
	writeFormJSON(w, http.StatusOK, map[string]string{
		"token":     s.IssueToken(site.ID),
		"turnstile": site.Settings.TurnstileSiteKey,
	})
}

func writeFormJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json")
}

func (s *Service) writeError(w http.ResponseWriter, r *http.Request, site SiteInfo, status int, code string) {
	if wantsJSON(r) {
		writeFormJSON(w, status, map[string]any{"error": map[string]string{"code": code}})
		return
	}
	s.writePage(w, r, site, status, "forms.error.title", "forms.error."+strings.TrimPrefix(code, "form."))
}

// writeTokenError answers a refused token. When renewed is non-empty the signature was right
// for the site and the next token keeps the original "since".
func (s *Service) writeTokenError(w http.ResponseWriter, r *http.Request, site SiteInfo, renewed string) {
	if !wantsJSON(r) {
		s.writeError(w, r, site, http.StatusBadRequest, "form.token")
		return
	}
	body := map[string]any{"error": map[string]string{"code": "form.token"}}
	if renewed != "" {
		body["token"] = renewed
	}
	writeFormJSON(w, http.StatusBadRequest, body)
}

const formPageTemplate = `<!doctype html><html lang="{lang}"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">` +
	`<title>{title}</title><style>html{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;` +
	`place-items:center;font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:Canvas;` +
	`color:CanvasText}main{padding:2rem;max-width:32rem;text-align:center}h1{font-size:1.5rem;font-weight:600;` +
	`margin:0 0 .5rem}p{margin:0;opacity:.7}</style></head><body><main><h1>{title}</h1><p>{body}</p></main></body></html>`

func (s *Service) writePage(w http.ResponseWriter, r *http.Request, site SiteInfo, status int, titleKey, bodyKey string) {
	lang, vary := chooseLang(site.PublicLang, r.Header.Get("Accept-Language"), s.cats.Languages())
	h := w.Header()
	if vary {
		h.Add("Vary", "Accept-Language")
	}
	body := strings.NewReplacer(
		"{lang}", html.EscapeString(lang),
		"{title}", html.EscapeString(s.cats.T(lang, titleKey)),
		"{body}", html.EscapeString(s.cats.T(lang, bodyKey)),
	).Replace(formPageTemplate)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func chooseLang(setting, accept string, langs []string) (string, bool) {
	if setting != "" && setting != "auto" {
		for _, l := range langs {
			if l == setting {
				return setting, false
			}
		}
		return i18n.Source, false
	}
	type pref struct {
		lang  string
		q     float64
		order int
	}
	var prefs []pref
	for i, part := range strings.Split(accept, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag, params, _ := strings.Cut(part, ";")
		tag = strings.ToLower(strings.TrimSpace(tag))
		q := 1.0
		if params != "" {
			for _, p := range strings.Split(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
						q = f
					}
				}
			}
		}
		if q <= 0 {
			continue
		}
		base := tag
		if lang, _, ok := strings.Cut(tag, "-"); ok {
			base = lang
		}
		for _, l := range langs {
			if base == l {
				prefs = append(prefs, pref{l, q, i})
				break
			}
		}
	}
	best, bestQ, bestOrder := "", -1.0, 0
	for _, p := range prefs {
		if p.q > bestQ || (p.q == bestQ && p.order < bestOrder) {
			best, bestQ, bestOrder = p.lang, p.q, p.order
		}
	}
	if best != "" {
		return best, true
	}
	return i18n.Source, true
}

func (s *Service) respondSent(w http.ResponseWriter, r *http.Request, site SiteInfo) {
	if wantsJSON(r) {
		writeFormJSON(w, http.StatusOK, map[string]string{"status": "sent"})
		return
	}
	if site.Settings.ThanksPath != "" {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", site.Settings.ThanksPath)
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	s.writePage(w, r, site, http.StatusOK, "forms.sent.title", "forms.sent.body")
}

type parseFailure struct {
	code string
}

func (e *parseFailure) Error() string { return e.code }

func badRequest() *parseFailure { return &parseFailure{"form.invalid"} }
func tooLarge() *parseFailure   { return &parseFailure{"form.too_large"} }

type submission struct {
	fields   []Field
	reserved map[string]string
}

func maxBytesError(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

func parseSubmission(w http.ResponseWriter, r *http.Request) (*submission, *parseFailure) {
	ct := r.Header.Get("Content-Type")
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return nil, badRequest()
	}
	sub := &submission{fields: []Field{}, reserved: map[string]string{}}
	count := 0
	add := func(name, value string) *parseFailure {
		count++
		if count > MaxFormsPerMessage {
			return tooLarge()
		}
		if !utf8.ValidString(name) || !utf8.ValidString(value) {
			return badRequest()
		}
		if utf8.RuneCountInString(name) > MaxFieldNameRunes || utf8.RuneCountInString(value) > MaxFieldValueRunes {
			return tooLarge()
		}
		name = cleanFieldName(name)
		value = cleanText(value)
		if reservedFields[name] {
			if _, seen := sub.reserved[name]; !seen {
				sub.reserved[name] = value
			}
			return nil
		}
		sub.fields = append(sub.fields, Field{Name: name, Value: value})
		return nil
	}
	switch mt {
	case "application/x-www-form-urlencoded":
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			if maxBytesError(err) {
				return nil, tooLarge()
			}
			return nil, badRequest()
		}
		if len(body) == 0 {
			return sub, nil
		}
		for _, pair := range strings.Split(string(body), "&") {
			if pair == "" {
				continue
			}
			rawName, rawValue, _ := strings.Cut(pair, "=")
			name, err := url.QueryUnescape(rawName)
			if err != nil {
				return nil, badRequest()
			}
			value, err := url.QueryUnescape(rawValue)
			if err != nil {
				return nil, badRequest()
			}
			if ferr := add(name, value); ferr != nil {
				return nil, ferr
			}
		}
	case "multipart/form-data":
		if params["boundary"] == "" {
			return nil, badRequest()
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		mr, err := r.MultipartReader()
		if err != nil {
			if maxBytesError(err) {
				return nil, tooLarge()
			}
			return nil, badRequest()
		}
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				if maxBytesError(err) {
					return nil, tooLarge()
				}
				return nil, badRequest()
			}
			if part.FileName() != "" {
				part.Close()
				return nil, badRequest()
			}
			data, err := io.ReadAll(part)
			part.Close()
			if err != nil {
				if maxBytesError(err) {
					return nil, tooLarge()
				}
				return nil, badRequest()
			}
			if ferr := add(part.FormName(), string(data)); ferr != nil {
				return nil, ferr
			}
		}
	default:
		return nil, badRequest()
	}
	return sub, nil
}

func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

func cleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevCR := false
	for _, r := range s {
		switch {
		case r == '\r':
			if !prevCR {
				b.WriteByte('\n')
			}
			prevCR = true
		case r == '\n':
			if prevCR {
				prevCR = false
				continue
			}
			b.WriteByte('\n')
		default:
			prevCR = false
			switch {
			case r == '\t':
				b.WriteRune(r)
			case unicode.IsControl(r) || isBidiControl(r):
				continue
			default:
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// cleanFieldName makes a field name one line and removes control and bidi characters.
func cleanFieldName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r) || isBidiControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// cleanPage keeps only the path on the site: no query, fragment, scheme or other host.
func cleanPage(raw, siteHost string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" {
		return "/"
	}
	if u.Host != "" {
		h, ok := normalizeHost(u.Host)
		if !ok || !strings.EqualFold(h, strings.TrimSuffix(strings.ToLower(siteHost), ".")) {
			return "/"
		}
	}
	p := u.Path
	if p == "" || !strings.HasPrefix(p, "/") {
		return "/"
	}
	var b strings.Builder
	for _, r := range p {
		if unicode.IsControl(r) || isBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	p = b.String()
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return truncateRunes(p, 500)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

var linkRe = regexp.MustCompile(`(?i)(?:https?://|www\.)[^\s]*`)

func countLinks(text string) int {
	return len(linkRe.FindAllStringIndex(text, -1))
}

func (s *Service) serveSubmit(w http.ResponseWriter, r *http.Request, site SiteInfo, host string) {
	// Answers given before the body is read close the connection. Otherwise the server waits for the
	// rest of the body first, and a slow sender is held instead of refused.
	w.Header().Set("Connection", "close")

	// 2. Origin (headers only, before anything reads a body). Without a usable origin, a browser
	// that says the post comes from another site is refused: a sandboxed frame hides its origin
	// as "null". A site's own form under a no-referrer policy also sends "null", but as
	// same-origin; a page of another domain of the same site names that domain as its origin.
	noBrowser := false
	originHeader := strings.TrimSpace(r.Header.Get("Origin"))
	if originHeader == "" || strings.EqualFold(originHeader, "null") {
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			s.writeError(w, r, site, http.StatusForbidden, "form.origin")
			return
		}
		noBrowser = true
	} else {
		u, err := url.Parse(originHeader)
		originHost := ""
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			originHost = u.Hostname()
		}
		if originHost == "" || !s.hostBelongsToSite(originHost, site.ID) {
			s.writeError(w, r, site, http.StatusForbidden, "form.origin")
			return
		}
	}

	// 3. Visitor address.
	ip := s.visitorIP(r)
	ipStr := ip.String()
	if !ip.IsValid() {
		ipStr = "invalid"
	}
	subnetKey := ""
	if subnet, ok := canonicalSubnet(ip); ok {
		subnetKey = subnet.String()
	}

	// 4. Request buckets: address 6 burst then 1/min; site 120 burst then 20/s. The address is tight so
	// that an attack from some hundred addresses uses itself up and leaves the site to its visitors.
	if ok, wait := s.requestAddr.take("ip:" + ipStr); !ok {
		writeRetryAfter(w, wait)
		s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
		return
	}
	if subnetKey != "" {
		if ok, wait := s.requestSubnet.take("ip48:" + subnetKey); !ok {
			writeRetryAfter(w, wait)
			s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
			return
		}
	}
	if ok, wait := s.requestSite.take("site:" + site.ID); !ok {
		writeRetryAfter(w, wait)
		s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
		return
	}

	// 5. Body read places: 3 per address, 40 per site and per IPv6 /48, 200 for all. A body
	// must arrive within bodyReadTimeout so slow connections cannot hold the places.
	releaseBody, ok := s.acquireBodySlots(ipStr, subnetKey, site.ID)
	if !ok {
		s.writeError(w, r, site, http.StatusServiceUnavailable, "form.busy")
		return
	}
	s.bodyReads.Add(1)
	rc := http.NewResponseController(w)
	deadline := rc.SetReadDeadline(time.Now().Add(bodyReadTimeout)) == nil
	sub, perr := parseSubmission(w, r)
	if deadline {
		_ = rc.SetReadDeadline(time.Time{})
	}
	releaseBody()
	s.bodyReads.Add(-1)
	if perr != nil {
		if perr.code == "form.too_large" {
			s.writeError(w, r, site, http.StatusRequestEntityTooLarge, perr.code)
		} else {
			s.writeError(w, r, site, http.StatusBadRequest, perr.code)
		}
		return
	}
	w.Header().Del("Connection")

	// 6. Work places: 4 per site, 32 for all, taken only now that the body is in hand.
	releaseWork, ok := s.conc.acquire(site.ID)
	if !ok {
		s.writeError(w, r, site, http.StatusServiceUnavailable, "form.busy")
		return
	}
	defer releaseWork()

	now := s.now()
	nowMs := now.UnixMilli()

	// Trap: a filled field answers "sent", is counted, and stores nothing.
	if trap := sub.reserved["_zs_trap"]; trap != "" {
		if err := s.recordTrap(r.Context(), site.ID, now); err != nil {
			s.log.Warn("could not record trap count", "site", site.ID, "error", err)
		}
		s.respondSent(w, r, site)
		return
	}

	// Token: missing means no JavaScript (quarantine); a rightly signed but refused token
	// gets a renewed one; a forged or other-site token is simply refused.
	quarantineReason := ""
	tokenVal := sub.reserved["_zs_token"]
	if tokenVal == "" {
		quarantineReason = "no_token"
	} else {
		chk := s.ConsumeToken(site.ID, tokenVal)
		if !chk.OK {
			s.writeTokenError(w, r, site, chk.Renewed)
			return
		}
		if nowMs-chk.Since < tooFastWindow.Milliseconds() {
			quarantineReason = "too_fast"
		}
	}

	// Turnstile when the site uses it.
	if site.Settings.TurnstileSiteKey != "" {
		response := sub.reserved["cf-turnstile-response"]
		if response == "" {
			s.writeError(w, r, site, http.StatusBadRequest, "form.challenge")
			return
		}
		secret, err := s.turnstileSecret(r.Context(), site.ID)
		if err != nil {
			s.recordTurnstileIssue(r.Context(), site.ID, TurnstileProblemMissingSecret)
			if errors.Is(err, secrets.ErrNotFound) {
				if quarantineReason == "" {
					quarantineReason = "turnstile_unavailable"
				}
			} else {
				s.log.Warn("could not read Turnstile secret", "site", site.ID, "error", err)
				if quarantineReason == "" {
					quarantineReason = "turnstile_unavailable"
				}
			}
		} else {
			vctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			ans, verr := s.turnstile(vctx, secret, response)
			cancel()
			switch {
			case verr != nil || ans.Failed():
				s.recordTurnstileIssue(r.Context(), site.ID, TurnstileProblemUnreachable)
				if quarantineReason == "" {
					quarantineReason = "turnstile_unavailable"
				}
			case ans.Success:
				ansHost, ok := normalizeHost(ans.Hostname)
				if !ok || !s.hostBelongsToSite(ansHost, site.ID) {
					s.writeError(w, r, site, http.StatusBadRequest, "form.challenge")
					return
				}
				s.goodTurnstileAnswer(r.Context(), site.ID)
			case ans.SecretInvalid():
				// A wrong widget secret is a configuration problem: keep the message and
				// warn in the panel instead of refusing every visitor silently.
				s.recordTurnstileIssue(r.Context(), site.ID, TurnstileProblemInvalidSecret)
				if quarantineReason == "" {
					quarantineReason = "turnstile_unavailable"
				}
			default:
				s.writeError(w, r, site, http.StatusBadRequest, "form.challenge")
				return
			}
		}
	}

	ipHash, err := s.ipHash(r.Context(), ip, now)
	if err != nil {
		s.log.Error("forms address hash failed", "site", site.ID, "error", err)
		s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
		return
	}

	// Messages one address may leave: 3 burst then 1/5 min, 10 a day.
	dayStartMs := dayStart(now, s.loc).UnixMilli()
	var dayCount int
	if err := s.store.R.QueryRowContext(r.Context(), `SELECT count(*) FROM form_messages WHERE ip_hash = ? AND received_at >= ?`,
		ipHash, dayStartMs).Scan(&dayCount); err != nil {
		s.log.Error("forms count lookup failed", "site", site.ID, "error", err)
		s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
		return
	}
	if dayCount >= maxMessagesPerDay {
		nextDay := dayStart(now, s.loc).AddDate(0, 0, 1)
		writeRetryAfter(w, nextDay.Sub(now))
		s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
		return
	}
	if subnetKey != "" {
		if ok, wait := s.messageSubnet.take("ip48:" + subnetKey); !ok {
			writeRetryAfter(w, wait)
			s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
			return
		}
	}
	if ok, wait := s.messageAddr.take("ip:" + ipStr); !ok {
		writeRetryAfter(w, wait)
		s.writeError(w, r, site, http.StatusTooManyRequests, "form.busy")
		return
	}

	// Quarantine conditions.
	text := fieldText(sub.fields)
	textHash := s.hashText(text)
	if quarantineReason == "" {
		switch {
		case noBrowser:
			quarantineReason = "no_browser"
		case countLinks(text) > maxLinks:
			quarantineReason = "links"
		default:
			var dup int
			if err := s.store.R.QueryRowContext(r.Context(), `SELECT count(*) FROM form_messages
				WHERE site_id = ? AND text_hash = ? AND received_at >= ?`, site.ID, textHash, dayStartMs).Scan(&dup); err != nil {
				s.log.Error("forms duplicate lookup failed", "site", site.ID, "error", err)
				s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
				return
			}
			if dup >= 2 {
				quarantineReason = "duplicate"
				break
			}
			var siteCount int
			if err := s.store.R.QueryRowContext(r.Context(), `SELECT count(*) FROM form_messages
				WHERE site_id = ? AND received_at >= ? AND state != 'quarantine'`, site.ID, dayStartMs).Scan(&siteCount); err != nil {
				s.log.Error("forms site count lookup failed", "site", site.ID, "error", err)
				s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
				return
			}
			if siteCount >= siteDailyQuarantine {
				quarantineReason = "site_limit"
			}
		}
	}

	state := StateWaiting
	nextAt := nowMs
	if quarantineReason != "" {
		state = StateQuarantine
		nextAt = 0
	}
	fieldsEnc, size, err := s.encryptFields(site.ID, sub.fields)
	if err != nil {
		s.log.Error("forms encrypt failed", "site", site.ID, "error", err)
		s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
		return
	}
	msg := Message{
		SiteID: site.ID, ReceivedAt: nowMs, State: state, Reason: quarantineReason,
		Page: cleanPage(sub.reserved["_zs_page"], host), Size: int64(size),
		IPHash: ipHash, NextAt: nextAt, TextHash: textHash,
	}
	if _, err := s.store.insertMessage(r.Context(), &msg, fieldsEnc); err != nil {
		if errors.Is(err, ErrStorageFull) {
			s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
			return
		}
		s.log.Error("forms store failed", "site", site.ID, "error", err)
		s.writeError(w, r, site, http.StatusServiceUnavailable, "form.unavailable")
		return
	}
	if state == StateWaiting {
		s.wakeDelivery()
	}
	s.respondSent(w, r, site)
}

func (s *Service) recordTrap(ctx context.Context, site string, now time.Time) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO form_trap_counts (site_id, day, count) VALUES (?, ?, 1)
			ON CONFLICT(site_id, day) DO UPDATE SET count = count + 1`, site, dayKey(now, s.loc))
		return err
	})
}

// acquireBodySlots takes the address, site and IPv6 /48 body read places, releasing any
// already taken places when a later limit refuses the request.
func (s *Service) acquireBodySlots(ip, subnet, site string) (func(), bool) {
	releaseAddr, ok := s.bodySlots.acquire(ip)
	if !ok {
		return nil, false
	}
	releaseSite, ok := s.siteBodySlots.acquire(site)
	if !ok {
		releaseAddr()
		return nil, false
	}
	var releaseSubnet func()
	if subnet != "" {
		releaseSubnet, ok = s.subnetBodySlots.acquire(subnet)
		if !ok {
			releaseSite()
			releaseAddr()
			return nil, false
		}
	}
	return func() {
		if releaseSubnet != nil {
			releaseSubnet()
		}
		releaseSite()
		releaseAddr()
	}, true
}

func writeRetryAfter(w http.ResponseWriter, wait time.Duration) {
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
}
