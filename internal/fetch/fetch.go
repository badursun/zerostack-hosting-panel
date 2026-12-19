// Package fetch downloads site archives from a URL without letting the URL reach the
// server's private network (SSRF): https only, public unicast addresses checked when each
// connection is made (so DNS rebinding and redirects are covered), few redirects, size and
// time limits.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
)

// Error is a refusal with a stable code.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

var (
	ErrInvalidURL = &Error{"source.url_invalid"}
	ErrForbidden  = &Error{"source.url_forbidden"}
	ErrTooLarge   = &Error{"source.too_large"}
	ErrFailed     = &Error{"source.download_failed"}
)

// Public reports whether an address may be contacted: global unicast, not private,
// loopback, link-local, CGNAT, multicast or unspecified.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() || !a.IsGlobalUnicast() {
		return false
	}
	for _, p := range []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"), // scan-private:allow (special-purpose ranges)
		netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2001:db8::/32"),
	} {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// Dialer returns a dialer that refuses non-public addresses at connect time.
func Dialer(allow func(netip.Addr) bool) *net.Dialer {
	return &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return ErrForbidden
			}
			a, err := netip.ParseAddr(host)
			if err != nil || !allow(a) {
				return ErrForbidden
			}
			return nil
		},
	}
}

// Fetcher downloads archives.
type Fetcher struct {
	Client   *http.Client
	MaxBytes int64
	// AllowHTTP is for tests only.
	AllowHTTP bool
}

// New returns a fetcher limited to public https addresses.
func New(maxBytes int64) *Fetcher { return NewWith(maxBytes, Public) }

// NewWith uses a custom address policy (tests).
func NewWith(maxBytes int64, allow func(netip.Addr) bool) *Fetcher {
	f := &Fetcher{MaxBytes: maxBytes}
	tr := &http.Transport{
		DialContext:           Dialer(allow).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		Proxy:                 nil, // never through an environment proxy
	}
	f.Client = &http.Client{
		Transport: tr,
		Timeout:   10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return ErrFailed
			}
			return f.checkURL(req.URL)
		},
	}
	return f
}

func (f *Fetcher) checkURL(u *url.URL) error {
	if u.Scheme != "https" && !(f.AllowHTTP && u.Scheme == "http") {
		return ErrInvalidURL
	}
	if u.User != nil || u.Hostname() == "" {
		return ErrInvalidURL
	}
	return nil
}

// Download saves the resource at rawURL into dst and returns a display name for it.
func (f *Fetcher) Download(ctx context.Context, rawURL, dst string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || len(rawURL) > 2048 {
		return "", ErrInvalidURL
	}
	if err := f.checkURL(u); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", ErrInvalidURL
	}
	req.Header.Set("User-Agent", "ZeroStack")
	res, err := f.Client.Do(req)
	if err != nil {
		var fe *Error
		if errors.As(err, &fe) {
			return "", fe
		}
		return "", ErrFailed
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", ErrFailed
	}
	if res.ContentLength > f.MaxBytes {
		return "", ErrTooLarge
	}
	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(res.Body, f.MaxBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		if diskfull.IsFull(err) {
			return "", err
		}
		return "", ErrFailed
	}
	if n > f.MaxBytes {
		os.Remove(dst)
		return "", ErrTooLarge
	}
	name := path.Base(res.Request.URL.Path)
	if name == "." || name == "/" {
		name = ""
	}
	return fmt.Sprintf("%s/%s", res.Request.URL.Host, name), nil
}
