package control

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
	"github.com/badursun/zerostack-hosting-panel/internal/gitsrc"
)

func (e *env) createSite(cookie *http.Cookie, csrf, name, domain string) string {
	e.t.Helper()
	rec := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": name, "domain": domain, "expires_on": "2030-01-01"},
		zipBytes(e.t, map[string]string{"index.html": "<h1>zip</h1>"}))
	var out struct {
		Site struct{ ID string } `json:"site"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Site.ID == "" {
		e.t.Fatalf("create: %s", rec.Body.String())
	}
	return out.Site.ID
}

func TestFromURL(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	zipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(zipBytes(t, map[string]string{"site/index.html": "<h1>from url</h1>"}))
	}))
	defer zipSrv.Close()

	// The real policy refuses the loopback server (SSRF).
	body := `{"name":"U","domain":"u.example.com","expires_on":"2030-01-01","url":"` + zipSrv.URL + `/site.zip"}`
	if rec := e.do(req{method: "POST", path: "/api/sites/from-url", cookie: cookie, csrf: csrf, origin: origin, body: body}); errCode(t, rec) != "source.url_invalid" {
		t.Fatalf("plain http accepted: %s", rec.Body.String())
	}
	e.s.fetcher = fetch.NewWith(64<<20, func(netip.Addr) bool { return true })
	e.s.fetcher.AllowHTTP = true
	rec := e.do(req{method: "POST", path: "/api/sites/from-url", cookie: cookie, csrf: csrf, origin: origin, body: body})
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"root":"site"`) {
		t.Fatalf("create from url: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGitDeployAndWebhook(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "G", "g.example.com")

	root := bareRepo(t, gitBin)
	srv := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	defer gitsrc.UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()

	put := withVersion(`{"repo":"`+srv.URL+`/repo.git","branch":"main","subdir":"public","auto_deploy":true}`, "version", e.sourceVersion(t, cookie, id))
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin, body: put}); rec.Code != 200 {
		t.Fatalf("source: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/source/deploy", cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"replace-all"}`})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"files":1`) {
		t.Fatalf("deploy: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + id + "/files/text?path=/index.html", cookie: cookie}); !strings.Contains(rec.Body.String(), "from git") {
		t.Fatalf("deployed content: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + id + "/releases", cookie: cookie}); !strings.Contains(rec.Body.String(), `"reason":"git"`) || !strings.Contains(rec.Body.String(), `main@`) {
		t.Fatalf("release: %s", rec.Body.String())
	}

	// Webhook: secret, signatures, branch filter, queueing.
	rec = e.do(req{method: "POST", path: "/api/sites/" + id + "/source/webhook", cookie: cookie, csrf: csrf, origin: origin, body: "{}"})
	var hook struct{ Secret string }
	json.Unmarshal(rec.Body.Bytes(), &hook)
	if len(hook.Secret) < 32 {
		t.Fatalf("secret: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + id + "/source", cookie: cookie}); strings.Contains(rec.Body.String(), hook.Secret) {
		t.Fatal("webhook secret readable after creation")
	}
	sign := func(body string) string {
		m := hmac.New(sha256.New, []byte(hook.Secret))
		m.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(m.Sum(nil))
	}
	hookReq := func(body string, headers map[string]string) *httptest.ResponseRecorder {
		return e.do(req{method: "POST", path: "/hooks/git/" + id, body: body, headers: headers})
	}
	push := `{"ref":"refs/heads/main"}`
	if rec := hookReq(push, map[string]string{"X-Hub-Signature-256": sign("other")}); rec.Code != 403 {
		t.Fatalf("bad signature: %d", rec.Code)
	}
	if rec := hookReq(push, nil); rec.Code != 403 {
		t.Fatalf("no signature: %d", rec.Code)
	}
	if rec := hookReq(`{"ref":"refs/heads/dev"}`, map[string]string{"X-Hub-Signature-256": sign(`{"ref":"refs/heads/dev"}`)}); !strings.Contains(rec.Body.String(), "ignored") {
		t.Fatalf("other branch: %s", rec.Body.String())
	}
	if rec := hookReq(push, map[string]string{"X-Gitlab-Token": hook.Secret}); rec.Code != 202 {
		t.Fatalf("gitlab token: %d %s", rec.Code, rec.Body.String())
	}
	if rec := hookReq(push, map[string]string{"X-Hub-Signature-256": sign(push)}); rec.Code != 202 {
		t.Fatalf("github push: %d %s", rec.Code, rec.Body.String())
	}
	var n int
	e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = 'git.deploy' AND state = 'queued'`).Scan(&n)
	if n != 1 {
		t.Fatalf("queued deploys: %d (duplicate pushes must collapse)", n)
	}
	if rec := e.do(req{method: "POST", path: "/hooks/git/s_unknown", body: push, headers: map[string]string{"X-Hub-Signature-256": sign(push)}}); rec.Code != 404 {
		t.Fatalf("unknown site: %d", rec.Code)
	}
	// A push with GitHub's maximum 2048 commits exceeds the old 64 KiB limit and is still
	// accepted without buffering the commits array.
	var many strings.Builder
	many.WriteString(`{"ref":"refs/heads/main","commits":[`)
	for i := 0; i < 2048; i++ {
		if i > 0 {
			many.WriteByte(',')
		}
		fmt.Fprintf(&many, `{"id":"%040x","message":"%s"}`, i, strings.Repeat("x", 180))
	}
	many.WriteString(`]}`)
	if many.Len() <= 64<<10 || many.Len() >= maxWebhookBody {
		t.Fatalf("large push fixture has unhelpful size %d", many.Len())
	}
	if rec := hookReq(many.String(), map[string]string{"X-Hub-Signature-256": sign(many.String())}); rec.Code != http.StatusAccepted {
		t.Fatalf("2048-commit push: %d %s", rec.Code, rec.Body.String())
	}
	// The body limit stops larger requests before they are read or HMAC-checked.
	big := strings.Repeat("x", maxWebhookBody+1)
	if rec := hookReq(big, map[string]string{"X-Gitlab-Token": hook.Secret}); rec.Code != http.StatusRequestEntityTooLarge || errCode(t, rec) != "request.too_large" {
		t.Fatalf("oversized webhook body: %d %s", rec.Code, rec.Body.String())
	}
	// Concurrent webhook work is bounded per site and for all sites; the extra request is
	// refused without reading it.
	for _, fill := range []struct {
		site string
		n    int
	}{{id, maxWebhookPerSite}, {"", maxWebhookConcurrent}} {
		var releases []func()
		for i := 0; i < fill.n; i++ {
			site := fill.site
			if site == "" {
				site = fmt.Sprintf("s_other%d", i)
			}
			release, ok := e.s.acquireWebhook(site)
			if !ok {
				t.Fatalf("place %d for %q refused", i, site)
			}
			releases = append(releases, release)
		}
		rec = hookReq(push, map[string]string{"X-Gitlab-Token": hook.Secret})
		for _, release := range releases {
			release()
		}
		if rec.Code != http.StatusServiceUnavailable || errCode(t, rec) != "webhook.busy" {
			t.Fatalf("busy webhooks (%q): %d %s", fill.site, rec.Code, rec.Body.String())
		}
	}
}

type failingBody struct{ t *testing.T }

func (f failingBody) Read([]byte) (int, error) {
	f.t.Errorf("webhook read the body of an unknown or sourceless site")
	return 0, io.EOF
}

func TestWebhookUnknownOrSourcelessSiteDoesNotReadBody(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "NoSource", "nosource.example.com")
	for _, id := range []string{"s_unknown", siteID} {
		r := httptest.NewRequest(http.MethodPost, "/hooks/git/"+id, failingBody{t: t})
		r.Host = panelHost
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body.String())
		}
	}
}

// bareRepo creates a directory with one bare repository, repo.git (public/index.html).
func bareRepo(t *testing.T, gitBin string) string {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	run := func(dir string, args ...string) {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.MkdirAll(filepath.Join(work, "public"), 0o755)
	os.WriteFile(filepath.Join(work, "public", "index.html"), []byte("<h1>from git</h1>"), 0o644)
	os.WriteFile(filepath.Join(work, "deploy.sh"), []byte("rm -rf /"), 0o644)
	run(work, "init", "-q", "-b", "main")
	run(work, "add", ".")
	run(work, "commit", "-q", "-m", "first")
	run(root, "clone", "-q", "--bare", work, "repo.git")
	return root
}

// A private repository: the server asks for the account's token for Git and the API alike.
func TestGitAccountAndCreateFromPrivateRepo(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	e := newEnv(t)
	cookie, csrf := e.login()
	backend := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + bareRepo(t, gitBin), "GIT_HTTP_EXPORT_ALL=1"}}
	const token = "glpat-secret-token"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/user" {
			if r.Header.Get("PRIVATE-TOKEN") != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"username":"acme"}`))
			return
		}
		if _, pw, _ := r.BasicAuth(); pw != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer srv.Close()
	defer gitsrc.UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()
	post := func(path, body string) *httptest.ResponseRecorder {
		return e.do(req{method: "POST", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
	}

	if rec := post("/api/git/accounts", `{"provider":"gitlab","host":"`+srv.URL+`","token":"wrong"}`); errCode(t, rec) != "git.token_refused" {
		t.Fatalf("wrong token: %s", rec.Body.String())
	}
	var acct struct{ ID, Login string }
	for range 2 { // connecting again keeps one account
		rec := post("/api/git/accounts", `{"provider":"gitlab","host":"`+srv.URL+`","token":"`+token+`"}`)
		if json.Unmarshal(rec.Body.Bytes(), &acct); rec.Code != 201 || acct.Login != "acme" {
			t.Fatalf("connect: %s", rec.Body.String())
		}
	}
	list := e.do(req{method: "GET", path: "/api/git/accounts", cookie: cookie}).Body.String()
	if strings.Count(list, `"id"`) != 1 || strings.Contains(list, token) || strings.Contains(e.logs.String(), token) {
		t.Fatalf("accounts: %s", list)
	}

	create := func(account, repo string) *httptest.ResponseRecorder {
		return post("/api/sites/from-git", `{"name":"P","domain":"p.example.com","expires_on":"2030-01-01","source":{"repo":"`+repo+
			`","branch":"main","subdir":"public","account_id":"`+account+`"}}`)
	}
	if rec := create("", srv.URL+"/repo.git"); errCode(t, rec) != "source.git_auth" {
		t.Fatalf("private repository without account: %s", rec.Body.String())
	}
	if rec := create(acct.ID, "https://elsewhere.example/repo.git"); errCode(t, rec) != "source.repo_invalid" {
		t.Fatalf("token offered to another host: %s", rec.Body.String())
	}
	rec := create(acct.ID, srv.URL+"/repo.git")
	var out struct {
		Site struct{ ID string }
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 201 || out.Site.ID == "" {
		t.Fatalf("create from git: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + out.Site.ID + "/source", cookie: cookie}); !strings.Contains(rec.Body.String(), acct.ID) {
		t.Fatalf("source not connected: %s", rec.Body.String())
	}
	if rec := post("/api/sites/"+out.Site.ID+"/source/deploy", `{"confirm":"replace-all"}`); rec.Code != 200 {
		t.Fatalf("redeploy: %s", rec.Body.String())
	}
	del := req{method: "DELETE", path: "/api/git/accounts/" + acct.ID, cookie: cookie, csrf: csrf, origin: origin}
	if rec := e.do(del); errCode(t, rec) != "git.account_in_use" {
		t.Fatalf("account in use removed: %s", rec.Body.String())
	}
	e.do(req{method: "DELETE", path: "/api/sites/" + out.Site.ID + "/source", cookie: cookie, csrf: csrf, origin: origin, body: withVersion("{}", "version", e.sourceVersion(t, cookie, out.Site.ID))})
	if rec := e.do(del); rec.Code != 200 {
		t.Fatalf("remove account: %s", rec.Body.String())
	}
}

func TestWebhookAndDeployRefuseDeletedSite(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "Deleted", "deleted.example.com")
	root := bareRepo(t, gitBin)
	var hits atomic.Int32
	cgiHandler := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		cgiHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	defer gitsrc.UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()

	put := withVersion(`{"repo":"`+srv.URL+`/repo.git","branch":"main","subdir":"public","auto_deploy":true}`, "version", e.sourceVersion(t, cookie, id))
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin, body: put}); rec.Code != 200 {
		t.Fatalf("source: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/source/webhook", cookie: cookie, csrf: csrf, origin: origin, body: "{}"})
	var hook struct{ Secret string }
	json.Unmarshal(rec.Body.Bytes(), &hook)
	if len(hook.Secret) < 32 {
		t.Fatalf("secret: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`}); rec.Code != 200 {
		t.Fatalf("suspend: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Deleted"}`}); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	before := hits.Load()
	push := `{"ref":"refs/heads/main"}`
	if rec := e.do(req{method: "POST", path: "/hooks/git/" + id, body: push, headers: map[string]string{"X-Gitlab-Token": hook.Secret}}); rec.Code != http.StatusNotFound {
		t.Fatalf("webhook for deleted site: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/source/deploy", cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"replace-all"}`}); rec.Code != http.StatusNotFound {
		t.Fatalf("deploy for deleted site: %d %s", rec.Code, rec.Body.String())
	}
	if hits.Load() != before {
		t.Fatalf("deleted site started %d Git requests", hits.Load()-before)
	}
}
