package main

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
)

// downloader fetches captured response bodies again through the policy-checked HTTP client
// and streams them straight to temporary files. The whole body is never held in memory; the
// per-file and total limits are checked while reading, and the total counts every byte read
// from the network (including a file that then fails its own limit).
type downloader struct {
	policy    *requestPolicy
	client    *http.Client
	dir       string
	maxFile   int64
	maxTotal  int64
	userAgent string

	mu    sync.Mutex
	total int64
}

func newDownloader(opts Options, policy *requestPolicy, dir string) *downloader {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultOptions().Timeout
	}
	maxTotal := opts.MaxTotalSize
	if maxTotal <= 0 {
		maxTotal = defaultOptions().MaxTotalSize
	}
	maxFile := opts.MaxFileSize
	if maxFile <= 0 {
		maxFile = defaultOptions().MaxFileSize
	}
	return &downloader{
		policy:    policy,
		client:    newPolicyClient(policy, timeout),
		dir:       dir,
		maxFile:   maxFile,
		maxTotal:  maxTotal,
		userAgent: opts.UserAgent,
	}
}

func (d *downloader) fileTooLargeErr() error {
	return fmt.Errorf("file is larger than -max-file-size (%d bytes)", d.maxFile)
}

func (d *downloader) totalTooLargeErr() error {
	return fmt.Errorf("export is larger than -max-total-size (%d bytes)", d.maxTotal)
}

func (d *downloader) budgetExhausted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.total >= d.maxTotal
}

// addDownloaded accounts for bytes read from the network and reports whether the total
// limit is still respected.
func (d *downloader) addDownloaded(n int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.total += n
	return d.total <= d.maxTotal
}

func (d *downloader) download(ctx context.Context, u *url.URL, method string, headers map[string]string, postData []byte) (string, int64, string, error) {
	if d.budgetExhausted() {
		return "", 0, "", d.totalTooLargeErr()
	}
	if err := d.policy.checkURL(ctx, u); err != nil {
		return "", 0, "", err
	}
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if len(postData) > 0 || (method != http.MethodGet && method != http.MethodHead) {
		body = bytes.NewReader(postData)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return "", 0, "", err
	}
	for k, v := range headers {
		lk := strings.ToLower(k)
		switch lk {
		case "host", "content-length", "accept-encoding", "connection", "proxy-connection",
			"keep-alive", "transfer-encoding", "te", "trailer", "upgrade", "user-agent",
			"if-none-match", "if-modified-since", "if-range", "range":
			continue
		}
		req.Header.Set(k, v)
	}
	if d.userAgent != "" {
		req.Header.Set("User-Agent", d.userAgent)
	}
	res, err := d.client.Do(req)
	if err != nil {
		return "", 0, "", err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 || res.StatusCode == 204 || res.StatusCode == 205 {
		return "", 0, "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if res.ContentLength > d.maxFile {
		return "", 0, "", d.fileTooLargeErr()
	}
	if res.ContentLength > 0 {
		d.mu.Lock()
		over := d.total+res.ContentLength > d.maxTotal
		d.mu.Unlock()
		if over {
			return "", 0, "", d.totalTooLargeErr()
		}
	}
	f, err := os.CreateTemp(d.dir, "body-*")
	if err != nil {
		return "", 0, "", err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}
	var rd io.Reader = res.Body
	if ce := strings.ToLower(res.Header.Get("Content-Encoding")); strings.Contains(ce, "deflate") && !strings.Contains(ce, "gzip") {
		fr := flate.NewReader(res.Body)
		defer fr.Close()
		rd = fr
	}
	h := sha256.New()
	buf := make([]byte, 32<<10)
	var size int64
	for {
		n, rerr := rd.Read(buf)
		if n > 0 {
			chunk := int64(n)
			if !d.addDownloaded(chunk) {
				cleanup()
				return "", 0, "", d.totalTooLargeErr()
			}
			if size+chunk > d.maxFile {
				cleanup()
				return "", 0, "", d.fileTooLargeErr()
			}
			if _, err := f.Write(buf[:n]); err != nil {
				cleanup()
				return "", 0, "", err
			}
			_, _ = h.Write(buf[:n])
			size += chunk
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			return "", 0, "", rerr
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", 0, "", err
	}
	return f.Name(), size, hex.EncodeToString(h.Sum(nil)), nil
}
