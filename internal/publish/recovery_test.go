package publish

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

func (f *fx) indexFile(site string, gen int64) string {
	return filepath.Join(f.dir, "content", filepath.FromSlash(content.IndexPath(site, gen)))
}

// A crash between writing an index and committing it leaves index/<gen>.json behind. The next
// publication of the same generation must replace it instead of failing forever.
func TestOrphanIndexDoesNotBlockPublishing(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	orphan := f.indexFile(s.ID, s.Generation+1)
	if err := os.WriteFile(orphan, []byte(`{"partial":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.ReplaceContent(ctx, s.ID, f.zip(map[string]string{"index.html": "<h1>After crash</h1>"}), "site.zip"); err != nil {
		t.Fatalf("publish after orphan index: %v", err)
	}
	if body := f.get("alpha.example.com", "/").Body.String(); body != "<h1>After crash</h1>" {
		t.Fatalf("served %q", body)
	}
	b, err := os.ReadFile(orphan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := content.ParseIndex(b, s.ID, s.Generation+1); err != nil {
		t.Fatalf("orphan was not replaced by a valid index: %v", err)
	}
}

// A caller with a stale generation must get a conflict and must never touch the live index.
func TestStaleGenerationNeverRemovesLiveIndex(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com") // generation 1
	live := f.indexFile(s.ID, s.Generation)
	before, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	ix, _, err := f.p.CurrentIndex(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	unlock := f.p.lock(s.ID)
	_, err = f.p.commit(ctx, s.ID, s.Generation-1, change{files: ix.Files, reason: "stale"})
	unlock()
	if code(err) != "site.conflict" {
		t.Fatalf("stale commit: %v", err)
	}
	after, err := os.ReadFile(live)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("live index changed or removed: %v", err)
	}
	if body := f.get("alpha.example.com", "/").Body.String(); body != "<h1>Alpha</h1>" {
		t.Fatalf("served %q", body)
	}
}

// A failed manifest rebuild must leave the previous manifest in place.
func TestWriteManifestErrorKeepsPreviousManifest(t *testing.T) {
	f := newFx(t)
	f.create("Alpha", "alpha.example.com")
	path := filepath.Join(f.dir, "content", manifest.FileName)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.p.WriteManifest(ctx, ""); err == nil {
		t.Fatal("cancelled rebuild reported success")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("manifest changed by a failed rebuild")
	}
}
