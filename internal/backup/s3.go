// Package backup keeps restore points of every site and of the control database in private
// S3-compatible storage (ADR-0005), and restores them.
package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// S3 is a minimal S3 client (Signature Version 4, path-style addressing): only what backups
// need. Objects are sent in one PUT, so an interrupted upload never leaves parts behind.
type S3 struct {
	Endpoint  string // https://<account>.r2.cloudflarestorage.com
	Region    string // "auto" for R2
	Bucket    string
	AccessKey string
	SecretKey string
	HTTP      *http.Client
	now       func() time.Time
}

// maxObject is S3's limit for a single PUT.
const maxObject = 5 << 30

// ErrNoObject means the key does not exist.
var ErrNoObject = errors.New("object does not exist")

// Object is a listed object.
type Object struct {
	Key      string
	Size     int64
	Modified time.Time
}

const emptySHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

var defaultHTTP = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
		IdleConnTimeout:       time.Minute,
	},
	// A signature is only valid for the address it was made for.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *S3) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTP
}

// transferTime bounds one transfer: two minutes plus the time at 100 KB/s.
func transferTime(size int64) time.Duration {
	return 2*time.Minute + time.Duration(size/100_000)*time.Second
}

// escape percent-encodes as SigV4 requires (RFC 3986 unreserved characters stay).
func escape(s string, slash bool) string {
	var b strings.Builder
	for i := range len(s) {
		ch := s[i]
		switch {
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', strings.IndexByte("-_.~", ch) >= 0, ch == '/' && slash:
			b.WriteByte(ch)
		default:
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func hmacSHA(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}

func (c *S3) request(ctx context.Context, method, key string, query map[string]string, body io.Reader, size int64, sum string) (*http.Response, error) {
	base, err := url.Parse(strings.TrimSuffix(c.Endpoint, "/"))
	if err != nil {
		return nil, err
	}
	path := escape(base.Path, true) + "/" + escape(c.Bucket, false)
	if key != "" {
		path += "/" + escape(key, true)
	}
	var parts []string
	for k, v := range query {
		parts = append(parts, escape(k, false)+"="+escape(v, false))
	}
	slices.Sort(parts)
	rawQuery := strings.Join(parts, "&")
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return nil, err
	}
	u := &url.URL{Scheme: base.Scheme, Host: base.Host, Path: decoded, RawPath: path, RawQuery: rawQuery}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	c.sign(req, method, base.Host, path, rawQuery, sum, now().UTC().Format("20060102T150405Z"))
	return c.client().Do(req)
}

// sign adds the Signature Version 4 headers. path and rawQuery are already encoded.
func (c *S3) sign(req *http.Request, method, host, path, rawQuery, sum, stamp string) {
	date := stamp[:8]
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", sum)
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{method, path, rawQuery,
		"host:" + host, "x-amz-content-sha256:" + sum, "x-amz-date:" + stamp, "", signed, sum}, "\n")
	scope := date + "/" + c.Region + "/s3/aws4_request"
	digest := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	k := hmacSHA(hmacSHA(hmacSHA(hmacSHA([]byte("AWS4"+c.SecretKey), date), c.Region), "s3"), "aws4_request")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+", SignedHeaders="+signed+
		", Signature="+hex.EncodeToString(hmacSHA(k, toSign)))
}

// statusError describes a refused request without echoing anything secret.
func statusError(op string, res *http.Response) error {
	var e struct{ Code string }
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8<<10))
	_ = xml.Unmarshal(b, &e)
	if res.StatusCode == http.StatusNotFound && e.Code != "NoSuchBucket" {
		return ErrNoObject
	}
	return &statusErr{op: op, status: res.StatusCode, code: e.Code}
}

// Refused reports whether storage answered but refused the credentials or the bucket.
func Refused(err error) (denied, noBucket bool) {
	var e *statusErr
	if !errors.As(err, &e) {
		return false, false
	}
	return e.status == http.StatusForbidden || e.status == http.StatusUnauthorized || e.status == http.StatusBadRequest, e.code == "NoSuchBucket"
}

type statusErr struct {
	op, code string
	status   int
}

func (e *statusErr) Error() string {
	return fmt.Sprintf("storage: %s: HTTP %d %s", e.op, e.status, e.code)
}

// retry repeats an operation on network errors, 429 and 5xx.
func retry(ctx context.Context, fn func() error) error {
	for attempt := 0; ; attempt++ {
		err := fn()
		var se *statusErr
		if err == nil || errors.Is(err, ErrNoObject) || errors.Is(err, errListPageTooLarge) || attempt == 3 || ctx.Err() != nil ||
			errors.As(err, &se) && se.status != http.StatusTooManyRequests && se.status < 500 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond << attempt):
		}
	}
}

// PutFile uploads a file whose SHA-256 (hex) is sum; storage verifies it on arrival.
func (c *S3) PutFile(ctx context.Context, key, path, sum string) error {
	return retry(ctx, func() error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if st.Size() > maxObject {
			return fmt.Errorf("%s is larger than 5 GiB", key)
		}
		ctx, cancel := context.WithTimeout(ctx, transferTime(st.Size()))
		defer cancel()
		// NopCloser: the transport must not close the file we still own.
		res, err := c.request(ctx, http.MethodPut, key, nil, io.NopCloser(f), st.Size(), sum)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return statusError("put", res)
		}
		return nil
	})
}

// Size returns an object's size, or ErrNoObject.
func (c *S3) Size(ctx context.Context, key string) (size int64, err error) {
	err = retry(ctx, func() error {
		res, err := c.request(ctx, http.MethodHead, key, nil, nil, 0, emptySHA)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return statusError("head", res)
		}
		size = res.ContentLength
		return nil
	})
	return size, err
}

