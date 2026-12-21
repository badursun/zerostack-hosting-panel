package publish

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
)

func TestPublicationVisibleOnlyAfterAllFilesAreSynced(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Old", "old.example.com")
	files := map[string]string{"index.html": "<h1>new</h1>"}
	for i := 0; i < 40; i++ {
		files[string(rune('a'+i%26))+strings.Repeat("x", i/26)+".txt"] = strings.Repeat("data", 100+i)
	}
	total := len(files)
	last := -1
	calls := 0
	var servedAtEnd string
	var oldServed = "<h1>Old</h1>"
	_, err := f.p.ReplaceContentProgress(ctx, s.ID, f.zip(files), "scale.zip", func(done, all int) {
		calls++
		if all != total {
			t.Errorf("total %d, want %d", all, total)
		}
		if done < last {
			t.Errorf("progress went back: %d after %d", done, last)
		}
		last = done
		if done == total {
			if _, err := os.Stat(f.indexFile(s.ID, s.Generation+1)); !os.IsNotExist(err) {
				t.Errorf("new index exists before all workers finished: %v", err)
			}
			f.orig.Reload(true)
			servedAtEnd = f.get("old.example.com", "/").Body.String()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if last != total || calls < total+1 {
		t.Fatalf("progress calls=%d last=%d total=%d", calls, last, total)
	}
	if servedAtEnd != oldServed {
		t.Fatalf("new release visible before ingest finished: %q", servedAtEnd)
	}
	f.orig.Reload(true)
	if rec := f.get("old.example.com", "/"); rec.Code != 200 || rec.Body.String() != "<h1>new</h1>" {
		t.Fatalf("new release not visible after commit: %d %q", rec.Code, rec.Body.String())
	}
}

func TestAbortedIngestKeepsOldReleaseAndCanRetry(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Old", "old.example.com")
	files := map[string]string{"index.html": "<h1>new</h1>"}
	for i := 0; i < 40; i++ {
		files[string(rune('a'+i%26))+strings.Repeat("y", i/26)+".txt"] = strings.Repeat("more", 100+i)
	}
	runCtx, cancel := context.WithCancel(ctx)
	_, err := f.p.ReplaceContentProgress(runCtx, s.ID, f.zip(files), "cancelled.zip", func(done, _ int) {
		if done >= 2 {
			cancel()
		}
	})
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ingest error = %v, want context.Canceled", err)
	}
	f.orig.Reload(true)
	if rec := f.get("old.example.com", "/"); rec.Code != 200 || rec.Body.String() != "<h1>Old</h1>" {
		t.Fatalf("old release changed by aborted ingest: %d %q", rec.Code, rec.Body.String())
	}
	if _, statErr := os.Stat(f.indexFile(s.ID, s.Generation+1)); !os.IsNotExist(statErr) {
		t.Fatalf("aborted ingest left an index: %v", statErr)
	}
	// An aborted publication does not stop the next one.
	if _, err := f.p.ReplaceContent(ctx, s.ID, f.zip(map[string]string{"index.html": "<h1>after</h1>"}), "retry.zip"); err != nil {
		t.Fatalf("retry after abort: %v", err)
	}
	f.orig.Reload(true)
	if rec := f.get("old.example.com", "/"); rec.Code != 200 || rec.Body.String() != "<h1>after</h1>" {
		t.Fatalf("retry not served: %d %q", rec.Code, rec.Body.String())
	}
}

type syncEvent struct {
	kind, target string
}

func TestDurabilitySyncOrderAndCount(t *testing.T) {
	f := newFx(t)
	var mu sync.Mutex
	var events []syncEvent
	record := func(kind, target string) {
		mu.Lock()
		events = append(events, syncEvent{kind, target})
		mu.Unlock()
	}
	fsutil.SyncObserver = record
	defer func() { fsutil.SyncObserver = nil }()
	f.p.store.SyncObserver = record
	files := map[string]string{"index.html": "<h1>sync</h1>"}
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("small-%02d.txt", i)] = fmt.Sprintf("unique small file %d", i)
	}
	for i := 0; i < 6; i++ {
		files[fmt.Sprintf("big-%02d.html", i)] = strings.Repeat(fmt.Sprintf("<p>large unique %d</p>", i), 200)
	}
	total := len(files)
	ctx := context.Background()
	if _, _, err := f.p.Create(ctx, CreateInput{Name: "Sync", Domain: "sync.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(files), Source: "sync.zip"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	ev := append([]syncEvent(nil), events...)
	mu.Unlock()
	var objFiles, derFiles int
	objDir, derDir, indexFile, manifestFile := -1, -1, -1, -1
	firstDerived := -1
	for i, e := range ev {
		switch {
		case e.kind == "file" && strings.Contains(e.target, string(filepath.Separator)+"objects"+string(filepath.Separator)):
			objFiles++
		case e.kind == "file" && strings.Contains(e.target, string(filepath.Separator)+"derived"+string(filepath.Separator)):
			derFiles++
			if firstDerived == -1 {
				firstDerived = i
			}
		case e.kind == "dir" && filepath.Base(e.target) == "objects":
			if objDir != -1 {
				t.Fatalf("objects directory synced more than once")
			}
			objDir = i
		case e.kind == "dir" && filepath.Base(e.target) == "derived":
			if derDir != -1 {
				t.Fatalf("derived directory synced more than once")
			}
			derDir = i
		case e.kind == "file" && filepath.Base(e.target) == "manifest.json":
			manifestFile = i
		case e.kind == "file" && strings.Contains(e.target, string(filepath.Separator)+"index"+string(filepath.Separator)):
			indexFile = i
		}
	}
	if objFiles != total {
		t.Fatalf("object file syncs = %d, want %d (one per unique file)", objFiles, total)
	}
	if derFiles == 0 {
		t.Fatal("no derived file syncs; test files did not exercise precompression")
	}
	if objDir == -1 || derDir == -1 || indexFile == -1 || manifestFile == -1 {
		t.Fatalf("missing sync events: objDir=%d derDir=%d index=%d manifest=%d", objDir, derDir, indexFile, manifestFile)
	}
	// Every object file fsync before the single objects directory fsync; derived work and its
	// directory sync happen after the objects are durable, and both directory syncs finish
	// before the index and manifest are written.
	for i, e := range ev {
		if e.kind == "file" && strings.Contains(e.target, string(filepath.Separator)+"objects"+string(filepath.Separator)) && i > objDir {
			t.Fatalf("object file sync at %d after objects dir sync at %d", i, objDir)
		}
		if e.kind == "file" && strings.Contains(e.target, string(filepath.Separator)+"derived"+string(filepath.Separator)) && i > derDir {
			t.Fatalf("derived file sync at %d after derived dir sync at %d", i, derDir)
		}
	}
	if firstDerived != -1 && firstDerived < objDir {
		t.Fatalf("derived work started at %d before objects dir sync at %d", firstDerived, objDir)
	}
	if !(objDir < manifestFile && derDir < manifestFile && objDir < indexFile && derDir < indexFile) {
		t.Fatalf("dir syncs not before index/manifest: objects=%d derived=%d index=%d manifest=%d", objDir, derDir, indexFile, manifestFile)
	}
	if indexFile > manifestFile {
		t.Fatalf("manifest written before index: index=%d manifest=%d", indexFile, manifestFile)
	}
}

func TestObjectFileSyncFailurePreventsPublication(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Old", "old.example.com")
	manifestPath := filepath.Join(f.dir, "content", "manifest.json")
	before, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"index.html": "<h1>new</h1>"}
	for i := 0; i < 10; i++ {
		files[fmt.Sprintf("file-%02d.txt", i)] = fmt.Sprintf("unique content %d", i)
	}
	var calls atomic.Int32
	f.p.store.FileSync = func(file *os.File) error {
		if calls.Add(1) == 5 {
			return syscall.EIO
		}
		return file.Sync()
	}
	_, err = f.p.ReplaceContentProgress(ctx, s.ID, f.zip(files), "syncfail.zip", nil)
	f.p.store.FileSync = nil
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("replace error = %v, want sync failure", err)
	}
	if _, statErr := os.Stat(f.indexFile(s.ID, s.Generation+1)); !os.IsNotExist(statErr) {
		t.Fatalf("new index exists after sync failure: %v", statErr)
	}
	after, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("manifest changed after sync failure")
	}
	f.orig.Reload(true)
	if rec := f.get("old.example.com", "/"); rec.Code != 200 || rec.Body.String() != "<h1>Old</h1>" {
		t.Fatalf("old release changed by failed ingest: %d %q", rec.Code, rec.Body.String())
	}
}

