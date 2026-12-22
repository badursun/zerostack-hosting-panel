package control

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// fakeOriginCA adds Cloudflare's /certificates endpoints to the fake API.
type fakeOriginCA struct {
	next http.Handler
	key  *ecdsa.PrivateKey
	cert *x509.Certificate

	mu       sync.Mutex
	serial   int64
	issued   []string // ids
	revoked  []string
	names    []string // of the last request
	lifetime time.Duration
	fail     int
}

func newFakeOriginCA(t *testing.T, next http.Handler) *fakeOriginCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{"Fake Origin CA"}}, IsCA: true,
		BasicConstraintsValid: true, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	return &fakeOriginCA{next: next, key: key, cert: ca, serial: 100, lifetime: 365 * 24 * time.Hour}
}

func (f *fakeOriginCA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/certificates") {
		f.next.ServeHTTP(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != 0 {
		writeCFJSON(w, f.fail, false, []map[string]any{{"code": 10000, "message": "Authentication error"}}, nil)
		return
	}
	if r.Method == http.MethodDelete {
		id := strings.TrimPrefix(r.URL.Path, "/certificates/")
		f.revoked = append(f.revoked, id)
		writeCFJSON(w, 200, true, nil, map[string]any{"id": id})
		return
	}
	var in struct {
		CSR         string   `json:"csr"`
		Hostnames   []string `json:"hostnames"`
		RequestType string   `json:"request_type"`
		Validity    int      `json:"requested_validity"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	block, _ := pem.Decode([]byte(in.CSR))
	if block == nil || in.RequestType != "origin-ecc" || in.Validity != 365 || strings.Contains(in.CSR, "PRIVATE") {
		writeCFJSON(w, 400, false, []map[string]any{{"code": 1, "message": "bad request"}}, nil)
		return
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		writeCFJSON(w, 400, false, []map[string]any{{"code": 1, "message": "bad csr"}}, nil)
		return
	}
	f.serial++
	id := big.NewInt(f.serial).String()
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(f.serial), DNSNames: in.Hostnames,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(f.lifetime)}, f.cert, csr.PublicKey, f.key)
	if err != nil {
		writeCFJSON(w, 500, false, nil, nil)
		return
	}
	f.issued, f.names = append(f.issued, id), in.Hostnames
	writeCFJSON(w, 200, true, nil, map[string]any{"id": id, "certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))})
}

// tlsProxy serves TLS with the certificates of the routes it was given, like a real proxy.
type tlsProxy struct {
	mu     sync.Mutex
	routes []proxy.Route
	deaf   bool // accepts certificates without using them
	fail   error
	own    tls.Certificate
	addr   string
}

func newTLSProxy(t *testing.T) *tlsProxy {
	t.Helper()
	f := &tlsProxy{}
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.StartTLS()
	f.own = srv.TLS.Certificates[0]
	srv.Close()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: f.certificate})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				c.(*tls.Conn).Handshake()
			}(c)
		}
	}()
	f.addr = ln.Addr().String()
	return f
}

func (f *tlsProxy) certificate(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.routes {
		if r.Cert == nil || f.deaf {
			continue
		}
		if leaf, err := r.Cert.Leaf(); err == nil && leaf.VerifyHostname(h.ServerName) == nil {
			pair, err := tls.X509KeyPair([]byte(r.Cert.Chain), []byte(r.Cert.Key))
			return &pair, err
		}
	}
	return &f.own, nil
}

func (f *tlsProxy) Name() string { return "caddy" }
func (f *tlsProxy) Apply(_ context.Context, routes []proxy.Route) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.routes = slices.Clone(routes)
	return nil
}
func (f *tlsProxy) Inspect(context.Context, proxy.Route) (bool, error) { return true, nil }
func (f *tlsProxy) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}
func (f *tlsProxy) certOf(site string) *proxy.Certificate {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.routes {
		if r.Site == site {
			return r.Cert
		}
	}
	return nil
}

type certFx struct {
	*env
	ca     *fakeOriginCA
	px     *tlsProxy
	cf     *fakeCFAccount
	cookie *http.Cookie
	csrf   string
	site   string
}

func newCertFx(t *testing.T) *certFx {
	t.Helper()
	wait := originCertWait
	originCertWait = 300 * time.Millisecond
	t.Cleanup(func() { originCertWait = wait })
	fake := newFakeCloudflare(t)
	acct := &fakeCFAccount{zones: []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		records: map[string][]fakeCFRecord{"z1": {{Type: "A", Name: "a.example.com", Proxied: true}, {Type: "A", Name: "direct.example.com"}}}}
	fake.add("tok-canary", acct)
	e := newCFEnv(t, fake)
	ca := newFakeOriginCA(t, fake)
	srv := httptest.NewServer(ca)
	t.Cleanup(srv.Close)
	e.s.cf = cloudflare.NewClient(srv.URL, srv.Client())
	px := newTLSProxy(t)
	e.s.provider, e.s.checker.ProbeAddr = px, px.addr
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) { return nil, &net.DNSError{IsNotFound: true} }
	f := &certFx{env: e, ca: ca, px: px, cf: acct}
	f.cookie, f.csrf = e.login()
	f.site = e.createSite(f.cookie, f.csrf, "Cert", "a.example.com")
	if rec := cfPost(e, f.cookie, f.csrf, "/api/cloudflare/accounts", `{"token":"tok-canary"}`); rec.Code != 201 {
		t.Fatalf("connect: %s", rec.Body.String())
	}
	return f
}

func (f *certFx) call(method string) *httptest.ResponseRecorder {
	return f.do(req{method: method, path: "/api/sites/" + f.site + "/cloudflare/certificate", cookie: f.cookie, csrf: f.csrf, origin: origin, body: "{}"})
}

func (f *certFx) keys() (n int) {
	if err := f.s.db.R.QueryRow(`SELECT count(*) FROM secrets WHERE name LIKE 'cloudflare.origin_key.%'`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *certFx) row() *originCert {
	c, err := f.s.originCertOf(context.Background(), f.site)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func TestOriginCertificateIssueReplaceRemove(t *testing.T) {
	f := newCertFx(t)
	// A second domain goes straight to this server: it must not get this certificate.
	if _, err := f.s.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('direct.example.com', ?, 0)`, f.site); err != nil {
		t.Fatal(err)
	}
	rec := f.call("POST")
	if rec.Code != http.StatusCreated {
		t.Fatalf("issue: %d %s", rec.Code, rec.Body.String())
	}
	var v originCertView
	json.Unmarshal(rec.Body.Bytes(), &v)
	if !slices.Equal(v.Hosts, []string{"a.example.com"}) || !slices.Equal(v.Uncovered, []string{"direct.example.com"}) {
		t.Fatalf("view: %+v", v)
	}
	first := f.row()
	cert := f.px.certOf(f.site)
	if cert == nil || cert.Chain != first.Chain || f.keys() != 1 {
		t.Fatalf("proxy has %v, %d keys", cert, f.keys())
	}
	// The panel counts it as valid although no public root signed it.
	f.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.10")}, nil
	}
	leaf, _ := cert.Leaf()
	if st := f.s.checker.CheckCert(context.Background(), "a.example.com", f.site, leaf); st.TLS != proxy.TLSReady {
		t.Fatalf("state: %+v", st)
	}
	// Nothing secret leaves: not in answers, the log or the audit trail.
	status := f.do(req{method: "GET", path: "/api/sites/" + f.site + "/cloudflare", cookie: f.cookie}).Body.String()
	trail := f.do(req{method: "GET", path: "/api/audit", cookie: f.cookie}).Body.String()
	if !strings.Contains(status, `"certificate_available":true`) || !strings.Contains(status, `"hosts":["a.example.com"]`) {
		t.Fatalf("status: %s", status)
	}
	for _, text := range []string{status, trail, rec.Body.String(), f.logs.String()} {
		if strings.Contains(text, "PRIVATE KEY") || strings.Contains(text, "tok-canary") {
			t.Fatalf("secret leaked: %s", text)
		}
	}

	// Again: the new one is served, the old one is revoked and its key is gone.
	if rec := f.call("POST"); rec.Code != http.StatusCreated {
		t.Fatalf("replace: %s", rec.Body.String())
	}
	if second := f.row(); second.CertID == first.CertID || !slices.Equal(f.ca.revoked, []string{first.CertID}) || f.keys() != 1 {
		t.Fatalf("after replacing: %s, revoked %v, %d keys", second.CertID, f.ca.revoked, f.keys())
	}
	if rec := f.call("DELETE"); rec.Code != http.StatusOK {
		t.Fatalf("remove: %s", rec.Body.String())
	}
	if f.row() != nil || f.px.certOf(f.site) != nil || len(f.ca.revoked) != 2 || f.keys() != 0 {
		t.Fatalf("after removing: revoked %v, %d keys", f.ca.revoked, f.keys())
	}
	if rec := f.call("DELETE"); rec.Code != http.StatusNotFound {
		t.Fatalf("second remove: %d", rec.Code)
	}
}

