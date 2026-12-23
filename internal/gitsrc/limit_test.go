package gitsrc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/badursun/zerostack-hosting-panel/internal/archive"
)

type fakeTreeWalker struct {
	entries []object.TreeEntry
	pos     int
	onNext  func()
}

func (w *fakeTreeWalker) Next() (string, object.TreeEntry, error) {
	if w.onNext != nil {
		w.onNext()
	}
	if w.pos >= len(w.entries) {
		return "", object.TreeEntry{}, io.EOF
	}
	entry := w.entries[w.pos]
	w.pos++
	return entry.Name, entry, nil
}

func noSize(t *testing.T) func(object.TreeEntry) (int64, error) {
	return func(object.TreeEntry) (int64, error) {
		t.Fatal("file size requested for a non-file entry")
		return 0, nil
	}
}

func TestValidateTreeCountsDirectoryAndSubmoduleEntries(t *testing.T) {
	limit := archive.DefaultLimits.MaxFiles
	entries := make([]object.TreeEntry, limit)
	for i := range entries {
		entries[i] = object.TreeEntry{Name: "dir", Mode: filemode.Dir}
	}
	if err := validateTreeEntries(context.Background(), &fakeTreeWalker{entries: entries}, 0, noSize(t)); err != nil {
		t.Fatalf("entries at the limit were refused: %v", err)
	}
	over := append(append([]object.TreeEntry{}, entries...), object.TreeEntry{Name: "sub", Mode: filemode.Submodule})
	if err := validateTreeEntries(context.Background(), &fakeTreeWalker{entries: over}, 0, noSize(t)); err != ErrTooLarge {
		t.Fatalf("one entry over the limit: %v", err)
	}
	link := append([]object.TreeEntry{}, entries[:limit-1]...)
	link = append(link, object.TreeEntry{Name: "link", Mode: filemode.Symlink})
	if err := validateTreeEntries(context.Background(), &fakeTreeWalker{entries: link}, 0, noSize(t)); err != ErrSymlink {
		t.Fatalf("symlink entry: %v", err)
	}
}

func TestValidateTreeStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entries := make([]object.TreeEntry, 1000)
	for i := range entries {
		entries[i] = object.TreeEntry{Name: "dir", Mode: filemode.Dir}
	}
	walker := &fakeTreeWalker{entries: entries}
	seen := 0
	walker.onNext = func() {
		seen++
		if seen == 3 {
			cancel()
		}
	}
	err := validateTreeEntries(ctx, walker, 0, noSize(t))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled walk returned %v", err)
	}
	if seen != 3 {
		t.Fatalf("walker called %d times after cancellation, want 3", seen)
	}
}

func TestValidateTreeCountsSubmoduleEntriesAndHonoursContext(t *testing.T) {
	entries := make([]object.TreeEntry, archive.DefaultLimits.MaxFiles+1)
	for i := range entries {
		entries[i] = object.TreeEntry{Name: fmt.Sprintf("%05d", i), Mode: filemode.Submodule, Hash: plumbing.NewHash("1111111111111111111111111111111111111111")}
	}
	tree := &object.Tree{Entries: entries}
	if err := validateTree(context.Background(), tree, 0); err != ErrTooLarge {
		t.Fatalf("submodule entries over the limit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := validateTree(ctx, tree, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled tree walk: %v", err)
	}
}
