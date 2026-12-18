package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

type fakeCFAccount struct {
	status           string // active, disabled, verify_denied (verify fails but zones works)
	zones            []cloudflare.Zone
	sslModes         map[string]string
	sslFail          map[string]int            // zone id -> HTTP status for settings/ssl
	dnsFail          map[string]int            // zone id -> HTTP status for dns_records GET
	zonesFail        int                       // HTTP status for /zones (0 = none)
	records          map[string][]fakeCFRecord // zone id -> records
	missing          map[string]bool           // permission keys: zone_read, ssl_read, dns_read, dns_write, cache_purge
	purgeFail        map[string]int            // zone id -> HTTP status to return
	dnsWriteStatus   int                       // HTTP status for every DNS record write (0 = ok)
	dnsWriteFailAt   int                       // fail the Nth DNS record write (1-based) with 500
	dnsWriteFailFrom int                       // fail every DNS record write from this count on
	onPurge          func(zone string)         // test hook, called without the fake's lock
}

type fakeCFRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content,omitempty"`
	TTL     int    `json:"ttl,omitempty"`
	Proxied bool   `json:"proxied"`
}

type fakeCFDNSWrite struct {
	Method string
	Zone   string
	ID     string
	Body   map[string]any
}

type fakeCFPurge struct {
	token string
	zone  string
	hosts []string
}

type fakeCloudflare struct {
	t             *testing.T
	mu            sync.Mutex
	accounts      map[string]*fakeCFAccount // token -> account
	purges        []fakeCFPurge
	dnsWrites     []fakeCFDNSWrite
	dnsWriteCount int
	nextRec       int
	srv           *httptest.Server
}

func newFakeCloudflare(t *testing.T) *fakeCloudflare {
	t.Helper()
	f := &fakeCloudflare{t: t, accounts: map[string]*fakeCFAccount{}}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCloudflare) add(token string, acct *fakeCFAccount) {
	if acct.status == "" {
		acct.status = "active"
	}
	if acct.sslModes == nil {
		acct.sslModes = map[string]string{}
	}
	if acct.records == nil {
		acct.records = map[string][]fakeCFRecord{}
	}
	if acct.missing == nil {
		acct.missing = map[string]bool{}
	}
	if acct.purgeFail == nil {
		acct.purgeFail = map[string]int{}
	}
	if acct.sslFail == nil {
		acct.sslFail = map[string]int{}
	}
	if acct.dnsFail == nil {
		acct.dnsFail = map[string]int{}
	}
	f.mu.Lock()
	f.accounts[token] = acct
	f.mu.Unlock()
}

func (f *fakeCloudflare) purgeCalls() []fakeCFPurge {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCFPurge(nil), f.purges...)
}

