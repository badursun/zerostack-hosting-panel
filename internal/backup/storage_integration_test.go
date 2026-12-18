//go:build integration

package backup

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// TestRealStorage runs a backup, retention and a restore against a real S3 service. It needs
// an empty folder of a test bucket and cleans up after itself:
//
//	ZEROSTACK_TEST_S3_ENDPOINT, _REGION, _BUCKET, _ACCESS_KEY, _SECRET_KEY
func TestRealStorage(t *testing.T) {
	env := func(name string) string { return os.Getenv("ZEROSTACK_TEST_S3_" + name) }
	if env("ENDPOINT") == "" {
		t.Skip("ZEROSTACK_TEST_S3_ENDPOINT is not set")
	}
	store := &S3{Endpoint: env("ENDPOINT"), Region: env("REGION"), Bucket: env("BUCKET"), AccessKey: env("ACCESS_KEY"), SecretKey: env("SECRET_KEY")}
	if objs, err := store.List(ctx, "zs/"); err != nil || len(objs) != 0 {
		t.Fatalf("the folder zs/ must be empty: %d objects, %v", len(objs), err)
	}
	t.Cleanup(func() {
		for _, prefix := range []string{"zs/", "enc/"} {
			objs, _ := store.List(ctx, prefix)
			for _, o := range objs {
				store.Delete(ctx, o.Key)
			}
		}
	})

	// Keys that need encoding, paging and missing objects.
	file := filepath.Join(t.TempDir(), "x")
	os.WriteFile(file, nil, 0o600)
	odd := "enc/a b+c~ü/ç=1&2.txt"
	if err := store.PutFile(ctx, odd, file, emptySHA); err != nil {
		t.Fatal(err)
	}
	if l, err := store.List(ctx, "enc/"); err != nil || len(l) != 1 || l[0].Key != odd {
		t.Fatalf("list: %+v %v", l, err)
	}
	if err := store.Delete(ctx, odd); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Size(ctx, odd); !errors.Is(err, ErrNoObject) {
		t.Fatalf("deleted object: %v", err)
	}
	bad := *store
	bad.SecretKey = "wrong"
	if _, err := bad.List(ctx, ""); err == nil {
		t.Fatal("wrong credentials accepted")
	}

	f := &fx{t: t, dir: t.TempDir(), now: time.Now().UTC()}
	f.setup(store)
	a := f.site("a.example.com", "A1")
	for day := range Keep + 1 {
		f.now = f.now.Add(25 * time.Hour)
		if err := f.m.Run(ctx, "schedule"); err != nil {
			t.Fatalf("day %d: %v", day, err)
		}
	}
	ids, err := f.m.SnapshotIDs(ctx)
	if err != nil || len(ids) != Keep {
		t.Fatalf("restore points: %v %v", ids, err)
	}
	objs, _ := store.List(ctx, "zs/")
	if n := len(objs); n != 2*Keep+1 {
		t.Fatalf("%d objects after retention: %+v", n, objs)
	}
	f.p.DeployContent(ctx, a, f.zip("A2"), "replace", "")
	res, err := f.m.Restore(ctx, ids[0], []string{a}, true)
	if err != nil || res[0].Err != nil || f.html(f.p, a) != "A1" {
		t.Fatalf("restore: %+v %v", res, err)
	}
	if !slices.ContainsFunc(mustReleases(t, f.p, a), func(r publish.Release) bool { return r.Reason == "restore" }) {
		t.Fatal("restore is not in the release list")
	}
}

func mustReleases(t *testing.T, p *publish.Publisher, id string) []publish.Release {
	t.Helper()
	r, err := p.Releases(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
