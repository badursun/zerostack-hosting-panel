// Package gitsrc fetches a site from a Git repository (ADR-0011): a shallow clone of one
// branch with a pure-Go client, HTTPS for public repositories, SSH with a per-site deploy key
// for private ones, public addresses only, and the checked-out files packed into a ZIP that
// goes through the same validation as an upload.
package gitsrc

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"golang.org/x/crypto/ssh"

	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
)

// Error is a refusal with a stable code.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

var (
	ErrRepo      = &Error{"source.repo_invalid"}
	ErrBranch    = &Error{"source.branch_invalid"}
	ErrSubdir    = &Error{"source.subdir_invalid"}
	ErrForbidden = &Error{"source.url_forbidden"}
	ErrAuth      = &Error{"source.git_auth"}
	ErrHostKey   = &Error{"source.git_host_key"}
	ErrClone     = &Error{"source.git_failed"}
	ErrNotFound  = &Error{"source.git_not_found"}
	ErrSymlink   = &Error{"source.git_symlink"}
	ErrTooLarge  = &Error{"source.too_large"}
)

// Source describes where a site's files come from.
type Source struct {
	Repo   string // https://host/owner/repo(.git) or git@host:owner/repo(.git) / ssh://git@host/...
	Branch string
	Subdir string // optional folder inside the repository
}

var (
	scpLike  = regexp.MustCompile(`^([A-Za-z0-9._-]+)@([A-Za-z0-9.-]+):([A-Za-z0-9._/~-]+)$`)
	branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

// Parsed is a validated repository address.
type Parsed struct {
	URL  string // what is handed to the Git client
	Host string
	SSH  bool
}

// ParseRepo validates a repository address.
func ParseRepo(repo string) (Parsed, error) {
	repo = strings.TrimSpace(repo)
	if m := scpLike.FindStringSubmatch(repo); m != nil {
		if strings.Contains(m[3], "..") {
			return Parsed{}, ErrRepo
		}
		return Parsed{URL: repo, Host: m[2], SSH: true}, nil
	}
	u, err := url.Parse(repo)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Path, "..") || len(repo) > 500 {
		return Parsed{}, ErrRepo
	}
	switch u.Scheme {
	case "https":
		if u.User != nil {
			return Parsed{}, ErrRepo // no credentials in URLs; private repositories use a deploy key
		}
		return Parsed{URL: u.String(), Host: u.Hostname()}, nil
	case "ssh":
		return Parsed{URL: u.String(), Host: u.Hostname(), SSH: true}, nil
	}
	return Parsed{}, ErrRepo
}

// Validate checks a source.
func (s Source) Validate() (Parsed, error) {
	p, err := ParseRepo(s.Repo)
	if err != nil {
		return p, err
	}
	if !branchRe.MatchString(s.Branch) || strings.Contains(s.Branch, "..") || strings.HasPrefix(s.Branch, "-") {
		return p, ErrBranch
	}
	if s.Subdir != "" {
		clean := path.Clean("/" + s.Subdir)
		if strings.Contains(s.Subdir, "..") || strings.ContainsAny(s.Subdir, "\\\x00") || clean == "/" && s.Subdir != "/" {
			return p, ErrSubdir
		}
	}
	return p, nil
}

// GenerateKey creates an Ed25519 deploy key: the private key in OpenSSH PEM, and the public
// key in authorized_keys format to paste into GitHub/GitLab (read-only).
func GenerateKey(comment string) (privPEM []byte, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return nil, "", err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	return pem.EncodeToMemory(block), line + " " + comment, nil
}

// PublicKeyOf returns the authorized_keys line of a stored private key.
func PublicKeyOf(privPEM []byte, comment string) (string, error) {
	signer, err := ssh.ParsePrivateKey(privPEM)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " " + comment, nil
}

// Allow decides which addresses may be contacted (fetch.Public in production).
var Allow = fetch.Public

// lookupIP resolves a host name; replaced in tests to simulate DNS rebinding.
var lookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func init() { installHTTPS(nil) }

// installHTTPS routes the Git client's HTTPS through a dialer that refuses non-public
// addresses, without environment proxies. tlsConf is for tests (custom roots).
func installHTTPS(tlsConf *tls.Config) {
	client.InstallProtocol("https", githttp.NewClient(newHTTPClient(tlsConf, 10*time.Minute)))
}