func writeCFJSON(w http.ResponseWriter, status int, success bool, errs []map[string]any, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": success, "errors": errs, "messages": []any{}, "result": result})
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	acct := f.accounts[token]
	f.mu.Unlock()
	if acct == nil {
		writeCFJSON(w, 401, false, []map[string]any{{"code": 1000, "message": "Invalid API Token"}}, nil)
		return
	}
	path := r.URL.Path
	if path == "/user/tokens/verify" {
		if acct.status == "invalid" || acct.status == "verify_denied" {
			writeCFJSON(w, 401, false, []map[string]any{{"code": 1000, "message": "Invalid API Token"}}, nil)
			return
		}
		writeCFJSON(w, 200, true, nil, map[string]any{"id": "tok-" + token, "status": acct.status, "expires_on": nil})
		return
	}
	if acct.status == "disabled" || acct.status == "invalid" {
		writeCFJSON(w, 401, false, []map[string]any{{"code": 1000, "message": "Invalid API Token"}}, nil)
		return
	}
	switch {
	case path == "/zones" && r.Method == http.MethodGet:
		if acct.zonesFail != 0 {
			writeCFJSON(w, acct.zonesFail, false, []map[string]any{{"code": 10000, "message": "simulated zones failure"}}, nil)
			return
		}
		if acct.missing["zone_read"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Zone Read"}}, nil)
			return
		}
		writeCFJSON(w, 200, true, nil, acct.zones)
	case strings.HasPrefix(path, "/zones/") && strings.HasSuffix(path, "/settings/ssl"):
		if acct.missing["ssl_read"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Zone Settings Read"}}, nil)
			return
		}
		zid := strings.TrimSuffix(strings.TrimPrefix(path, "/zones/"), "/settings/ssl")
		if fail := acct.sslFail[zid]; fail != 0 {
			writeCFJSON(w, fail, false, []map[string]any{{"code": 10000, "message": "simulated ssl failure"}}, nil)
			return
		}
		writeCFJSON(w, 200, true, nil, map[string]any{"id": "ssl", "value": acct.sslModes[zid]})
	case strings.HasPrefix(path, "/zones/") && strings.Contains(path, "/dns_records"):
		f.serveCFDNS(w, r, token, acct)
		return
	case strings.HasPrefix(path, "/zones/") && strings.HasSuffix(path, "/purge_cache") && r.Method == http.MethodPost:
		if acct.missing["cache_purge"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Cache Purge"}}, nil)
			return
		}
		zid := strings.TrimSuffix(strings.TrimPrefix(path, "/zones/"), "/purge_cache")
		var body struct {
			Hosts []string `json:"hosts"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Hosts) == 0 {
			writeCFJSON(w, 400, false, []map[string]any{{"code": 1012, "message": "nothing to purge"}}, nil)
			return
		}
		f.mu.Lock()
		f.purges = append(f.purges, fakeCFPurge{token: token, zone: zid, hosts: body.Hosts})
		fail := acct.purgeFail[zid]
		hook := acct.onPurge
		f.mu.Unlock()
		if hook != nil {
			hook(zid)
		}
		if fail != 0 {
			if fail == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "9")
			}
			writeCFJSON(w, fail, false, []map[string]any{{"code": 10000, "message": "simulated purge failure"}}, nil)
			return
		}
		writeCFJSON(w, 200, true, nil, map[string]any{"id": "purge"})
	default:
		writeCFJSON(w, 404, false, []map[string]any{{"code": 7003, "message": "Could not route"}}, nil)
	}
}

func (f *fakeCloudflare) dnsWriteLog() []fakeCFDNSWrite {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCFDNSWrite(nil), f.dnsWrites...)
}

func (f *fakeCloudflare) serveCFDNS(w http.ResponseWriter, r *http.Request, token string, acct *fakeCFAccount) {
	rest := strings.TrimPrefix(r.URL.Path, "/zones/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != "dns_records" || len(parts) > 3 {
		writeCFJSON(w, 404, false, []map[string]any{{"code": 7003, "message": "Could not route"}}, nil)
		return
	}
	zid := parts[0]
	rid := ""
	if len(parts) == 3 {
		rid = parts[2]
	}
	if r.Method == http.MethodGet && rid == "" {
		if acct.missing["dns_read"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing DNS Read"}}, nil)
			return
		}
		if fail := acct.dnsFail[zid]; fail != 0 {
			writeCFJSON(w, fail, false, []map[string]any{{"code": 10000, "message": "simulated dns failure"}}, nil)
			return
		}
		name := r.URL.Query().Get("name")
		f.mu.Lock()
		var out []fakeCFRecord
		for _, rec := range acct.records[zid] {
			if name == "" || strings.EqualFold(strings.TrimSuffix(rec.Name, "."), name) {
				out = append(out, rec)
			}
		}
		f.mu.Unlock()
		writeCFJSON(w, 200, true, nil, out)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		writeCFJSON(w, 405, false, []map[string]any{{"code": 10000, "message": "method not allowed"}}, nil)
		return
	}
	if acct.missing["dns_write"] {
		writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing DNS Edit"}}, nil)
		return
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if body == nil {
		body = map[string]any{}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dnsWriteCount++
	f.dnsWrites = append(f.dnsWrites, fakeCFDNSWrite{Method: r.Method, Zone: zid, ID: rid, Body: body})
	fail := acct.dnsWriteStatus
	if acct.dnsWriteFailAt > 0 && f.dnsWriteCount == acct.dnsWriteFailAt {
		fail = http.StatusInternalServerError
	}
	if acct.dnsWriteFailFrom > 0 && f.dnsWriteCount >= acct.dnsWriteFailFrom {
		fail = http.StatusInternalServerError
	}
	if fail != 0 {
		writeCFJSON(w, fail, false, []map[string]any{{"code": 10000, "message": "simulated dns write failure"}}, nil)
		return
	}
	records := acct.records[zid]
	str := func(k string) string { v, _ := body[k].(string); return v }
	switch r.Method {
	case http.MethodPost:
		typ := strings.ToUpper(str("type"))
		name := str("name")
		content := str("content")
		if typ == "" || name == "" || content == "" {
			writeCFJSON(w, 400, false, []map[string]any{{"code": 10000, "message": "invalid record"}}, nil)
			return
		}
		for _, rec := range records {
			if strings.EqualFold(rec.Name, name) && (typ == "CNAME") != (rec.Type == "CNAME") {
				writeCFJSON(w, 400, false, []map[string]any{{"code": 81053, "message": "An A, AAAA, or CNAME record with that host already exists."}}, nil)
				return
			}
		}
		f.nextRec++
		ttl := 1
		if v, ok := body["ttl"].(float64); ok && v > 0 {
			ttl = int(v)
		}
		proxied, _ := body["proxied"].(bool)
		rec := fakeCFRecord{ID: fmt.Sprintf("rec-%d", f.nextRec), Type: typ, Name: name, Content: content, TTL: ttl, Proxied: proxied}
		acct.records[zid] = append(records, rec)
		writeCFJSON(w, 200, true, nil, rec)
	case http.MethodPatch:
		for i := range records {
			if records[i].ID != rid {
				continue
			}
			if v, ok := body["content"].(string); ok {
				records[i].Content = v
			}
			if v, ok := body["type"].(string); ok {
				records[i].Type = strings.ToUpper(v)
			}
			if v, ok := body["name"].(string); ok {
				records[i].Name = v
			}
			if v, ok := body["ttl"].(float64); ok {
				records[i].TTL = int(v)
			}
			if v, ok := body["proxied"].(bool); ok {
				records[i].Proxied = v
			}
			acct.records[zid] = records
			writeCFJSON(w, 200, true, nil, records[i])
			return
		}
		writeCFJSON(w, 404, false, []map[string]any{{"code": 81044, "message": "Record does not exist"}}, nil)
	case http.MethodDelete:
		for i := range records {
			if records[i].ID == rid {
				removed := records[i]
				acct.records[zid] = append(records[:i], records[i+1:]...)
				writeCFJSON(w, 200, true, nil, map[string]any{"id": removed.ID})
				return
			}
		}
		writeCFJSON(w, 404, false, []map[string]any{{"code": 81044, "message": "Record does not exist"}}, nil)
	}
}

func newCFEnv(t *testing.T, fake *fakeCloudflare) *env {
	t.Helper()
	e := newEnvWith(t, func(c *config.Config) {
		c.OriginReload = 100 * time.Millisecond
	})
	e.s.cf = cloudflare.NewClient(fake.srv.URL, fake.srv.Client())
	return e
}

func cfPut(e *env, cookie *http.Cookie, csrf, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: "PUT", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
}

func cfPost(e *env, cookie *http.Cookie, csrf, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: "POST", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
}

func TestCloudflareAccountsConnectVerifyDelete(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
	})
	fake.add("tok-disabled", &fakeCFAccount{status: "disabled"})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()

	// Unauthenticated is refused.
	if rec := e.do(req{method: "GET", path: "/api/cloudflare/accounts"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
	rec := e.do(req{method: "GET", path: "/api/cloudflare/accounts", cookie: cookie})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accounts":[]`) {
		t.Fatalf("empty accounts: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-bad","label":"Bad"}`); rec.Code != 422 || errCode(t, rec) != cloudflare.CodeTokenInvalid {
		t.Fatalf("invalid token: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-disabled"}`); rec.Code != 422 || errCode(t, rec) != cloudflare.CodeTokenInactive {
		t.Fatalf("disabled token: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"bad token with spaces"}`); rec.Code != 422 || errCode(t, rec) != cloudflare.CodeTokenInvalid {
		t.Fatalf("malformed token: %d %s", rec.Code, rec.Body.String())
	}

	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid","label":"Production"}`)
	if rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "tok-valid") {
		t.Fatal("token returned by the API")
	}
	var created cfAccountView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.ID, "cf_") || created.Label != "Production" || created.TokenHint == "" {
		t.Fatalf("account view: %+v", created)
	}
	// Reconnecting the same token updates the existing account, not a duplicate.
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid","label":"Prod"}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), created.ID) || !strings.Contains(rec.Body.String(), `"label":"Prod"`) {
		t.Fatalf("reconnect: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/cloudflare/accounts", cookie: cookie})
	if rec.Code != 200 || strings.Count(rec.Body.String(), `"id":"cf_`) != 1 || strings.Contains(rec.Body.String(), "tok-valid") {
		t.Fatalf("accounts list: %d %s", rec.Code, rec.Body.String())
	}
	// Token is encrypted in the secrets table and nowhere in logs or audit details.
	if tok, err := e.s.secrets.Get(ctx, cfTokenSecret(created.ID)); err != nil || tok != "tok-valid" {
		t.Fatalf("stored secret: %q %v", tok, err)
	}
	var plain []byte
	if err := e.s.db.R.QueryRow(`SELECT ciphertext FROM secrets WHERE name = ?`, cfTokenSecret(created.ID)).Scan(&plain); err != nil || strings.Contains(string(plain), "tok-valid") {
		t.Fatal("token stored in plaintext")
	}
	var leak int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE details LIKE '%tok-valid%' OR target LIKE '%tok-valid%'`).Scan(&leak)
	if leak != 0 || strings.Contains(e.logs.String(), "tok-valid") {
		t.Fatalf("token leaked in audit/logs: audit=%d logs=%q", leak, e.logs.String())
	}

	rec = e.do(req{method: "DELETE", path: "/api/cloudflare/accounts/" + created.ID, cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.s.secrets.Get(ctx, cfTokenSecret(created.ID)); err == nil {
		t.Fatal("secret not deleted")
	}
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM cloudflare_accounts`).Scan(&n)
	if n != 0 {
		t.Fatal("account row not deleted")
	}
}

