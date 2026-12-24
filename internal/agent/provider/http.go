package provider

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
)

// Limits of the transport.
const (
	maxRetries     = 2
	maxRetryWait   = 30 * time.Second
	maxErrorBody   = 64 << 10
	maxJSONBody    = 8 << 20 // a models list or a usage answer
	maxSSELine     = 4 << 20 // one stream event
	headerTimeout  = 60 * time.Second
	defaultTimeout = 30 * time.Second // non-streaming calls
)

// UserAgent names ZeroStack to the vendors (OpenCode Go asks for a client's own name).
func UserAgent() string { return "ZeroStack/" + buildinfo.Version }

// HTTPClient returns the client the adapters use when none is given: redirects are refused, the
// vendor has a minute to send the response headers, and a stream may then last as long as its
// context allows.
func HTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = headerTimeout
	return &http.Client{
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// transport is what the three adapters share: base URL, auth headers and the retry rule.
type transport struct {
	base    string
	headers map[string]string // auth and version headers; values are never logged
	secret  string            // the key, removed from any error text
	http    *http.Client
	sleep   func(context.Context, time.Duration) error
}

func newTransport(base string, headers map[string]string, secret string, hc *http.Client) *transport {
	if hc == nil {
		hc = HTTPClient()
	}
	return &transport{base: strings.TrimRight(base, "/"), headers: headers, secret: secret, http: hc, sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// classifier turns a vendor's error response into an Error.
type classifier func(status int, header http.Header, body []byte) *Error

// do sends one request and returns a 2xx response, retrying 429, 5xx and 529 answers up to
// maxRetries times as the vendor's retry headers say. Nothing has been read from a response that
// is retried, so a stream is never replayed after it started.
func (t *transport) do(ctx context.Context, method, path string, body []byte, extra map[string]string, classify classifier) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, t.base+path, bytes.NewReader(body))
		if err != nil {
			return nil, &Error{Code: CodeFailed, Detail: err.Error()}
		}
		req.Header.Set("User-Agent", UserAgent())
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range t.headers {
			req.Header.Set(k, v)
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		res, err := t.http.Do(req)
		if err != nil {
			return nil, t.networkError(ctx, err)
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			return res, nil
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
		_ = res.Body.Close()
		e := classify(res.StatusCode, res.Header, raw)
		e.Status = res.StatusCode
		e.Detail = t.clean(e.Detail)
		if e.Retry == 0 {
			e.Retry = retryAfter(res.Header)
		}
		// A refused key or an empty account does not get better by asking again.
		if attempt >= maxRetries || !retryable(res) || e.Retry > maxRetryWait || e.Code == CodeKeyRefused || e.Code == CodeNoCredit {
			return nil, e
		}
		wait := e.Retry
		if wait == 0 {
			wait = time.Duration(attempt+1) * time.Second
		}
		if err := t.sleep(ctx, wait); err != nil {
			return nil, &Error{Code: CodeCanceled, Detail: err.Error()}
		}
	}
}

func retryable(res *http.Response) bool {
	if res.Header.Get("x-should-retry") == "false" {
		return false
	}
	if res.Header.Get("x-should-retry") == "true" {
		return true
	}
	switch res.StatusCode {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout, 529:
		return true
	}
	return false
}

// retryAfter reads retry-after-ms (OpenAI) or Retry-After in seconds; 0 when absent.
func retryAfter(h http.Header) time.Duration {
	if ms, err := strconv.ParseFloat(h.Get("retry-after-ms"), 64); err == nil && ms > 0 {
		return time.Duration(ms * float64(time.Millisecond))
	}
	if s, err := strconv.ParseFloat(h.Get("Retry-After"), 64); err == nil && s > 0 {
		return time.Duration(s * float64(time.Second))
	}
	return 0
}

func (t *transport) networkError(ctx context.Context, err error) *Error {
	if ctx.Err() != nil {
		return &Error{Code: CodeCanceled, Detail: ctx.Err().Error()}
	}
	return &Error{Code: CodeNetwork, Detail: t.clean(err.Error())}
}

// clean removes the key from text that goes to the log.
func (t *transport) clean(s string) string {
	if t.secret != "" {
		s = strings.ReplaceAll(s, t.secret, "[key]")
	}
	if len(s) > 2000 {
		s = s[:2000]
	}
	return s
}

// getJSON reads a small JSON answer (models list, usage).
func (t *transport) getJSON(ctx context.Context, path string, classify classifier) ([]byte, http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()
	res, err := t.do(ctx, http.MethodGet, path, nil, nil, classify)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxJSONBody+1))
	if err != nil {
		return nil, nil, t.networkError(ctx, err)
	}
	if len(body) > maxJSONBody {
		return nil, nil, &Error{Code: CodeFailed, Status: res.StatusCode, Detail: "answer too large"}
	}
	return body, res.Header, nil
}

// sseEvent is one server-sent event.
type sseEvent struct {
	Event string
	Data  []byte
}

// readSSE calls fn for each event of the stream until it ends, fn returns false or the stream
// breaks. Comment lines and empty data are skipped.
func readSSE(r io.Reader, fn func(sseEvent) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxSSELine)
	var ev sseEvent
	var data bytes.Buffer
	flush := func() bool {
		if data.Len() == 0 {
			ev = sseEvent{}
			return true
		}
		ev.Data = bytes.Clone(data.Bytes())
		data.Reset()
		ok := fn(ev)
		ev = sseEvent{}
		return ok
	}
	for sc.Scan() {
		line := sc.Bytes()
		switch {
		case len(line) == 0:
			if !flush() {
				return nil
			}
		case line[0] == ':':
		case bytes.HasPrefix(line, []byte("event:")):
			ev.Event = strings.TrimSpace(string(line[len("event:"):]))
		case bytes.HasPrefix(line, []byte("data:")):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.Write(bytes.TrimPrefix(line[len("data:"):], []byte(" ")))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	flush()
	return nil
}