// checkHost resolves host once, refuses any non-allowed address and returns the checked
// address chosen for the connection. SSH has no dial hook in go-git, so Clone connects to
// this exact IP (never re-resolving the host name) and the host key callback re-checks the
// remote IP.
func checkHost(ctx context.Context, host string) (netip.Addr, error) {
	addrs, err := lookupIP(ctx, host)
	if err != nil || len(addrs) == 0 {
		return netip.Addr{}, ErrClone
	}
	var chosen netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if !Allow(a) {
			return netip.Addr{}, ErrForbidden
		}
		if !chosen.IsValid() {
			chosen = a
		}
	}
	return chosen, nil
}

// pinSSHURL rewrites an SSH repository address to use ip instead of its host name, so the
// Git client dials the same IP that checkHost approved (no second DNS lookup: DNS rebinding
// cannot redirect the connection). scp-like addresses keep their path form.
func pinSSHURL(raw string, ip netip.Addr) (string, error) {
	if m := scpLike.FindStringSubmatch(raw); m != nil {
		if !strings.Contains(ip.String(), ":") {
			return m[1] + "@" + ip.String() + ":" + m[3], nil
		}
		u := &url.URL{Scheme: "ssh", User: url.User(m[1]), Host: net.JoinHostPort(ip.String(), "22"), Path: "/" + m[3]}
		return u.String(), nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ssh" || u.Hostname() == "" {
		return "", ErrRepo
	}
	port := u.Port()
	if port == "" {
		port = "22"
	}
	path := u.Path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	out := &url.URL{Scheme: "ssh", Host: net.JoinHostPort(ip.String(), port), Path: path}
	if u.User != nil {
		out.User = url.User(u.User.Username())
	}
	return out.String(), nil
}

// Result is what a clone produced.
type Result struct {
	Commit  string
	HostKey string // the server's SSH host key, recorded on first use (TOFU)
}

// Clone fetches the branch head into dir. privPEM may be nil for public repositories;
// knownHostKey, when set, must match the server's SSH host key. An account's token, when
// given, is used for HTTPS and only on that account's host.
func Clone(ctx context.Context, src Source, dir string, privPEM []byte, knownHostKey string, acct *Account) (Result, error) {
	return clone(ctx, src, dir, privPEM, knownHostKey, acct, 0)
}

// CloneWithLimit is Clone bounded to maxBytes for the transfer, the received objects and the
// checked-out tree, run in a child process with its own memory limit.
func CloneWithLimit(ctx context.Context, src Source, dir string, privPEM []byte, knownHostKey string, acct *Account, maxBytes int64) (Result, error) {
	return cloneIsolated(ctx, src, dir, privPEM, knownHostKey, acct, maxBytes)
}