func TestCloudflareSiteStatusZonesSSLProxied(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones: []cloudflare.Zone{
			{ID: "z1", Name: "example.com"},
			{ID: "z2", Name: "sub.example.com"},
		},
		sslModes: map[string]string{"z1": "flexible", "z2": "full"},
		records: map[string][]fakeCFRecord{
			"z1": {{Type: "A", Name: "a.example.com", Proxied: true}, {Type: "A", Name: "c.example.com", Proxied: false}},
			"z2": {{Type: "AAAA", Name: "b.sub.example.com", Proxied: true}},
		},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "CF Site", "a.example.com")
	for _, d := range []string{"c.example.com", "b.sub.example.com", "nozone.example.net"} {
		if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 0)`, d, siteID); err != nil {
			t.Fatal(err)
		}
	}
	// Without accounts configured: status explains configured=false, no zones.
	_, status0 := auditGet(t, e, cookie, "/api/sites/"+siteID+"/cloudflare")
	if status0["configured"] != false || status0["auto_purge"] != false {
		t.Fatalf("unconfigured status: %v", status0)
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid","label":"CF"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	rec, m := auditGet(t, e, cookie, "/api/sites/"+siteID+"/cloudflare")
	if rec.Code != 200 || m["configured"] != true {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	if missing, _ := m["missing_permissions"].([]any); len(missing) != 0 {
		t.Fatalf("missing: %v", m["missing_permissions"])
	}
	var status cfSiteStatus
	raw, _ := json.Marshal(m)
	_ = json.Unmarshal(raw, &status)
	if len(status.Domains) != 4 {
		t.Fatalf("domains: %+v", status.Domains)
	}
	by := map[string]cfDomainStatus{}
	for _, d := range status.Domains {
		by[d.Domain] = d
	}
	a := by["a.example.com"]
	if !a.ZoneFound || a.ZoneID != "z1" || a.SSLMode != "flexible" || a.Proxied == nil || !*a.Proxied || !cbHas(a.Warnings, "ssl_flexible") {
		t.Fatalf("a.example.com: %+v", a)
	}
	if b := by["b.sub.example.com"]; !b.ZoneFound || b.ZoneID != "z2" || b.SSLMode != "full" || b.Proxied == nil || !*b.Proxied {
		t.Fatalf("b.sub.example.com: %+v", b)
	}
	if c := by["c.example.com"]; c.Proxied == nil || *c.Proxied || c.SSLMode != "flexible" {
		t.Fatalf("c.example.com: %+v", c)
	}
	if n := by["nozone.example.net"]; n.ZoneFound || n.Proxied != nil || n.SSLMode != "unknown" {
		t.Fatalf("unmatched domain: %+v", n)
	}
}

func cbHas(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestCloudflareMissingPermissionsAreReported(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-limited", &fakeCFAccount{
		zones:   []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		missing: map[string]bool{"ssl_read": true, "dns_read": true},
	})
	fake.add("tok-nozones", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}, missing: map[string]bool{"zone_read": true}})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "S", "a.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-limited"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	rec, m := auditGet(t, e, cookie, "/api/sites/"+siteID+"/cloudflare")
	if rec.Code != 200 {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var status cfSiteStatus
	raw, _ := json.Marshal(m)
	_ = json.Unmarshal(raw, &status)
	if !cbHas(status.MissingPermissions, "ssl_read") || !cbHas(status.MissingPermissions, "dns_read") {
		t.Fatalf("missing permissions: %v", status.MissingPermissions)
	}
	d := status.Domains[0]
	if !d.ZoneFound || d.Proxied != nil || d.SSLMode != "unknown" ||
		!cbHas(d.Warnings, "missing_permission:ssl_read") || !cbHas(d.Warnings, "missing_permission:dns_read") {
		t.Fatalf("domain with missing permissions: %+v", d)
	}

	// A token without Zone Read still gives a useful answer.
	e2 := newCFEnv(t, fake)
	cookie2, csrf2 := e2.login()
	site2 := e2.createSite(cookie2, csrf2, "S2", "b.example.com")
	if rec := cfPost(e2, cookie2, csrf2, "/api/cloudflare/accounts", `{"token":"tok-nozones"}`); rec.Code != 201 {
		t.Fatalf("connect nozones: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = auditGet(t, e2, cookie2, "/api/sites/"+site2+"/cloudflare")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"zone_read"`) || !strings.Contains(rec.Body.String(), "missing_permission:zone_read") {
		t.Fatalf("zone_read missing: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCloudflareManualPurgeOnlyOwnHosts(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}, {ID: "z2", Name: "other.org"}},
		sslModes:  map[string]string{"z1": "full", "z2": "full"},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()
	site1 := e.createSite(cookie, csrf, "Site 1", "a.example.com")
	if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('www.example.com', ?, 0)`, site1); err != nil {
		t.Fatal(err)
	}
	e.createSite(cookie, csrf, "Site 2", "b.example.com")

	// No connected account: explicit error.
	if rec := cfPost(e, cookie, csrf, "/api/sites/"+site1+"/cloudflare/purge", `{}`); rec.Code != 422 || errCode(t, rec) != cloudflare.CodeNotConfigured {
		t.Fatalf("not configured: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	rec := cfPost(e, cookie, csrf, "/api/sites/"+site1+"/cloudflare/purge", `{}`)
	if rec.Code != 200 {
		t.Fatalf("purge: %d %s", rec.Code, rec.Body.String())
	}
	calls := fake.purgeCalls()
	if len(calls) != 1 || calls[0].zone != "z1" {
		t.Fatalf("purge calls: %+v", calls)
	}
	if strings.Join(calls[0].hosts, ",") != "a.example.com,www.example.com" {
		t.Fatalf("purged hosts: %v", calls[0].hosts)
	}
	// The other site's host in the same zone is never named.
	for _, h := range calls[0].hosts {
		if h == "b.example.com" {
			t.Fatal("foreign host purged")
		}
	}
	_, m := auditGet(t, e, cookie, "/api/sites/"+site1+"/cloudflare")
	if lp, _ := m["last_purge"].(map[string]any); lp == nil || lp["status"] != "accepted" {
		t.Fatalf("last purge: %v", m["last_purge"])
	}
	var purgeAudit int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'cloudflare.purge' AND target = ? AND result = 'ok'`, site1).Scan(&purgeAudit)
	if purgeAudit != 1 {
		t.Fatalf("purge audit rows: %d", purgeAudit)
	}
	if strings.Contains(rec.Body.String(), "tok-valid") || strings.Contains(e.logs.String(), "tok-valid") {
		t.Fatal("token leaked")
	}

	// Partial failure across zones: valid report with one failed zone, last_purge failed.
	if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('m.other.org', ?, 0)`, site1); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].purgeFail["z2"] = http.StatusInternalServerError
	fake.mu.Unlock()
	rec = cfPost(e, cookie, csrf, "/api/sites/"+site1+"/cloudflare/purge", `{}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accepted":false`) || !strings.Contains(rec.Body.String(), `"error":"cloudflare.api"`) {
		t.Fatalf("partial failure: %d %s", rec.Code, rec.Body.String())
	}
	_, m = auditGet(t, e, cookie, "/api/sites/"+site1+"/cloudflare")
	if lp, _ := m["last_purge"].(map[string]any); lp == nil || lp["status"] != "failed" || lp["error"] != "cloudflare.api" {
		t.Fatalf("failed last purge: %v", m["last_purge"])
	}
	// Rate limited zone reports the stable code.
	fake.mu.Lock()
	fake.accounts["tok-valid"].purgeFail["z2"] = http.StatusTooManyRequests
	fake.mu.Unlock()
	rec = cfPost(e, cookie, csrf, "/api/sites/"+site1+"/cloudflare/purge", `{}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"error":"cloudflare.rate_limited"`) {
		t.Fatalf("rate limited: %d %s", rec.Code, rec.Body.String())
	}

	// Site whose domains match no connected zone.
	nozone := e.createSite(cookie, csrf, "NoZone", "unmatched.example.net")
	if rec := cfPost(e, cookie, csrf, "/api/sites/"+nozone+"/cloudflare/purge", `{}`); rec.Code != 422 || errCode(t, rec) != cloudflare.CodeNoZone {
		t.Fatalf("no zone: %d %s", rec.Code, rec.Body.String())
	}
	_ = ctx
}

