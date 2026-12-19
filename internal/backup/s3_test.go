package backup

import (
	"context"
	"path/filepath"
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
