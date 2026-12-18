package control

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	// A bare repository served over HTTPS by git http-backend.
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
	srv := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	defer gitsrc.UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()

	put := `{"repo":"` + srv.URL + `/repo.git","branch":"main","subdir":"public","auto_deploy":true}`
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
}