func deployZip(t *testing.T, e *env, siteID, html string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "site.zip")
	if err := os.WriteFile(path, zipBytes(t, map[string]string{"index.html": html}), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.pub.DeployContent(context.Background(), siteID, path, "replace", "test"); err != nil {
		t.Fatalf("deploy: %v", err)
	}
}

func makeCFPurgeJobsReady(t *testing.T, e *env) {
	t.Helper()
	if _, err := e.s.db.W.Exec(`UPDATE jobs SET run_after = 0 WHERE kind = ? AND state = 'queued'`, CFJobPurge); err != nil {
		t.Fatal(err)
	}
}

func TestCloudflareAutoPurgeDelayDomainChangeSuspendDelete(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		sslModes:  map[string]string{"z1": "full"},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()
	siteID := e.createSite(cookie, csrf, "Auto", "a.example.com")
	e.createSite(cookie, csrf, "Other", "other.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	// Auto purge off: a publication queues no purge job.
	deployZip(t, e, siteID, "v1")
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ?`, CFJobPurge).Scan(&n)
	if n != 0 {
		t.Fatalf("purge job queued with auto_purge off: %d", n)
	}
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"auto_purge":true`) {
		t.Fatalf("enable auto purge: %d %s", rec.Code, rec.Body.String())
	}

	// Publication queues a job scheduled after origin reload + pad.
	before := time.Now().UnixMilli()
	deployZip(t, e, siteID, "v2")
	var runAfter int64
	var key string
	if err := e.s.db.R.QueryRow(`SELECT key, run_after FROM jobs WHERE kind = ? AND state = 'queued' ORDER BY id DESC LIMIT 1`, CFJobPurge).Scan(&key, &runAfter); err != nil {
		t.Fatalf("purge job missing: %v", err)
	}
	if !strings.HasPrefix(key, "cloudflare.purge:"+siteID+":") {
		t.Fatalf("job key %q", key)
	}
	if runAfter < before+900 { // OriginReload 100ms + 1s pad
		t.Fatalf("purge job not delayed: run_after=%d before=%d", runAfter, before)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	calls := fake.purgeCalls()
	if len(calls) != 1 || strings.Join(calls[0].hosts, ",") != "a.example.com" {
		t.Fatalf("first auto purge: %+v", calls)
	}

	// Domain added and removed: the removed host is purged once more through known_hosts.
	details := publish.DetailsInput{Domains: &[]publish.DomainInput{
		{Name: "a.example.com", Primary: true},
		{Name: "x.example.com", Primary: false, Redirect: true},
	}}
	if _, err := e.s.pub.UpdateDetails(ctx, siteID, details); err != nil {
		t.Fatal(err)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	calls = fake.purgeCalls()
	if len(calls) != 2 || strings.Join(calls[1].hosts, ",") != "a.example.com,x.example.com" {
		t.Fatalf("purge after domain add: %+v", calls)
	}
	details = publish.DetailsInput{Domains: &[]publish.DomainInput{{Name: "a.example.com", Primary: true}}}
	if _, err := e.s.pub.UpdateDetails(ctx, siteID, details); err != nil {
		t.Fatal(err)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	calls = fake.purgeCalls()
	if len(calls) != 3 || strings.Join(calls[2].hosts, ",") != "a.example.com,x.example.com" {
		t.Fatalf("removed host not purged: %+v", calls)
	}
	row, _ := e.s.loadCFSite(ctx, siteID)
	if strings.Join(row.KnownHosts, ",") != "a.example.com" {
		t.Fatalf("known hosts after removal: %v", row.KnownHosts)
	}

	// Suspending triggers a purge so visitors stop getting cached pages.
	if err := e.s.pub.SetState(ctx, siteID, "suspended"); err != nil {
		t.Fatal(err)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if calls = fake.purgeCalls(); len(calls) != 4 {
		t.Fatalf("suspend purge missing: %+v", calls)
	}

	// Deleting the site purges its last known hostnames once.
	if err := e.s.pub.Delete(ctx, siteID, "a.example.com"); err != nil {
		t.Fatal(err)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	calls = fake.purgeCalls()
	if len(calls) != 5 || strings.Join(calls[4].hosts, ",") != "a.example.com" {
		t.Fatalf("delete purge missing: %+v", calls)
	}
}

func TestCloudflareDownDoesNotBlockPublicationAndRetries(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		sslModes:  map[string]string{"z1": "full"},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{"z1": http.StatusInternalServerError},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()
	siteID := e.createSite(cookie, csrf, "Down", "a.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":true}`); rec.Code != 200 {
		t.Fatalf("enable: %d", rec.Code)
	}
	// The publication succeeds while Cloudflare rejects every purge.
	deployZip(t, e, siteID, "published while cloudflare is down")
	ix, _, err := e.s.pub.CurrentIndex(ctx, siteID)
	if err != nil || ix == nil || len(ix.Files) == 0 {
		t.Fatalf("publication failed: %v", err)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	row, _ := e.s.loadCFSite(ctx, siteID)
	if row.LastPurgeStatus != "failed" || row.LastPurgeError != "cloudflare.api" {
		t.Fatalf("last purge after failure: %+v", row)
	}
	// The job runner scheduled a retry (still queued with a backoff).
	var state, lastErr string
	_ = e.s.db.R.QueryRow(`SELECT state, last_error FROM jobs WHERE kind = ? ORDER BY id DESC LIMIT 1`, CFJobPurge).Scan(&state, &lastErr)
	if state != "queued" || !strings.Contains(lastErr, "cloudflare") {
		t.Fatalf("retry not scheduled: state=%s err=%q", state, lastErr)
	}
	// Cloudflare recovers: the next attempt succeeds and clears the error.
	fake.mu.Lock()
	fake.accounts["tok-valid"].purgeFail["z1"] = 0
	fake.mu.Unlock()
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	row, _ = e.s.loadCFSite(ctx, siteID)
	if row.LastPurgeStatus != "accepted" || row.LastPurgeError != "" {
		t.Fatalf("last purge after recovery: %+v", row)
	}
	var purgesSeen int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'cloudflare.purge'`).Scan(&purgesSeen)
	_ = secrets.Hint("x")
}

func TestCloudflareAccountsFallbackDeleteMissingAuditAndSecretRollback(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}})
	fake.add("tok-verify-fail", &fakeCFAccount{status: "verify_denied", zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}})
	fake.add("tok-noper", &fakeCFAccount{status: "verify_denied", missing: map[string]bool{"zone_read": true}})
	fake.add("tok-other", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z2", Name: "other.com"}}})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()

	// A token rejected by /user/tokens/verify but able to list zones is accepted.
	rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-verify-fail","label":"Account token"}`)
	if rec.Code != 201 {
		t.Fatalf("fallback verify: %d %s", rec.Code, rec.Body.String())
	}
	var fallback cfAccountView
	_ = json.Unmarshal(rec.Body.Bytes(), &fallback)
	var tokenID string
	_ = e.s.db.R.QueryRow(`SELECT token_id FROM cloudflare_accounts WHERE id = ?`, fallback.ID).Scan(&tokenID)
	if !strings.HasPrefix(tokenID, "sha256:") {
		t.Fatalf("fallback token id: %q", tokenID)
	}
	// Reconnecting the same fallback token matches by the fingerprint.
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-verify-fail","label":"Renamed"}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), fallback.ID) {
		t.Fatalf("fallback reconnect: %d %s", rec.Code, rec.Body.String())
	}

	// Verify fails and /zones is denied too: still rejected.
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-noper"}`); rec.Code != 422 || errCode(t, rec) != cloudflare.CodeTokenInvalid {
		t.Fatalf("unusable token: %d %s", rec.Code, rec.Body.String())
	}

	// Deleting an unknown account is 404.
	rec = e.do(req{method: "DELETE", path: "/api/cloudflare/accounts/cf_missing", cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 404 || errCode(t, rec) != codeCFAccountNotFound {
		t.Fatalf("delete missing: %d %s", rec.Code, rec.Body.String())
	}

	// Connecting succeeds with exactly one audit entry; reconnecting adds one more.
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid","label":"One"}`)
	if rec.Code != 201 {
		t.Fatalf("connect valid: %d %s", rec.Code, rec.Body.String())
	}
	var valid cfAccountView
	_ = json.Unmarshal(rec.Body.Bytes(), &valid)
	countAudits := func() int {
		var n int
		_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'cloudflare.account_connected' AND target = ? AND result = 'ok'`, valid.ID).Scan(&n)
		return n
	}
	if countAudits() != 1 {
		t.Fatalf("success audits after connect: %d", countAudits())
	}
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid","label":"Two"}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"label":"Two"`) {
		t.Fatalf("reconnect valid: %d %s", rec.Code, rec.Body.String())
	}
	if countAudits() != 2 {
		t.Fatalf("success audits after reconnect: %d", countAudits())
	}
	// Updating an existing account when the secret cannot be written keeps the row and old secret.
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER fail_cf_secret_update BEFORE UPDATE ON secrets
		WHEN NEW.name LIKE 'cloudflare.token.%' BEGIN SELECT RAISE(ABORT, 'secret update failed'); END`); err != nil {
		t.Fatal(err)
	}
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid","label":"Three"}`)
	if rec.Code == 201 {
		t.Fatalf("secret update failure accepted: %s", rec.Body.String())
	}
	var rows int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM cloudflare_accounts WHERE id = ?`, valid.ID).Scan(&rows)
	if rows != 1 {
		t.Fatal("existing account row removed after secret update failure")
	}
	if tok, err := e.s.secrets.Get(ctx, cfTokenSecret(valid.ID)); err != nil || tok != "tok-valid" {
		t.Fatalf("old secret lost: %q %v", tok, err)
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER fail_cf_secret_update`); err != nil {
		t.Fatal(err)
	}

	// A new account whose secret cannot be written is rolled back completely.
	var before int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM cloudflare_accounts`).Scan(&before)
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER fail_cf_secret_insert BEFORE INSERT ON secrets
		WHEN NEW.name LIKE 'cloudflare.token.%' BEGIN SELECT RAISE(ABORT, 'secret insert failed'); END`); err != nil {
		t.Fatal(err)
	}
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-other","label":"New"}`)
	if rec.Code == 201 {
		t.Fatalf("secret insert failure accepted: %s", rec.Body.String())
	}
	var after int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM cloudflare_accounts`).Scan(&after)
	if after != before {
		t.Fatalf("orphan account row left: before=%d after=%d", before, after)
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER fail_cf_secret_insert`); err != nil {
		t.Fatal(err)
	}

	// Deleting the existing account works once and is 404 afterwards.
	rec = e.do(req{method: "DELETE", path: "/api/cloudflare/accounts/" + valid.ID, cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "DELETE", path: "/api/cloudflare/accounts/" + valid.ID, cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 404 || errCode(t, rec) != codeCFAccountNotFound {
		t.Fatalf("delete twice: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCloudflarePurgeCoalescingDebounceAndPreserveAutoPurge(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		sslModes:  map[string]string{"z1": "full"},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()
	siteID := e.createSite(cookie, csrf, "Coalesce", "a.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":true}`); rec.Code != 200 {
		t.Fatalf("enable: %d", rec.Code)
	}
	deployZip(t, e, siteID, "v1")
	activeJobs := func() (queued, running int) {
		_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND key LIKE ? AND state = 'queued'`, CFJobPurge, "cloudflare.purge:"+siteID+":%").Scan(&queued)
		_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND key LIKE ? AND state = 'running'`, CFJobPurge, "cloudflare.purge:"+siteID+":%").Scan(&running)
		return
	}
	if q, r := activeJobs(); q != 1 || r != 0 {
		t.Fatalf("after first deploy: queued=%d running=%d", q, r)
	}
	var firstRunAfter int64
	_ = e.s.db.R.QueryRow(`SELECT run_after FROM jobs WHERE kind = ? AND state = 'queued'`, CFJobPurge).Scan(&firstRunAfter)
	time.Sleep(15 * time.Millisecond)
	deployZip(t, e, siteID, "v2")
	mid := time.Now().UnixMilli()
	if q, _ := activeJobs(); q != 1 {
		t.Fatalf("rapid publications created %d queued jobs", q)
	}
	var secondRunAfter int64
	_ = e.s.db.R.QueryRow(`SELECT run_after FROM jobs WHERE kind = ? AND state = 'queued'`, CFJobPurge).Scan(&secondRunAfter)
	if secondRunAfter <= firstRunAfter || secondRunAfter < mid+900 {
		t.Fatalf("queued job not debounced: first=%d second=%d mid=%d", firstRunAfter, secondRunAfter, mid)
	}

	// A change while the job is running is not lost, and disabling auto_purge during the
	// run is not reverted when the job finishes.
	entered := make(chan string, 4)
	release := make(chan struct{})
	fake.mu.Lock()
	fake.accounts["tok-valid"].onPurge = func(zone string) {
		entered <- zone
		<-release
	}
	fake.mu.Unlock()
	makeCFPurgeJobsReady(t, e)
	done := make(chan error, 1)
	go func() { done <- e.s.jobs.RunOnce(ctx) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("purge did not start")
	}
	deployZip(t, e, siteID, "v3 while running")
	// A change during a running job queues a new job (kind concurrency 1 runs it later).
	if q, r := activeJobs(); q != 1 || r != 1 {
		t.Fatalf("during running job: queued=%d running=%d", q, r)
	}
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":false}`); rec.Code != 200 {
		t.Fatalf("disable during run: %d %s", rec.Code, rec.Body.String())
	}
	// Keep the queued job from being claimed by this RunOnce; later it no-ops because
	// auto_purge is off.
	if _, err := e.s.db.W.Exec(`UPDATE jobs SET run_after = ? WHERE kind = ? AND state = 'queued'`, time.Now().Add(time.Minute).UnixMilli(), CFJobPurge); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("purge job did not finish")
	}
	row, _ := e.s.loadCFSite(ctx, siteID)
	if row.AutoPurge {
		t.Fatal("finishing purge re-enabled auto_purge")
	}
	if row.LastPurgeStatus != "accepted" {
		t.Fatalf("last purge: %+v", row)
	}
	// The job queued for the change during the run stays queued and will no-op.
	if _, err := e.s.db.W.Exec(`DELETE FROM jobs WHERE kind = ? AND state = 'queued'`, CFJobPurge); err != nil {
		t.Fatal(err)
	}

	// Re-enable auto purge: a change while the next job runs queues one follow-up.
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":true}`); rec.Code != 200 {
		t.Fatalf("re-enable: %d", rec.Code)
	}
	entered2 := make(chan string, 4)
	release2 := make(chan struct{})
	fake.mu.Lock()
	fake.accounts["tok-valid"].onPurge = func(zone string) {
		entered2 <- zone
		<-release2
	}
	fake.mu.Unlock()
	deployZip(t, e, siteID, "v4")
	makeCFPurgeJobsReady(t, e)
	done2 := make(chan error, 1)
	go func() { done2 <- e.s.jobs.RunOnce(ctx) }()
	select {
	case <-entered2:
	case <-time.After(3 * time.Second):
		t.Fatal("second purge did not start")
	}
	deployZip(t, e, siteID, "v5 while running")
	if q, r := activeJobs(); q != 1 || r != 1 {
		t.Fatalf("change during running purge did not queue a job: queued=%d running=%d", q, r)
	}
	close(release2)
	select {
	case err := <-done2:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second purge did not finish")
	}
	if q, _ := activeJobs(); q != 1 {
		t.Fatalf("queued purge job missing after running one finished: queued=%d", q)
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].onPurge = nil
	fake.mu.Unlock()
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if q, r := activeJobs(); q != 0 || r != 0 {
		t.Fatalf("queued job not finished: queued=%d running=%d", q, r)
	}
	if len(fake.purgeCalls()) < 3 {
		t.Fatalf("expected at least three purge calls, got %d", len(fake.purgeCalls()))
	}
}

