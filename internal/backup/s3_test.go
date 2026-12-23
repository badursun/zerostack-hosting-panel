package backup

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
)

func TestProbeNeedsNoTemporaryFile(t *testing.T) {
	fake := s3fake.New(t, time.Now)
	store := &S3{Endpoint: fake.URL, Region: "auto", Bucket: s3fake.Bucket, AccessKey: "a", SecretKey: "s"}
	// The control container runs with a read-only root file system.
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	if err := store.Probe(context.Background(), "zs/test"); err != nil {
		t.Fatalf("probe without a writable temp directory: %v", err)
	}
	if objs, err := store.List(context.Background(), "zs/test"); err != nil || len(objs) != 0 {
		t.Fatalf("probe left objects: %v %v", objs, err)
	}
}

// A storage endpoint that answers a listing with an endless page, an endless chain of pages, a
// stalled page or more keys than asked for is stopped with an error instead of filling memory
// or holding the backup forever.
func TestListIsBounded(t *testing.T) {
	oldBytes, oldMax, oldTimeout := listPageBytes, listMaxObjects, listPageTimeout
	t.Cleanup(func() { listPageBytes, listMaxObjects, listPageTimeout = oldBytes, oldMax, oldTimeout })
	listPageBytes, listMaxObjects, listPageTimeout = 64<<10, 2500, 300*time.Millisecond

	cases := map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"endless page": {func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `<ListBucketResult><Contents><Key>`)
			chunk := strings.Repeat("k", 32<<10)
			for i := 0; i < 64; i++ { // 2 MB, beyond the test limit
				if _, err := io.WriteString(w, chunk); err != nil {
					return
				}
			}
		}, "page too large"},
		"endless chain of pages": {func(w http.ResponseWriter, r *http.Request) {
			var b strings.Builder
			fmt.Fprint(&b, `<ListBucketResult><IsTruncated>true</IsTruncated>`)
			for i := 0; i < 1000; i++ {
				fmt.Fprintf(&b, `<Contents><Key>k%d</Key><Size>1</Size></Contents>`, i)
			}
			fmt.Fprintf(&b, `<NextContinuationToken>t%d</NextContinuationToken></ListBucketResult>`, time.Now().UnixNano())
			io.WriteString(w, b.String())
		}, "too many objects"},
		"more keys than asked for": {func(w http.ResponseWriter, r *http.Request) {
			var b strings.Builder
			b.WriteString(`<ListBucketResult>`)
			for i := 0; i < 1001; i++ {
				fmt.Fprintf(&b, `<Contents><Key>k%d</Key></Contents>`, i)
			}
			b.WriteString(`</ListBucketResult>`)
			io.WriteString(w, b.String())
		}, "longer than asked"},
		"stalled page": {func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		}, "deadline exceeded"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(c.handler)
			defer srv.Close()
			store := &S3{Endpoint: srv.URL, Region: "auto", Bucket: "b", AccessKey: "a", SecretKey: "s"}
			start := time.Now()
			_, err := store.List(context.Background(), "p/")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if time.Since(start) > 5*time.Second {
				t.Fatalf("took %v", time.Since(start))
			}
		})
	}
}
