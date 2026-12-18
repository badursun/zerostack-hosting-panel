//go:build integration

package backup

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

const minioImage = "minio/minio:RELEASE.2025-09-07T16-13-09Z"

// TestMinIO runs a backup, retention and a restore against a real S3 implementation.
func TestMinIO(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	name := fmt.Sprintf("zerostack-itest-minio-%d", port)
	// The bucket is a directory of the server's data path.
	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "-p", fmt.Sprintf("127.0.0.1:%d:9000", port),
		"-e", "MINIO_ROOT_USER=itest-user", "-e", "MINIO_ROOT_PASSWORD=itest-password", "--entrypoint", "sh", minioImage,
		"-c", "mkdir -p /data/backups && exec minio server /data").CombinedOutput()
	if err != nil {
		t.Fatalf("docker: %v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "stop", "-t", "1", name).Run() })
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		if res, err := http.Get(endpoint + "/minio/health/ready"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Since(start) > time.Minute {
			t.Fatal("minio did not start")
		}
	}
	store := &S3{Endpoint: endpoint, Region: "us-east-1", Bucket: "backups", AccessKey: "itest-user", SecretKey: "itest-password"}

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