func TestCloudflareFailedPurgeRemembersRemovedHosts(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		sslModes:  map[string]string{"z1": "full"},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{"z1": http.StatusInternalServerError},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	ctx := context.Background()
	siteID := e.createSite(cookie, csrf, "Remember", "a.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":true}`); rec.Code != 200 {
		t.Fatalf("enable: %d", rec.Code)
	}
	// Add x.example.com, its purge fails; then remove x before any successful purge.
	details := publish.DetailsInput{Domains: &[]publish.DomainInput{
		{Name: "a.example.com", Primary: true},
		{Name: "x.example.com", Primary: false, Redirect: true},
	}}
	if _, err := e.s.pub.UpdateDetails(ctx, siteID, details); err != nil {
		t.Fatal(err)
	}
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	row, _ := e.s.loadCFSite(ctx, siteID)
	if row.LastPurgeStatus != "failed" || strings.Join(row.KnownHosts, ",") != "a.example.com,x.example.com" {
		t.Fatalf("after failed purge: %+v", row)
	}
	// Remove x and let the next purge succeed: x must still be purged once.
	details = publish.DetailsInput{Domains: &[]publish.DomainInput{{Name: "a.example.com", Primary: true}}}
	if _, err := e.s.pub.UpdateDetails(ctx, siteID, details); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.accounts["tok-valid"].purgeFail["z1"] = 0
	fake.mu.Unlock()
	makeCFPurgeJobsReady(t, e)
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	calls := fake.purgeCalls()
	if len(calls) < 2 {
		t.Fatalf("purge calls: %+v", calls)
	}
	last := calls[len(calls)-1]
	if strings.Join(last.hosts, ",") != "a.example.com,x.example.com" {
		t.Fatalf("removed host not retried from known_hosts: %v", last.hosts)
	}
	row, _ = e.s.loadCFSite(ctx, siteID)
	if row.LastPurgeStatus != "accepted" || strings.Join(row.KnownHosts, ",") != "a.example.com" {
		t.Fatalf("after successful purge: %+v", row)
	}
}

func TestCloudflareAccountProblemsDoNotBreakStatusOrPurge(t *testing.T) {
	fake := newFakeCloudflare(t)
	ctx := context.Background()
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}, {ID: "z2", Name: "other.org"}},
		sslModes:  map[string]string{"z1": "full", "z2": "full"},
		sslFail:   map[string]int{"z2": http.StatusInternalServerError},
		dnsFail:   map[string]int{"z2": http.StatusInternalServerError},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{},
	})
	fake.add("tok-broken", &fakeCFAccount{zonesFail: http.StatusInternalServerError})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Multi", "a.example.com")
	if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('b.other.org', ?, 0)`, siteID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('c.unmatched.net', ?, 0)`, siteID); err != nil {
		t.Fatal(err)
	}
	rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`)
	if rec.Code != 201 {
		t.Fatalf("connect valid: %d %s", rec.Code, rec.Body.String())
	}
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-broken","label":"Broken"}`)
	if rec.Code != 201 {
		t.Fatalf("connect broken: %d %s", rec.Code, rec.Body.String())
	}
	var broken cfAccountView
	_ = json.Unmarshal(rec.Body.Bytes(), &broken)

	// One failing account is reported but the status still resolves the healthy account and
	// a failing zone only adds warnings.
	rec, m := auditGet(t, e, cookie, "/api/sites/"+siteID+"/cloudflare")
	if rec.Code != 200 {
		t.Fatalf("status with bad account: %d %s", rec.Code, rec.Body.String())
	}
	var status cfSiteStatus
	raw, _ := json.Marshal(m)
	_ = json.Unmarshal(raw, &status)
	if len(status.AccountProblems) != 1 || status.AccountProblems[0].AccountID != broken.ID || status.AccountProblems[0].Error != cloudflare.CodeAPI {
		t.Fatalf("account problems: %+v", status.AccountProblems)
	}
	by := map[string]cfDomainStatus{}
	for _, d := range status.Domains {
		by[d.Domain] = d
	}
	if a := by["a.example.com"]; !a.ZoneFound || a.SSLMode != "full" || a.Proxied == nil || !*a.Proxied {
		t.Fatalf("healthy domain: %+v", a)
	}
	b := by["b.other.org"]
	if !b.ZoneFound || b.SSLMode != "unknown" || !cbHas(b.Warnings, "zone_error:cloudflare.api") || !cbHas(b.Warnings, "dns_error:cloudflare.api") {
		t.Fatalf("zone-error domain: %+v", b)
	}

	// A manual purge runs the healthy account's zones but, because c.unmatched.net could
	// belong to the failing account, the attempt counts as failed (code + known_hosts kept).
	rec = cfPost(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare/purge", `{}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accepted":true`) ||
		!strings.Contains(rec.Body.String(), `"unmatched":["c.unmatched.net"]`) ||
		!strings.Contains(rec.Body.String(), `"error":"cloudflare.api"`) {
		t.Fatalf("purge with bad account: %d %s", rec.Code, rec.Body.String())
	}
	row, _ := e.s.loadCFSite(ctx, siteID)
	if row.LastPurgeStatus != "failed" || row.LastPurgeError != cloudflare.CodeAPI {
		t.Fatalf("unmatched host with bad account not failed: %+v", row)
	}
	if !cbHas(row.KnownHosts, "c.unmatched.net") || !cbHas(row.KnownHosts, "a.example.com") {
		t.Fatalf("known_hosts lost unmatched host: %v", row.KnownHosts)
	}

	// With only the broken account there is no match and the provider error is returned.
	e2 := newCFEnv(t, fake)
	cookie2, csrf2 := e2.login()
	site2 := e2.createSite(cookie2, csrf2, "OnlyBroken", "a.example.com")
	if rec := cfPost(e2, cookie2, csrf2, "/api/cloudflare/accounts", `{"token":"tok-broken"}`); rec.Code != 201 {
		t.Fatalf("connect only broken: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = auditGet(t, e2, cookie2, "/api/sites/"+site2+"/cloudflare")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"error":"cloudflare.api"`) {
		t.Fatalf("status only broken: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPost(e2, cookie2, csrf2, "/api/sites/"+site2+"/cloudflare/purge", `{}`); rec.Code != 502 || errCode(t, rec) != cloudflare.CodeAPI {
		t.Fatalf("purge only broken: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCloudflarePurgeDebounceCap30s(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:     []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		sslModes:  map[string]string{"z1": "full"},
		records:   map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}}},
		purgeFail: map[string]int{},
	})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Cap", "a.example.com")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	if rec := cfPut(e, cookie, csrf, "/api/sites/"+siteID+"/cloudflare", `{"auto_purge":true}`); rec.Code != 200 {
		t.Fatalf("enable: %d", rec.Code)
	}
	deployZip(t, e, siteID, "v1")
	var id, createdAt int64
	if err := e.s.db.R.QueryRow(`SELECT id, created_at FROM jobs WHERE kind = ? AND state = 'queued'`, CFJobPurge).Scan(&id, &createdAt); err != nil {
		t.Fatal(err)
	}
	// The first request was 40 seconds ago: its job is not postponed any more, and the new
	// publication gets its own job, which waits until origin has the new files.
	var before int64
	if err := e.s.db.W.QueryRow(`UPDATE jobs SET created_at = ? WHERE id = ? RETURNING run_after`,
		time.Now().Add(-40*time.Second).UnixMilli(), id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	deployed := time.Now()
	deployZip(t, e, siteID, "v2")
	var runAfter, next int64
	if err := e.s.db.R.QueryRow(`SELECT run_after FROM jobs WHERE id = ?`, id).Scan(&runAfter); err != nil {
		t.Fatal(err)
	}
	if runAfter != before {
		t.Fatalf("old job postponed: %d -> %d", before, runAfter)
	}
	if err := e.s.db.R.QueryRow(`SELECT run_after FROM jobs WHERE kind = ? AND state = 'queued' AND id != ?`, CFJobPurge, id).Scan(&next); err != nil {
		t.Fatalf("no job for the new publication: %v", err)
	}
	if next < deployed.Add(e.s.cfPurgeDelay()).UnixMilli() {
		t.Fatalf("the new job runs before origin has the files: %d", next)
	}
}