func TestCancelledCreateLeavesNothingAndCanRetry(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	files := map[string]string{"index.html": "<h1>cancel</h1>"}
	for i := range 40 {
		files[fmt.Sprintf("p-%02d.txt", i)] = fmt.Sprintf("body %d", i)
	}
	runCtx, cancel := context.WithCancel(ctx)
	_, _, err := f.p.Create(runCtx, CreateInput{Name: "Cancel", Domain: "cancel.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(files), OnProgress: func(done, _ int) {
			if done >= 2 {
				cancel()
			}
		}})
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled create error = %v, want context.Canceled", err)
	}
	list, err := f.p.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("cancelled create left sites: %v (%v)", list, err)
	}
	entries, err := os.ReadDir(filepath.Join(f.dir, "content", "sites"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err == nil && len(entries) != 0 {
		t.Fatalf("cancelled create left content: %v", entries)
	}
	if _, _, err := f.p.Create(ctx, CreateInput{Name: "Cancel", Domain: "cancel.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(map[string]string{"index.html": "<h1>retry</h1>"})}); err != nil {
		t.Fatalf("retry after cancelled create: %v", err)
	}
	if rec := f.get("cancel.example.com", "/"); rec.Code != 200 || rec.Body.String() != "<h1>retry</h1>" {
		t.Fatalf("retry not served: %d %q", rec.Code, rec.Body.String())
	}
}
