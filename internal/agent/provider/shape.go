package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ShapeRecorder wraps a transport so that every vendor exchange leaves a file describing its
// shape: status, header names, and the field names and types of the JSON or event-stream bodies.
// No value is written: no header value (so no key), no string, number or content. It exists for
// development only, to check the adapters against a real vendor without the key passing through
// anyone but the owner (ADR-0028). Recording stops at maxShapeBody bytes per body.
func ShapeRecorder(dir, kind string, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = HTTPClient().Transport
	}
	return &shapeRecorder{dir: dir, kind: kind, base: base}
}

const maxShapeBody = 2 << 20

type shapeRecorder struct {
	dir, kind string
	base      http.RoundTripper
	mu        sync.Mutex
	n         int
}

type shapeRecord struct {
	At              time.Time `json:"at"`
	Kind            string    `json:"kind"`
	Method          string    `json:"method"`
	Path            string    `json:"path"`
	RequestHeaders  []string  `json:"request_headers"`
	RequestBody     any       `json:"request_body,omitempty"`
	Status          int       `json:"status"`
	ResponseHeaders []string  `json:"response_headers"`
	ContentType     string    `json:"content_type,omitempty"`
	Body            any       `json:"body,omitempty"`
	Events          []any     `json:"events,omitempty"`
	Truncated       bool      `json:"truncated,omitempty"`
	Error           string    `json:"error,omitempty"`
}

func headerNames(h http.Header) []string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, strings.ToLower(k))
	}
	sort.Strings(names)
	return names
}

func (s *shapeRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := &shapeRecord{At: time.Now().UTC(), Kind: s.kind, Method: req.Method, Path: req.URL.Path,
		RequestHeaders: headerNames(req.Header)}
	if req.Body != nil && req.GetBody != nil {
		if b, err := req.GetBody(); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(b, maxShapeBody))
			_ = b.Close()
			rec.RequestBody = jsonShape(raw)
		}
	}
	res, err := s.base.RoundTrip(req)
	if err != nil {
		rec.Error = "transport error"
		s.write(rec)
		return nil, err
	}
	rec.Status = res.StatusCode
	rec.ResponseHeaders = headerNames(res.Header)
	rec.ContentType = res.Header.Get("Content-Type")
	res.Body = &shapeBody{ReadCloser: res.Body, done: func(b []byte, truncated bool) {
		rec.Truncated = truncated
		if strings.Contains(rec.ContentType, "event-stream") {
			rec.Events = sseShapes(b)
		} else {
			rec.Body = jsonShape(b)
		}
		s.write(rec)
	}}
	return res, nil
}

func (s *shapeRecorder) write(rec *shapeRecord) {
	s.mu.Lock()
	s.n++
	n := s.n
	s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return
	}
	name := fmt.Sprintf("%s-%s-%03d%s.json", s.kind, rec.At.Format("20060102T150405"), n,
		strings.NewReplacer("/", "_", ".", "_").Replace(rec.Path))
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(s.dir, name), data, 0o600)
}

// shapeBody keeps a copy of what the adapter reads, up to maxShapeBody, and describes it once
// the body is closed.
type shapeBody struct {
	io.ReadCloser
	buf       bytes.Buffer
	truncated bool
	once      sync.Once
	done      func([]byte, bool)
}

func (b *shapeBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		if room := maxShapeBody - b.buf.Len(); room > 0 {
			b.buf.Write(p[:min(n, room)])
		}
		if b.buf.Len()+n > maxShapeBody {
			b.truncated = true
		}
	}
	return n, err
}

func (b *shapeBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.done(b.buf.Bytes(), b.truncated) })
	return err
}

// jsonShape describes a JSON document without its values; anything else is "not json".
func jsonShape(raw []byte) any {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "not json"
	}
	return shapeOf(v)
}

func shapeOf(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = shapeOf(x)
		}
		// A vendor's error code and type are constants of its API, not content: kept, so a
		// failed exchange says why (model_not_found, invalid_request_error, ...).
		if e, ok := t["error"].(map[string]any); ok {
			kept := out["error"].(map[string]any)
			for _, k := range []string{"code", "type"} {
				if s, ok := e[k].(string); ok && vendorConstant(s) {
					kept[k] = "string: " + s
				}
			}
		}
		return out
	case []any:
		if len(t) == 0 {
			return []any{}
		}
		// Items of one array can differ (output items, content blocks): one shape per distinct
		// item kind, by its "type" field where it has one.
		var items []any
		seen := map[string]bool{}
		for _, x := range t {
			key := "item"
			if m, ok := x.(map[string]any); ok {
				if ty, ok := m["type"].(string); ok {
					key = "type:" + ty
				}
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			items = append(items, shapeOf(x))
			if len(items) == 20 {
				break
			}
		}
		return items
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "bool"
	case nil:
		return "null"
	}
	return "unknown"
}

// sseShapes describes each distinct event (by event name and data "type") once, with a count.
func sseShapes(raw []byte) []any {
	type entry struct {
		Event string `json:"event,omitempty"`
		Type  string `json:"type,omitempty"`
		Count int    `json:"count"`
		Data  any    `json:"data"`
	}
	var out []*entry
	index := map[string]*entry{}
	_ = readSSE(bytes.NewReader(raw), func(ev sseEvent) bool {
		var probe struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(ev.Data, &probe)
		key := ev.Event + "|" + probe.Type
		if string(ev.Data) == "[DONE]" {
			key = ev.Event + "|[DONE]"
		}
		e, ok := index[key]
		if !ok {
			e = &entry{Event: ev.Event, Type: probe.Type}
			if string(ev.Data) == "[DONE]" {
				e.Data = "[DONE]"
			} else {
				e.Data = jsonShape(ev.Data)
			}
			index[key] = e
			out = append(out, e)
		}
		e.Count++
		return true
	})
	res := make([]any, len(out))
	for i, e := range out {
		res[i] = e
	}
	return res
}

// vendorConstant accepts a short identifier such as "model_not_found", never free text.
func vendorConstant(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-') {
			return false
		}
	}
	return true
}