// GetFile downloads an object to path and returns its SHA-256; larger than limit is refused.
func (c *S3) GetFile(ctx context.Context, key, path string, limit int64) (sum string, size int64, err error) {
	err = retry(ctx, func() error {
		ctx, cancel := context.WithTimeout(ctx, transferTime(limit))
		defer cancel()
		res, err := c.request(ctx, http.MethodGet, key, nil, nil, 0, emptySHA)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return statusError("get", res)
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		h := sha256.New()
		size, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, limit+1))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && res.ContentLength >= 0 && size <= limit && size != res.ContentLength {
			err = io.ErrUnexpectedEOF
		}
		sum = hex.EncodeToString(h.Sum(nil))
		return err
	})
	if err == nil && size > limit {
		err = fmt.Errorf("%s is larger than expected", key)
	}
	return sum, size, err
}

// Delete removes an object; a missing one is fine.
func (c *S3) Delete(ctx context.Context, key string) error {
	err := retry(ctx, func() error {
		res, err := c.request(ctx, http.MethodDelete, key, nil, nil, 0, emptySHA)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusOK {
			return statusError("delete", res)
		}
		return nil
	})
	if errors.Is(err, ErrNoObject) {
		return nil
	}
	return err
}

// Probe proves that the keys may list, write, read and delete below key's folder. The small
// test object is removed again. It keeps the object in memory: the control container may run
// with a read-only root file system and only its data directory writable.
func (c *S3) Probe(ctx context.Context, key string) error {
	body := []byte("ZeroStack connection test\n")
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])
	if err := c.putBytes(ctx, key, body, sumHex); err != nil {
		return err
	}
	objs, listErr := c.List(ctx, key)
	if listErr == nil && len(objs) != 1 {
		listErr = errors.New("storage: the test object is not listed")
	}
	got, _, _, getErr := c.getBytes(ctx, key, 1<<10)
	if getErr == nil && got != sumHex {
		getErr = errors.New("storage: the test object came back changed")
	}
	return errors.Join(listErr, getErr, c.Delete(ctx, key))
}

func (c *S3) putBytes(ctx context.Context, key string, body []byte, sum string) error {
	size := int64(len(body))
	return retry(ctx, func() error {
		ctx, cancel := context.WithTimeout(ctx, transferTime(size))
		defer cancel()
		res, err := c.request(ctx, http.MethodPut, key, nil, bytes.NewReader(body), size, sum)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return statusError("put", res)
		}
		return nil
	})
}

func (c *S3) getBytes(ctx context.Context, key string, limit int64) (sum string, size int64, data []byte, err error) {
	err = retry(ctx, func() error {
		ctx, cancel := context.WithTimeout(ctx, transferTime(limit))
		defer cancel()
		res, err := c.request(ctx, http.MethodGet, key, nil, nil, 0, emptySHA)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return statusError("get", res)
		}
		var buf bytes.Buffer
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(&buf, h), io.LimitReader(res.Body, limit+1))
		if err == nil && res.ContentLength >= 0 && n <= limit && n != res.ContentLength {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return err
		}
		if n > limit {
			return fmt.Errorf("%s is larger than expected", key)
		}
		sum, size, data = hex.EncodeToString(h.Sum(nil)), n, buf.Bytes()
		return nil
	})
	return sum, size, data, err
}

// A storage listing is bounded: a broken or hostile endpoint cannot fill memory with an endless
// page or an endless chain of pages, or hold a backup, restore or update with a stalled answer.
var (
	listPageBytes   int64 = 8 << 20          // one page of at most 1,000 keys is far smaller
	listMaxObjects        = 2_000_000        // more than any installation's backup holds
	listPageTimeout       = 60 * time.Second // per page, each attempt
)

const listPageKeys = 1000

// List returns every object below prefix, in key order.
func (c *S3) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	token := ""
	for {
		q := map[string]string{"list-type": "2", "prefix": prefix, "max-keys": strconv.Itoa(listPageKeys)}
		if token != "" {
			q["continuation-token"] = token
		}
		var page struct {
			Contents []struct {
				Key          string
				Size         int64
				LastModified time.Time
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		err := retry(ctx, func() error {
			pctx, cancel := context.WithTimeout(ctx, listPageTimeout)
			defer cancel()
			res, err := c.request(pctx, http.MethodGet, "", q, nil, 0, emptySHA)
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return statusError("list", res)
			}
			page.Contents = nil
			body := &io.LimitedReader{R: res.Body, N: listPageBytes + 1}
			if err := xml.NewDecoder(body).Decode(&page); err != nil {
				if body.N <= 0 {
					return errListPageTooLarge
				}
				return err
			}
			if body.N <= 0 {
				return errListPageTooLarge
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(page.Contents) > listPageKeys {
			return nil, errors.New("storage: list: page longer than asked for")
		}
		if len(out)+len(page.Contents) > listMaxObjects {
			return nil, errors.New("storage: list: too many objects")
		}
		for _, o := range page.Contents {
			out = append(out, Object{Key: o.Key, Size: o.Size, Modified: o.LastModified})
		}
		if !page.IsTruncated {
			return out, nil
		}
		if page.NextContinuationToken == "" || page.NextContinuationToken == token {
			return nil, errors.New("storage: list: incomplete listing")
		}
		token = page.NextContinuationToken
	}
}

// errListPageTooLarge is final: retrying the same page would read the same flood again.
var errListPageTooLarge = errors.New("storage: list: page too large")