func TestOriginCertificateGoesBackWhenNotServed(t *testing.T) {
	f := newCertFx(t)
	f.px.set(func() { f.px.deaf = true })
	if rec := f.call("POST"); errCode(t, rec) != cloudflare.CodeCertNotServed {
		t.Fatalf("not served: %s", rec.Body.String())
	}
	if f.row() != nil || f.px.certOf(f.site) != nil || f.keys() != 0 || len(f.ca.revoked) != 1 {
		t.Fatalf("not rolled back: %v, %d keys, revoked %v", f.row(), f.keys(), f.ca.revoked)
	}

	// With an earlier certificate: that one stays, unrevoked.
	f.px.set(func() { f.px.deaf = false })
	f.call("POST")
	good := f.row()
	f.px.set(func() { f.px.deaf = true })
	if rec := f.call("POST"); rec.Code < 400 {
		t.Fatalf("deaf proxy accepted: %d", rec.Code)
	}
	if now := f.row(); now == nil || now.CertID != good.CertID || f.px.certOf(f.site).Chain != good.Chain || slices.Contains(f.ca.revoked, good.CertID) || f.keys() != 1 {
		t.Fatalf("earlier certificate lost: %+v", now)
	}

	// The proxy is unreachable: what it may still serve is neither revoked nor forgotten.
	revoked := len(f.ca.revoked)
	f.px.set(func() { f.px.deaf, f.px.fail = false, errors.New("proxy down") })
	if rec := f.call("DELETE"); rec.Code < 400 {
		t.Fatalf("removed although the proxy is down: %d", rec.Code)
	}
	if f.row() == nil || f.keys() != 1 || len(f.ca.revoked) != revoked {
		t.Fatal("certificate dropped while it may be in use")
	}
}

