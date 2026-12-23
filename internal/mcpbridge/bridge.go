// Package mcpbridge connects an MCP client that only speaks stdio to the panel's MCP endpoint
// (streamable HTTP). It forwards every JSON-RPC message as it is and writes back what the
// server answers; it adds no tools and no rights. The token goes only into the Authorization
// header of requests to the configured endpoint, never to another host or into a log.
package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// MaxMessage is the largest JSON-RPC message the bridge forwards in either direction.
const MaxMessage = 32 << 20

// maxInFlight bounds the requests waiting for an answer at the same time.
const maxInFlight = 16

// Bridge relays one stdio MCP session to one HTTP endpoint.
type Bridge struct {
	URL       string // the panel's MCP endpoint, for example https://panel.example.com/mcp
	Token     string
	Client    *http.Client
	UserAgent string
	Log       io.Writer // notes for the operator (stderr); never the token

	mu              sync.Mutex
	sessionID       string
	protocolVersion string
	out             sync.Mutex // one message at a time on stdout
	fatal           error
}

// ErrUnauthorized means the endpoint refused the token; the bridge stops.
var ErrUnauthorized = errors.New("the panel refused the token (401): it is wrong, expired or revoked")

// CheckURL accepts https, and plain http only for this machine (a local panel or a tunnel).
func CheckURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("the MCP address must be a full URL such as https://panel.example.com/mcp")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("the MCP address must not carry a user, a query or a fragment")
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return nil, fmt.Errorf("the MCP address must use https (plain http only for localhost)")
	}
	return u, nil
}

func loopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NewClient returns an HTTP client that never follows a redirect, so the token cannot be
// carried to another address.
func NewClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 0, // a tool call may take long; the stream itself carries progress
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
		},
	}
}

// message is the part of a JSON-RPC message the bridge looks at.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
}

func (m message) isRequest() bool { return m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null" }

// Run reads newline-delimited JSON-RPC messages from in until it ends, forwards each one and
// writes the answers to out, one per line. Requests run side by side, except initialize,
// which must finish first. At the end the session is closed on the server.
func (b *Bridge) Run(ctx context.Context, in io.Reader, out io.Writer) error {
	if b.Client == nil {
		b.Client = NewClient()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := bufio.NewReaderSize(in, 64<<10)
	var wg sync.WaitGroup
	slots := make(chan struct{}, maxInFlight)
	defer func() {
		wg.Wait()
		b.closeSession()
	}()
	for {
		line, err := readLine(r)
		if len(bytes.TrimSpace(line)) > 0 {
			var m message
			if jerr := json.Unmarshal(line, &m); jerr != nil {
				b.write(out, errorMessage(nil, -32700, "parse error: the bridge reads one JSON-RPC message per line"))
			} else if m.Method == "initialize" {
				b.forward(ctx, line, m, out) // the session starts here; the rest waits for it
			} else {
				select {
				case slots <- struct{}{}:
				case <-ctx.Done():
					return b.stopped(ctx)
				}
				wg.Add(1)
				go func(line []byte, m message) {
					defer wg.Done()
					defer func() { <-slots }()
					b.forward(ctx, line, m, out)
					if b.failed() != nil {
						cancel()
					}
				}(line, m)
			}
		}
		if f := b.failed(); f != nil {
			return f
		}
		if errors.Is(err, io.EOF) {
			wg.Wait()
			return b.failed()
		}
		if err != nil {
			return err
		}
	}
}

func (b *Bridge) stopped(ctx context.Context) error {
	if f := b.failed(); f != nil {
		return f
	}
	return ctx.Err()
}

func (b *Bridge) failed() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.fatal
}

func (b *Bridge) fail(err error) {
	b.mu.Lock()
	if b.fatal == nil {
		b.fatal = err
	}
	b.mu.Unlock()
}

// readLine returns one line without its end, refusing lines longer than MaxMessage.
func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > MaxMessage {
			// Skip the rest of the line so the next message is read whole.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice('\n')
			}
			return []byte(`{"bridge":"too large"}`), err
		}
		buf = append(buf, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
}