func clone(ctx context.Context, src Source, dir string, privPEM []byte, knownHostKey string, acct *Account, maxBytes int64) (Result, error) {
	p, err := src.Validate()
	if err != nil {
		return Result{}, err
	}
	checkedIP, err := checkHost(ctx, p.Host)
	if err != nil {
		return Result{}, err
	}
	cloneURL := p.URL
	if p.SSH {
		if cloneURL, err = pinSSHURL(p.URL, checkedIP); err != nil {
			return Result{}, err
		}
	}
	var res Result
	opts := &git.CloneOptions{
		URL: cloneURL, ReferenceName: plumbing.NewBranchReferenceName(src.Branch),
		SingleBranch: true, Depth: 1, NoCheckout: true, Tags: git.NoTags,
	}
	if acct != nil {
		if !acct.Owns(p.URL) {
			return Result{}, ErrRepo
		}
		opts.Auth = &githttp.BasicAuth{Username: "oauth2", Password: acct.Token}
	}
	if p.SSH {
		if len(privPEM) == 0 {
			return Result{}, ErrAuth
		}
		auth, err := gitssh.NewPublicKeys("git", privPEM, "")
		if err != nil {
			return Result{}, ErrAuth
		}
		auth.HostKeyCallback = func(_ string, remote net.Addr, key ssh.PublicKey) error {
			// The TCP connection must have reached the address approved by checkHost.
			tcp, ok := remote.(*net.TCPAddr)
			if !ok {
				return ErrForbidden
			}
			remoteIP, ok := netip.AddrFromSlice(tcp.IP)
			if !ok || remoteIP.Unmap() != checkedIP || !Allow(remoteIP.Unmap()) {
				return ErrForbidden
			}
			got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			if knownHostKey != "" && knownHostKey != got {
				return ErrHostKey
			}
			res.HostKey = got
			return nil
		}
		opts.Auth = auth
	}
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	cloneCtx := ctx
	stopWatch := func() {}
	if maxBytes > 0 {
		ctx = context.WithValue(ctx, cloneBudgetKey{}, &cloneBudget{remaining: maxBytes})
		// What the transfer writes is measured on disk too, whatever the transport (SSH has no
		// byte counter). The checkout that follows is bounded by validateTree.
		var cancelCause context.CancelCauseFunc
		cloneCtx, cancelCause = context.WithCancelCause(ctx)
		watchCtx, stop := context.WithCancel(cloneCtx)
		stopWatch = stop
		go watchDisk(watchCtx, dir, maxBytes, cancelCause)
		defer cancelCause(nil)
	}
	repo, err := git.PlainCloneContext(cloneCtx, dir, false, opts)
	stopWatch()
	if errors.Is(context.Cause(cloneCtx), ErrTooLarge) {
		return Result{}, ErrTooLarge
	}
	if err != nil {
		if diskfull.IsFull(err) {
			return Result{}, err
		}
		if errors.Is(err, ErrTooLarge) || strings.Contains(err.Error(), ErrTooLarge.Code) {
			return Result{}, ErrTooLarge
		}
		var he *Error
		switch {
		case errors.As(err, &he):
			return Result{}, he
		case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
			return Result{}, ErrAuth
		case errors.Is(err, transport.ErrRepositoryNotFound), errors.Is(err, plumbing.ErrReferenceNotFound):
			return Result{}, ErrNotFound
		case strings.Contains(err.Error(), "url_forbidden"):
			return Result{}, ErrForbidden
		case strings.Contains(err.Error(), "unable to authenticate"), strings.Contains(err.Error(), "handshake failed"):
			if strings.Contains(err.Error(), "source.git_host_key") {
				return Result{}, ErrHostKey
			}
			return Result{}, ErrAuth
		case strings.Contains(err.Error(), "couldn't find remote ref"):
			return Result{}, ErrNotFound
		}
		return Result{}, fmt.Errorf("%w: %w", ErrClone, err)
	}
	head, err := repo.Head()
	if err != nil {
		return Result{}, ErrClone
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return Result{}, ErrClone
	}
	tree, err := commit.Tree()
	if err != nil {
		return Result{}, ErrClone
	}
	if err := validateTree(ctx, tree, maxBytes); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Result{}, fmt.Errorf("%w: %w", ErrClone, err)
		}
		return Result{}, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return Result{}, ErrClone
	}
	if err := wt.Checkout(&git.CheckoutOptions{Hash: head.Hash(), Force: true}); err != nil {
		return Result{}, ErrClone
	}
	res.Commit = head.Hash().String()
	return res, nil
}

// ZipTree packs dir/subdir (without .git) into a ZIP at dst, refusing symbolic links and
// stopping at maxBytes of content.
func ZipTree(dir, subdir, dst string, maxBytes int64) error {
	repo, err := os.OpenRoot(dir)
	if err != nil {
		return ErrSubdir
	}
	defer repo.Close()
	sub := strings.TrimPrefix(path.Clean("/"+subdir), "/")
	if sub == "" {
		sub = "."
	}
	if sub != "." {
		cur := ""
		for _, part := range strings.Split(sub, "/") {
			if part == "" {
				continue
			}
			cur = path.Join(cur, part)
			st, lerr := repo.Lstat(cur)
			if lerr != nil {
				return ErrSubdir
			}
			if st.Mode()&fs.ModeSymlink != 0 {
				return ErrSymlink
			}
			if !st.IsDir() {
				return ErrSubdir
			}
		}
	}
	root, err := repo.OpenRoot(sub)
	if err != nil {
		return ErrSubdir
	}
	defer root.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	var total int64
	walkErr := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		rel := p
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return ErrSymlink
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if total += info.Size(); total > maxBytes {
			return ErrTooLarge
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: rel, Method: zip.Deflate})
		if err != nil {
			return err
		}
		f, err := root.FS().Open(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		f.Close()
		return err
	})
	if err := zw.Close(); walkErr == nil {
		walkErr = err
	}
	if err := out.Close(); walkErr == nil {
		walkErr = err
	}
	if walkErr != nil {
		os.Remove(dst)
	}
	return walkErr
}

// UseTestTLS trusts a test server's certificate and allows any address (tests only).
// Clones then run in this process, where the certificate is installed (see UseTestWorker).
func UseTestTLS(conf *tls.Config) (restore func()) {
	prev, prevIn := Allow, cloneInWorker
	Allow = func(netip.Addr) bool { return true }
	cloneInWorker = false
	installHTTPS(conf)
	apiClient = newHTTPClient(conf, 30*time.Second)
	return func() {
		Allow, cloneInWorker = prev, prevIn
		installHTTPS(nil)
		apiClient = newHTTPClient(nil, 30*time.Second)
	}
}
