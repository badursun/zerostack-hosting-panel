package gitsrc

import (
	"archive/zip"
	"context"
	"errors"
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
)

func codeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestValidate(t *testing.T) {
	ok := []Source{
		{Repo: "https://github.com/acme/site.git", Branch: "main"},
		{Repo: "git@github.com:acme/site.git", Branch: "release/2026", Subdir: "public"},
		{Repo: "ssh://git@gitlab.example.com/acme/site", Branch: "main", Subdir: "/dist"},
	}
	for _, s := range ok {
		if _, err := s.Validate(); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	bad := map[string]Source{
		"source.repo_invalid":   {Repo: "http://github.com/a/b", Branch: "main"},
		"source.repo_invalid ":  {Repo: "file:///etc", Branch: "main"},
		"source.repo_invalid  ": {Repo: "https://user:token@example.com/a/b", Branch: "main"},
		"source.branch_invalid": {Repo: "https://github.com/a/b", Branch: "--upload-pack=x"},
		"source.subdir_invalid": {Repo: "https://github.com/a/b", Branch: "main", Subdir: "../etc"},
	}
	for want, s := range bad {
		if _, err := s.Validate(); codeOf(err) != strings.TrimSpace(want) {
			t.Errorf("%+v: %v", s, err)
		}
	}
}

func TestDeployKey(t *testing.T) {
	priv, pub, err := GenerateKey("zerostack s_abc")
	if err != nil || !strings.HasPrefix(pub, "ssh-ed25519 ") || !strings.HasSuffix(pub, " zerostack s_abc") {
		t.Fatalf("key: %q %v", pub, err)
	}
	again, err := PublicKeyOf(priv, "zerostack s_abc")
	if err != nil || again != pub {
		t.Fatalf("public key of stored private key: %q", again)
	}
}

func TestZipTree(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "public", "css"), 0o755)
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, "public", "index.html"), []byte("<h1>x</h1>"), 0o644)
	os.WriteFile(filepath.Join(dir, "public", "css", "a.css"), []byte("a{}"), 0o644)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("secret"), 0o644)
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme"), 0o644)
	dst := filepath.Join(t.TempDir(), "out.zip")
	if err := ZipTree(dir, "public", dst, 1<<20); err != nil {
		t.Fatal(err)
	}
	r, _ := zip.OpenReader(dst)
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	r.Close()
	if strings.Join(names, ",") != "css/a.css,index.html" && strings.Join(names, ",") != "index.html,css/a.css" {
		t.Fatalf("entries: %v", names)
	}
	os.Symlink("/etc/passwd", filepath.Join(dir, "public", "link.html"))
	if err := ZipTree(dir, "public", dst, 1<<20); codeOf(err) != "source.git_symlink" {
		t.Fatalf("symlink: %v", err)
	}
	if err := ZipTree(dir, "missing", dst, 1<<20); codeOf(err) != "source.subdir_invalid" {
		t.Fatalf("missing subdir: %v", err)
	}
	os.Remove(filepath.Join(dir, "public", "link.html"))
	if err := ZipTree(dir, "", dst, 5); codeOf(err) != "source.too_large" {
		t.Fatalf("size limit: %v", err)
	}
}

// TestCloneOverHTTPS clones from a real smart-HTTP server (git http-backend over TLS).
func TestCloneOverHTTPS(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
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
	os.MkdirAll(filepath.Join(work, "site"), 0o755)
	os.WriteFile(filepath.Join(work, "site", "index.html"), []byte("<h1>from git</h1>"), 0o644)
	run(work, "init", "-q", "-b", "main")
	run(work, "add", ".")
	run(work, "commit", "-q", "-m", "first")
	run(root, "clone", "-q", "--bare", work, "repo.git")

	srv := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	installHTTPS(srv.Client().Transport.(*http.Transport).TLSClientConfig)
	defer installHTTPS(nil)
	ctx := context.Background()

	// The production address policy refuses the loopback server.
	src := Source{Repo: srv.URL + "/repo.git", Branch: "main", Subdir: "site"}
	if _, err := Clone(ctx, src, filepath.Join(root, "c0"), nil, "", nil); codeOf(err) != "source.url_forbidden" {
		t.Fatalf("loopback clone allowed: %v", err)
	}

	Allow = func(netip.Addr) bool { return true }
	defer func() { Allow = fetch.Public }()
	res, err := Clone(ctx, src, filepath.Join(root, "c1"), nil, "", nil)
	if err != nil || len(res.Commit) != 40 {
		t.Fatalf("clone: %+v %v", res, err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "c1", "site", "index.html"))
	if string(b) != "<h1>from git</h1>" {
		t.Fatalf("checkout: %q", b)
	}
	if _, err := Clone(ctx, Source{Repo: srv.URL + "/repo.git", Branch: "nope"}, filepath.Join(root, "c2"), nil, "", nil); codeOf(err) != "source.git_not_found" {
		t.Fatalf("missing branch: %v", err)
	}
	if _, err := Clone(ctx, Source{Repo: srv.URL + "/missing.git", Branch: "main"}, filepath.Join(root, "c3"), nil, "", nil); err == nil {
		t.Fatal("missing repository cloned")
	}
}
