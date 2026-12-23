package gitsrc

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
)

// Git hosting providers an account can be connected to.
const (
	GitHub = "github"
	GitLab = "gitlab"
)

var (
	ErrProvider = &Error{"git.provider_invalid"}
	ErrHost     = &Error{"git.host_invalid"}
	ErrToken    = &Error{"git.token_refused"}
	ErrAPI      = &Error{"git.api_failed"}
)

// Account is a connected account: where it lives and the access token that reads it.
type Account struct {
	Provider string
	Host     string // host[:port], e.g. github.com
	Token    string
}

// Repo is a repository the account can read.
type Repo struct {
	FullName string `json:"full_name"`
	URL      string `json:"url"` // HTTPS clone address
	Private  bool   `json:"private"`
	Branch   string `json:"default_branch"`
}

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)

// NormalizeHost validates the provider and host of an account; an empty host means the
// provider's public service.
func NormalizeHost(provider, host string) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(strings.TrimPrefix(host, "https://"), "/")
	switch provider {
	case GitHub, GitLab:
	default:
		return "", ErrProvider
	}
	if host == "" {
		return provider + ".com", nil
	}
	if !hostRe.MatchString(host) || len(host) > 253 {
		return "", ErrHost
	}
	return host, nil
}

func (a Account) base() string {
	switch {
	case a.Provider == GitLab:
		return "https://" + a.Host + "/api/v4"
	case a.Host == "github.com":
		return "https://api.github.com"
	default:
		return "https://" + a.Host + "/api/v3" // GitHub Enterprise Server
	}
}

// sameHostOnly follows redirects only within one host, so a token never reaches another.
func sameHostOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

func newHTTPClient(tlsConf *tls.Config, timeout time.Duration) *http.Client {
	allow := Allow // fixed per client
	return &http.Client{Timeout: timeout, CheckRedirect: sameHostOnly, Transport: &limitedHTTPTransport{base: &http.Transport{
		// Public addresses only, checked at connect time; no environment proxy.
		DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
			return fetch.Dialer(allow).DialContext(ctx, n, a)
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		TLSClientConfig:       tlsConf,
	}}}
}

// apiClient talks to the providers' REST APIs (replaced in tests by UseTestTLS).
var apiClient = newHTTPClient(nil, 30*time.Second)

func (a Account) get(ctx context.Context, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base()+path, nil)
	if err != nil {
		return ErrAPI
	}
	req.Header.Set("User-Agent", "ZeroStack")
	req.Header.Set("Accept", "application/json")
	if a.Provider == GitLab {
		req.Header.Set("PRIVATE-TOKEN", a.Token)
	} else {
		req.Header.Set("Authorization", "Bearer "+a.Token)
	}
	res, err := apiClient.Do(req)
	if err != nil {
		if strings.Contains(err.Error(), fetch.ErrForbidden.Code) {
			return ErrForbidden
		}
		return ErrAPI
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrToken
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: HTTP %d", ErrAPI, res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(dst); err != nil {
		return ErrAPI
	}
	return nil
}

// Login returns the account's user name, which also proves that the token works.
func (a Account) Login(ctx context.Context) (string, error) {
	var u struct {
		Login    string `json:"login"`
		Username string `json:"username"`
	}
	if err := a.get(ctx, "/user", &u); err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", ErrAPI
		}
		return "", err
	}
	if a.Provider == GitLab {
		u.Login = u.Username
	}
	if u.Login == "" {
		return "", ErrAPI
	}
	return u.Login, nil
}

const perPage = 100

// Repos lists the repositories the token can read, most recently used first (at most 1000).
func (a Account) Repos(ctx context.Context) ([]Repo, error) {
	out := []Repo{}
	for page := 1; page <= 10; page++ {
		var items []struct {
			FullName   string `json:"full_name"`           // GitHub
			CloneURL   string `json:"clone_url"`           // GitHub
			Private    bool   `json:"private"`             // GitHub
			Path       string `json:"path_with_namespace"` // GitLab
			HTTPURL    string `json:"http_url_to_repo"`    // GitLab
			Visibility string `json:"visibility"`
			Branch     string `json:"default_branch"`
		}
		q := fmt.Sprintf("/user/repos?sort=pushed&per_page=%d&page=%d", perPage, page)
		if a.Provider == GitLab {
			q = fmt.Sprintf("/projects?membership=true&order_by=last_activity_at&per_page=%d&page=%d", perPage, page)
		}
		if err := a.get(ctx, q, &items); err != nil {
			return nil, err
		}
		for _, it := range items {
			r := Repo{FullName: it.FullName, URL: it.CloneURL, Private: it.Private, Branch: it.Branch}
			if a.Provider == GitLab {
				r.FullName, r.URL, r.Private = it.Path, it.HTTPURL, it.Visibility != "public"
			}
			if a.Owns(r.URL) {
				out = append(out, r)
			}
		}
		if len(items) < perPage {
			break
		}
	}
	return out, nil
}

// Branches lists the branch names of a repository ("owner/name").
func (a Account) Branches(ctx context.Context, repo string) ([]string, error) {
	if !repoRe.MatchString(repo) || strings.Contains(repo, "..") {
		return nil, ErrRepo
	}
	path := "/repos/" + repo + "/branches"
	if a.Provider == GitLab {
		path = "/projects/" + url.PathEscape(repo) + "/repository/branches"
	}
	var items []struct {
		Name string `json:"name"`
	}
	if err := a.get(ctx, fmt.Sprintf("%s?per_page=%d", path, perPage), &items); err != nil {
		return nil, err
	}
	out := []string{}
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out, nil
}

var repoRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)+$`)

// Owns reports whether a repository address is on the account's own host over HTTPS: the
// token is only ever sent there.
func (a Account) Owns(repo string) bool {
	u, err := url.Parse(repo)
	return err == nil && u.Scheme == "https" && u.User == nil && strings.EqualFold(u.Host, a.Host)
}
