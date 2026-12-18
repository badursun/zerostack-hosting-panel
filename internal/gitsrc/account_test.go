package gitsrc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeHost(t *testing.T) {
	for _, c := range []struct{ provider, host, want, code string }{
		{"github", "", "github.com", ""},
		{"gitlab", "https://Git.Example.com/", "git.example.com", ""},
		{"gitlab", "git.example.com/path", "", "git.host_invalid"},
		{"gitlab", "user@git.example.com", "", "git.host_invalid"},
		{"bitbucket", "", "", "git.provider_invalid"},
	} {
		got, err := NormalizeHost(c.provider, c.host)
		if got != c.want || codeOf(err) != c.code {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}

func TestAccountAPI(t *testing.T) {
	var leaked bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { leaked = true }))
	defer other.Close()
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.EscapedPath() {
		case "/api/v4/user":
			fmt.Fprint(w, `{"username":"acme"}`)
		case "/api/v4/projects":
			fmt.Fprintf(w, `[{"path_with_namespace":"acme/site","http_url_to_repo":"%s/acme/site.git","visibility":"private","default_branch":"main"},
				{"path_with_namespace":"evil/x","http_url_to_repo":"https://evil.example/x.git"}]`, srv.URL)
		case "/api/v4/projects/acme%2Fsite/repository/branches":
			fmt.Fprint(w, `[{"name":"main"},{"name":"dev"}]`)
		default:
			http.Redirect(w, r, other.URL, http.StatusFound)
		}
	}))
	defer srv.Close()
	a := Account{Provider: GitLab, Host: strings.TrimPrefix(srv.URL, "https://"), Token: "good"}
	ctx := context.Background()
	if _, err := a.Login(ctx); err == nil {
		t.Fatal("loopback API allowed by the production policy")
	}
	defer UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()

	if login, err := a.Login(ctx); err != nil || login != "acme" {
		t.Fatalf("login: %q %v", login, err)
	}
	repos, err := a.Repos(ctx)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/site" || !repos[0].Private {
		t.Fatalf("repos: %+v %v", repos, err)
	}
	if b, err := a.Branches(ctx, "acme/site"); err != nil || len(b) != 2 {
		t.Fatalf("branches: %v %v", b, err)
	}
	if _, err := a.Branches(ctx, "acme/../../user"); codeOf(err) != "source.repo_invalid" {
		t.Fatalf("path injection: %v", err)
	}
	// The token is not carried to another host by a redirect.
	if _, err := a.Branches(ctx, "acme/elsewhere"); err == nil || leaked {
		t.Fatalf("redirect followed: %v leaked=%v", err, leaked)
	}
	a.Token = "bad"
	if _, err := a.Login(ctx); codeOf(err) != "git.token_refused" {
		t.Fatalf("bad token: %v", err)
	}
}
