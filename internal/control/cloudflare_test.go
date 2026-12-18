package control

import (
	"context"
	"encoding/json"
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
	status    string // active/disabled/invalid
	zones     []cloudflare.Zone
	sslModes  map[string]string
	records   map[string][]fakeCFRecord // zone id -> records
	missing   map[string]bool           // permission keys: zone_read, ssl_read, dns_read, cache_purge
	purgeFail map[string]int            // zone id -> HTTP status to return
}

type fakeCFRecord struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Proxied bool   `json:"proxied"`
}

type fakeCFPurge struct {
	token string
	zone  string
	hosts []string
}

type fakeCloudflare struct {
	t        *testing.T
	mu       sync.Mutex
	accounts map[string]*fakeCFAccount // token -> account
	purges   []fakeCFPurge
	srv      *httptest.Server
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
	switch {
	case path == "/user/tokens/verify":
		if acct.status == "invalid" {
			writeCFJSON(w, 401, false, []map[string]any{{"code": 1000, "message": "Invalid API Token"}}, nil)
			return
		}
		writeCFJSON(w, 200, true, nil, map[string]any{"id": "tok-" + token, "status": acct.status, "expires_on": nil})
	case path == "/zones" && r.Method == http.MethodGet:
		if acct.missing["zone_read"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Zone Read"}}, nil)
			return
		}
		// Return all zones one page.
		writeCFJSON(w, 200, true, nil, acct.zones)
		// result_info is needed for pagination termination, but the client also stops when
		// len(zones)==0 or TotalPages<=page; with nil result_info it stops after page 1.
	case strings.HasPrefix(path, "/zones/") && strings.HasSuffix(path, "/settings/ssl"):
		if acct.missing["ssl_read"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing Zone Settings Read"}}, nil)
			return
		}
		zid := strings.TrimSuffix(strings.TrimPrefix(path, "/zones/"), "/settings/ssl")
		writeCFJSON(w, 200, true, nil, map[string]any{"id": "ssl", "value": acct.sslModes[zid]})
	case strings.HasPrefix(path, "/zones/") && strings.HasSuffix(path, "/dns_records"):
		if acct.missing["dns_read"] {
			writeCFJSON(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing DNS Read"}}, nil)
			return
		}
		zid := strings.TrimSuffix(strings.TrimPrefix(path, "/zones/"), "/dns_records")
		name := r.URL.Query().Get("name")
		var out []fakeCFRecord
		for _, rec := range acct.records[zid] {
			if name == "" || strings.EqualFold(rec.Name, name) {
				out = append(out, rec)
			}
		}
		writeCFJSON(w, 200, true, nil, out)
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
		f.mu.Lock()
		f.purges = append(f.purges, fakeCFPurge{token: token, zone: zid, hosts: body.Hosts})
		fail := acct.purgeFail[zid]
		f.mu.Unlock()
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