// forward sends one message and relays the answer.
func (b *Bridge) forward(ctx context.Context, line []byte, m message, out io.Writer) {
	if bytes.Equal(line, []byte(`{"bridge":"too large"}`)) {
		b.write(out, errorMessage(nil, -32600, fmt.Sprintf("message larger than %d bytes", MaxMessage)))
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.URL, bytes.NewReader(line))
	if err != nil {
		b.answerError(out, m, -32603, err.Error())
		return
	}
	b.headers(req)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := b.Client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			b.answerError(out, m, -32603, "the panel cannot be reached: "+err.Error())
		}
		return
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusAccepted:
		return
	case res.StatusCode == http.StatusUnauthorized:
		b.answerError(out, m, -32001, ErrUnauthorized.Error())
		b.fail(ErrUnauthorized)
		return
	case res.StatusCode == http.StatusNotFound && b.session() != "":
		b.answerError(out, m, -32001, "the panel ended this MCP session; restart the client to begin a new one")
		b.fail(errors.New("the MCP session ended on the panel (404)"))
		return
	case res.StatusCode == http.StatusTooManyRequests:
		text := "the panel limits how often MCP is called; try again later"
		if ra := res.Header.Get("Retry-After"); ra != "" {
			text = fmt.Sprintf("the panel limits how often MCP is called; try again in %s seconds", ra)
		}
		b.answerError(out, m, -32002, text)
		return
	case res.StatusCode >= 300 && res.StatusCode < 400:
		b.answerError(out, m, -32603, fmt.Sprintf("the panel answered with a redirect (%d); the bridge does not follow it, so the token stays with this address. Use the final address", res.StatusCode))
		return
	case res.StatusCode != http.StatusOK:
		// The server may still answer with a JSON-RPC error body; pass it on when it is one.
		if body, ok := jsonRPCBody(res); ok {
			b.write(out, body)
			return
		}
		b.answerError(out, m, -32603, fmt.Sprintf("the panel answered %s", res.Status))
		return
	}
	if m.Method == "initialize" {
		b.mu.Lock()
		if id := res.Header.Get("Mcp-Session-Id"); id != "" {
			b.sessionID = id
		}
		b.mu.Unlock()
	}
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	switch ct {
	case "text/event-stream":
		b.relayEvents(res.Body, m, out)
	case "application/json":
		body, err := io.ReadAll(io.LimitReader(res.Body, MaxMessage+1))
		if err != nil || len(body) > MaxMessage {
			b.answerError(out, m, -32603, "the answer of the panel was cut off or too large")
			return
		}
		b.deliver(body, m, out)
	default:
		b.answerError(out, m, -32603, fmt.Sprintf("the panel answered with %q, not JSON or an event stream", ct))
	}
}

// relayEvents writes the data of every server-sent event as one message.
func (b *Bridge) relayEvents(body io.Reader, m message, out io.Writer) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), MaxMessage)
	var data [][]byte
	flush := func() {
		if len(data) > 0 {
			b.deliver(bytes.Join(data, []byte("\n")), m, out)
			data = data[:0]
		}
	}
	for sc.Scan() {
		line := sc.Bytes()
		switch {
		case len(line) == 0:
			flush()
		case bytes.HasPrefix(line, []byte("data:")):
			data = append(data, bytes.Clone(bytes.TrimPrefix(bytes.TrimPrefix(line, []byte("data:")), []byte(" "))))
		}
		// id:, event:, retry: and comments carry nothing for a stdio client.
	}
	flush()
	if err := sc.Err(); err != nil && m.isRequest() {
		b.answerError(out, m, -32603, "the event stream of the panel broke off: "+err.Error())
	}
}

// deliver writes one answer (or a batch) on a single line and notes the negotiated protocol
// version from the answer to initialize.
func (b *Bridge) deliver(body []byte, m message, out io.Writer) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		b.answerError(out, m, -32603, "the panel sent something that is not JSON")
		return
	}
	if m.Method == "initialize" {
		var res struct {
			ID     json.RawMessage `json:"id"`
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(compact.Bytes(), &res) == nil && bytes.Equal(res.ID, m.ID) && res.Result.ProtocolVersion != "" {
			b.mu.Lock()
			b.protocolVersion = res.Result.ProtocolVersion
			b.mu.Unlock()
		}
	}
	b.write(out, compact.Bytes())
}

func jsonRPCBody(res *http.Response) ([]byte, bool) {
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if ct != "application/json" {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, false
	}
	var probe struct {
		JSONRPC string          `json:"jsonrpc"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &probe) != nil || probe.JSONRPC != "2.0" || len(probe.Error) == 0 {
		return nil, false
	}
	var compact bytes.Buffer
	if json.Compact(&compact, body) != nil {
		return nil, false
	}
	return compact.Bytes(), true
}

func (b *Bridge) session() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessionID
}

func (b *Bridge) headers(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+b.Token)
	if b.UserAgent != "" {
		req.Header.Set("User-Agent", b.UserAgent)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", b.sessionID)
	}
	if b.protocolVersion != "" {
		req.Header.Set("MCP-Protocol-Version", b.protocolVersion)
	}
}

// closeSession tells the server the session is over; a server without sessions ignores it.
func (b *Bridge) closeSession() {
	if b.session() == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, b.URL, nil)
	if err != nil {
		return
	}
	b.headers(req)
	if res, err := b.Client.Do(req); err == nil {
		res.Body.Close()
	}
}

func (b *Bridge) answerError(out io.Writer, m message, code int, text string) {
	if b.Log != nil {
		fmt.Fprintf(b.Log, "zerostack mcp: %s\n", text)
	}
	if m.isRequest() {
		b.write(out, errorMessage(m.ID, code, text))
	}
}

func errorMessage(id json.RawMessage, code int, text string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	msg, _ := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{JSONRPC: "2.0", ID: id, Error: struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{code, text}})
	return msg
}

func (b *Bridge) write(out io.Writer, msg []byte) {
	b.out.Lock()
	defer b.out.Unlock()
	out.Write(append(msg, '\n'))
}
