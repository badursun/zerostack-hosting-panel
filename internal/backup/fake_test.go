package backup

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

// fakeS3 is an in-memory bucket. The real protocol is covered by the MinIO integration test.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	times   map[string]time.Time
	now     func() time.Time
	puts    []string
	fail    func(method, key string) int // HTTP status to answer with, or 0
}

func newFake(t *testing.T, now func() time.Time) (*fakeS3, *S3) {
	f := &fakeS3{objects: map[string][]byte{}, times: map[string]time.Time{}, now: now}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, &S3{Endpoint: srv.URL, Region: "auto", Bucket: "bkt", AccessKey: "a", SecretKey: "s"}
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/bkt"), "/")
	if f.fail != nil {
		if code := f.fail(r.Method, key); code != 0 {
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
		f.objects[key], f.times[key] = b, f.now()
		f.puts = append(f.puts, key)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	case key == "":
		f.list(w, r.URL.Query())
	default:
		b, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Write(b)
	}
}

// list answers two keys per page, so paging is always exercised.
func (f *fakeS3) list(w http.ResponseWriter, q url.Values) {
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
	for _, k := range slices.Sorted(maps.Keys(f.objects)) {
		if !strings.HasPrefix(k, q.Get("prefix")) || k <= q.Get("continuation-token") {
			continue
		}
		if len(res.Contents) == 2 {
			res.IsTruncated, res.NextContinuationToken = true, res.Contents[1].Key
			break
		}
		res.Contents = append(res.Contents, item{k, len(f.objects[k]), f.times[k]})
	}
	xml.NewEncoder(w).Encode(res)
}

// keys returns the stored keys below a prefix.
func (f *fakeS3) keys(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, k := range slices.Sorted(maps.Keys(f.objects)) {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out
}
