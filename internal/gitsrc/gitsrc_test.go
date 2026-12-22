package gitsrc

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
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
	// A symlink in a parent component of the subdir must not escape the repository.
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "site"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "site", "secret.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "parent-link")); err != nil {
		t.Fatal(err)
	}
	if err := ZipTree(dir, "parent-link/site", dst, 1<<20); codeOf(err) != "source.git_symlink" {
		t.Fatalf("symlinked parent component: %v", err)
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

	defer UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()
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

func TestPinSSHURL(t *testing.T) {
	ip4 := netip.MustParseAddr("192.0.2.10")
	ip6 := netip.MustParseAddr("2001:db8::10")
	cases := []struct {
		in, want string
		ip       netip.Addr
	}{
		{"git@github.com:acme/site.git", "git@192.0.2.10:acme/site.git", ip4},
		{"ssh://git@gitlab.example.com/acme/site", "ssh://git@192.0.2.10:22/acme/site", ip4},
		{"ssh://git@gitlab.example.com:2222/acme/site", "ssh://git@192.0.2.10:2222/acme/site", ip4},
		{"ssh://git@gitlab.example.com/acme/site", "ssh://git@[2001:db8::10]:22/acme/site", ip6},
	}
	for _, tc := range cases {
		got, err := pinSSHURL(tc.in, tc.ip)
		if err != nil || got != tc.want {
			t.Errorf("pinSSHURL(%q, %s) = %q, %v; want %q", tc.in, tc.ip, got, err, tc.want)
		}
	}
}

// TestSSHCloneDialsCheckedIP simulates DNS rebinding: the first (checked) lookup returns
// the local listener, a second lookup would return a different address. Clone must dial
// the checked IP without resolving again.
func TestSSHCloneDialsCheckedIP(t *testing.T) {
	prevAllow, prevLookup := Allow, lookupIP
	defer func() { Allow, lookupIP = prevAllow, prevLookup }()
	allowed := netip.MustParseAddr("127.0.0.1")
	Allow = func(a netip.Addr) bool { return a.Unmap() == allowed }
	var lookups atomic.Int32
	lookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "rebind.invalid" {
			t.Fatalf("unexpected lookup for %q", host)
		}
		if lookups.Add(1) == 1 {
			return []netip.Addr{allowed}, nil
		}
		return []netip.Addr{netip.MustParseAddr("192.168.1.50")}, nil
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepted atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	priv, _, err := GenerateKey("zerostack test")
	if err != nil {
		t.Fatal(err)
	}
	src := Source{Repo: "ssh://git@rebind.invalid:" + strconv.Itoa(port) + "/acme/site.git", Branch: "main"}
	if _, err := Clone(context.Background(), src, filepath.Join(t.TempDir(), "repo"), priv, "", nil); err == nil {
		t.Fatal("clone against a closed listener succeeded")
	}
	if accepted.Load() < 1 {
		t.Fatal("clone did not connect to the checked IP")
	}
	if lookups.Load() != 1 {
		t.Fatalf("host resolved %d times, want exactly 1", lookups.Load())
	}
}

func TestCloneWithLimitRejectsLargeTreeAndTransfer(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	run := func(dir string, args ...string) {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	os.MkdirAll(filepath.Join(work, "site"), 0o755)
	os.WriteFile(filepath.Join(work, "site", "index.html"), []byte("<h1>x</h1>"), 0o644)
	// Compressible large tree: small transfer, large checkout.
	if err := os.WriteFile(filepath.Join(work, "site", "big.txt"), make([]byte, 256<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	run(work, "init", "-q", "-b", "main")
	run(work, "add", ".")
	run(work, "commit", "-q", "-m", "first")
	run(root, "clone", "-q", "--bare", work, "repo.git")

	srv := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	defer UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()
	ctx := context.Background()
	src := Source{Repo: srv.URL + "/repo.git", Branch: "main", Subdir: "site"}

	dir := filepath.Join(t.TempDir(), "tree")
	if _, err := CloneWithLimit(ctx, src, dir, nil, "", nil, 64<<10); codeOf(err) != "source.too_large" {
		t.Fatalf("large tree clone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "site", "big.txt")); !os.IsNotExist(err) {
		t.Fatalf("large tree was checked out: %v", err)
	}

	// Incompressible blob whose packfile exceeds the transfer budget.
	random := make([]byte, 64<<10)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "site", "big.txt"), random, 0o644); err != nil {
		t.Fatal(err)
	}
	run(work, "add", ".")
	run(work, "commit", "-q", "-m", "random")
	run(work, "push", "-q", filepath.Join(root, "repo.git"), "main")

	dir = filepath.Join(t.TempDir(), "transfer")
	if _, err := CloneWithLimit(ctx, src, dir, nil, "", nil, 8<<10); codeOf(err) != "source.too_large" {
		t.Fatalf("large transfer clone: %v", err)
	}
}