func TestOriginCertificateRefusals(t *testing.T) {
	f := newCertFx(t)
	f.ca.fail = http.StatusForbidden
	if rec := f.call("POST"); errCode(t, rec) != cloudflare.CodeMissingPermission || !strings.Contains(rec.Body.String(), "ssl_edit") {
		t.Fatalf("permission: %s", rec.Body.String())
	}
	f.ca.fail = 0
	f.cf.records["z1"][0].Proxied = false
	if rec := f.call("POST"); errCode(t, rec) != cloudflare.CodeCertNotProxied {
		t.Fatalf("not proxied: %s", rec.Body.String())
	}
	f.s.provider = proxy.None{}
	if rec := f.call("POST"); errCode(t, rec) != cloudflare.CodeCertNoProxy {
		t.Fatalf("no proxy: %s", rec.Body.String())
	}
	if len(f.ca.issued) != 0 || f.keys() != 0 {
		t.Fatalf("issued %v", f.ca.issued)
	}
}

func TestOriginCertificateRenewal(t *testing.T) {
	f := newCertFx(t)
	ctx := context.Background()
	f.call("POST")
	fresh := f.row()
	if err := f.s.originCertsJob(ctx, nil); err != nil || f.row().CertID != fresh.CertID {
		t.Fatalf("renewed too early: %v", err)
	}
	f.ca.lifetime = 30 * 24 * time.Hour
	f.call("POST")
	short := f.row()
	f.ca.lifetime, f.ca.fail = 365*24*time.Hour, http.StatusForbidden
	if err := f.s.originCertsJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if c := f.row(); c.CertID != short.CertID || c.RenewError != cloudflare.CodeMissingPermission || f.px.certOf(f.site) == nil {
		t.Fatalf("failed renewal: %+v", c)
	}
	f.ca.fail = 0
	if err := f.s.originCertsJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if c := f.row(); c.CertID == short.CertID || c.RenewError != "" || time.Until(time.UnixMilli(c.NotAfter)) < originCertRenewBefore {
		t.Fatalf("not renewed: %+v", c)
	}
	// A deleted site leaves nothing behind.
	if _, err := f.s.db.W.Exec(`UPDATE sites SET deleted_at = 1 WHERE id = ?`, f.site); err != nil {
		t.Fatal(err)
	}
	if err := f.s.originCertsJob(ctx, nil); err != nil || f.row() != nil || f.keys() != 0 {
		t.Fatalf("deleted site: %v %v", err, f.row())
	}
}

func TestDamagedOriginKeyKeepsTheRoute(t *testing.T) {
	f := newCertFx(t)
	f.call("POST")
	if err := f.s.secrets.Delete(context.Background(), originKeySecret(f.row().KeyRef)); err != nil {
		t.Fatal(err)
	}
	routes, err := f.s.desiredRoutes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i, err := routeOf(routes, f.site)
	if err != nil || routes[i].Cert != nil {
		t.Fatalf("route: %v %v", routes, err)
	}
}