func TestCloudflareFreeZones(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-one", &fakeCFAccount{zones: []cloudflare.Zone{
		{ID: "z1", Name: "used.example"}, {ID: "z2", Name: "www-used.example"}, {ID: "z3", Name: "free.example", Status: "active"}, {ID: "z4", Name: "Another.example", Status: "pending"},
	}})
	fake.add("tok-two", &fakeCFAccount{status: "verify_denied", zones: []cloudflare.Zone{{ID: "z3b", Name: "free.example"}}})
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	if rec := e.do(req{method: "GET", path: "/api/cloudflare/zones"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
	for _, tok := range []string{"tok-one", "tok-two"} {
		if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"`+tok+`"}`); rec.Code != 201 {
			t.Fatalf("connect %s: %s", tok, rec.Body.String())
		}
	}
	e.createSite(cookie, csrf, "Used", "used.example")
	e.createSite(cookie, csrf, "Www", "www.www-used.example")
	get := func() (out struct {
		Zones           []cfFreeZone
		InUse           int                `json:"in_use"`
		AccountProblems []cfAccountProblem `json:"account_problems"`
	}) {
		rec := e.do(req{method: "GET", path: "/api/cloudflare/zones", cookie: cookie})
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "tok-") {
			t.Fatalf("zones: %d %s", rec.Code, rec.Body.String())
		}
		return out
	}
	got := get()
	if len(got.Zones) != 2 || got.Zones[0].Name != "another.example" || got.Zones[0].Status != "pending" || got.Zones[1].Name != "free.example" || got.InUse != 2 || len(got.AccountProblems) != 0 {
		t.Fatalf("zones: %+v", got)
	}
	// One broken account does not hide the domains of the other.
	fake.mu.Lock()
	fake.accounts["tok-two"].zonesFail = 500
	fake.mu.Unlock()
	if got = get(); len(got.Zones) != 2 || len(got.AccountProblems) != 1 {
		t.Fatalf("with a broken account: %+v", got)
	}
}

// The panel reads every list of these answers. A missing one (null) once left a blank page: with a
// token that lacks nothing, there was no list of missing permissions.
func TestCloudflareAnswersHaveNoMissingLists(t *testing.T) {
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}}, sslModes: map[string]string{"z1": "full"}})
	e := newCFEnv(t, fake)
	e.s.cfg.PublicIPs = "192.0.2.10"
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Lists", "lists.example.com")
	paths := []string{"/api/cloudflare/accounts", "/api/cloudflare/zones", "/api/sites/" + site + "/cloudflare"}
	look := func(when string, rec *httptest.ResponseRecorder, what string) {
		t.Helper()
		var v any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code >= 400 {
			t.Fatalf("%s %s: %d %s", when, what, rec.Code, rec.Body.String())
		}
		var walk func(path string, v any)
		walk = func(path string, v any) {
			switch v := v.(type) {
			case nil:
				if !strings.HasSuffix(path, ".proxied") { // unknown is an answer there
					t.Errorf("%s %s: %s is null", when, what, path)
				}
			case map[string]any:
				for k, x := range v {
					walk(path+"."+k, x)
				}
			case []any:
				for _, x := range v {
					walk(path+"[]", x)
				}
			}
		}
		walk("", v)
	}
	get := func(when string) {
		for _, p := range paths {
			look(when, e.do(req{method: "GET", path: p, cookie: cookie}), p)
		}
	}
	get("without an account")
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect: %s", rec.Body.String())
	}
	get("with a token that lacks nothing")
	look("", e.do(req{method: "GET", path: "/api/sites/" + site + "/cloudflare/dns/preview?domain=lists.example.com", cookie: cookie}), "dns preview")
	look("", cfPost(e, cookie, csrf, "/api/sites/"+site+"/cloudflare/purge", "{}"), "purge")
	get("after a purge")
}

func TestCloudflareTokenCheck(t *testing.T) {
	fake := newFakeCloudflare(t)
	zones := []cloudflare.Zone{{ID: "z0", Name: "waiting.example", Status: "pending"}, {ID: "z1", Name: "example.com", Status: "active"}}
	acct := &fakeCFAccount{zones: zones, sslModes: map[string]string{"z1": "full"}, missing: map[string]bool{"dns_write": true}}
	fake.add("tok-valid", acct)
	e := newCFEnv(t, fake)
	cookie, csrf := e.login()
	var account struct{ ID string }
	if err := json.Unmarshal(cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`).Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	check := func() (cfTokenCheck, map[string]string) {
		t.Helper()
		rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts/"+account.ID+"/check", "{}")
		var got cfTokenCheck
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 || strings.Contains(rec.Body.String(), "tok-valid") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		by := map[string]string{}
		for _, p := range got.Permissions {
			by[p.Name] = p.Status
		}
		return got, by
	}
	got, by := check()
	if got.Zone != "example.com" || got.Zones != 2 || by["zone_read"] != "ok" || by["ssl_read"] != "ok" || by["dns_write"] != "missing" || by["cache_purge"] != "ok" {
		t.Fatalf("%+v", got)
	}
	// The permission was added at Cloudflare; the token is the same.
	acct.missing = map[string]bool{}
	if _, by = check(); by["dns_write"] != "ok" {
		t.Fatalf("after the correction: %v", by)
	}
	if len(acct.records["z1"]) != 0 || len(fake.purgeCalls()) != 0 {
		t.Fatal("the check changed something")
	}
	acct.zones = nil
	if got, by = check(); got.Zone != "" || by["zone_read"] != "ok" || by["cache_purge"] != "unknown" {
		t.Fatalf("no zones: %+v", got)
	}
	acct.missing = map[string]bool{"zone_read": true}
	if _, by = check(); by["zone_read"] != "missing" || by["cache_purge"] != "unknown" {
		t.Fatalf("no zone read: %v", by)
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts/cf_none/check", "{}"); rec.Code != 404 {
		t.Fatalf("unknown account: %d", rec.Code)
	}
}
