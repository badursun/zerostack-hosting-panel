// Package s3fake is an in-memory S3 bucket for tests. The real protocol is covered by the MinIO
// integration test of internal/backup.
package s3fake

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Bucket is the bucket's name in paths.
const Bucket = "bkt"

// Server is a fake storage service with one bucket.
type Server struct {
	mu      sync.Mutex
	URL     string
	Objects map[string][]byte
	times   map[string]time.Time
	now     func() time.Time
	Puts    []string // keys in upload order
	// Fail returns the HTTP status to refuse a request with, or 0.
	Fail func(method, key string) int
}

// New starts a server; now dates the objects.
func New(t testing.TB, now func() time.Time) *Server {
	f := &Server{Objects: map[string][]byte{}, times: map[string]time.Time{}, now: now}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/"+Bucket), "/")
	if f.Fail != nil {
		if code := f.Fail(r.Method, key); code != 0 {
			w.WriteHeader(code)
			return
		}
	}
	switch {
	case r.Method == http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != r.Header.Get("X-Amz-Content-Sha256") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.Objects[key], f.times[key] = b, f.now()
		f.Puts = append(f.Puts, key)
	case r.Method == http.MethodDelete:
		delete(f.Objects, key)
		w.WriteHeader(http.StatusNoContent)
	case key == "":
		f.list(w, r.URL.Query())
	default:
		b, ok := f.Objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Write(b)
	}
}

// list answers two keys per page, so paging is always exercised.
func (f *Server) list(w http.ResponseWriter, q url.Values) {
	type item struct {
		Key          string
		Size         int
		LastModified time.Time
	}
	var res struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Contents              []item
		IsTruncated           bool
		NextContinuationToken string
	}
	for _, k := range slices.Sorted(maps.Keys(f.Objects)) {
		if !strings.HasPrefix(k, q.Get("prefix")) || k <= q.Get("continuation-token") {
			continue
		}
		if len(res.Contents) == 2 {
			res.IsTruncated, res.NextContinuationToken = true, res.Contents[1].Key
			break
		}
		res.Contents = append(res.Contents, item{k, len(f.Objects[k]), f.times[k]})
	}
	xml.NewEncoder(w).Encode(res)
}

// Keys returns the stored keys below a prefix.
func (f *Server) Keys(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, k := range slices.Sorted(maps.Keys(f.Objects)) {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out
}
