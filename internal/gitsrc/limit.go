package gitsrc

import (
	"context"
	"io"
	"net/http"
	"path"
	"sync"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

const (
	// maxTreeEntries bounds every entry in one repository (files, folders and submodules).
	// A repository often holds folders beside the selected Subdir, so the whole-tree cap is
	// higher than the 20,000 files a published site may contain; the archive still enforces
	// that file limit on the packed site.
	maxTreeEntries = 100_000
	// maxFolderEntries bounds the direct entries of one folder (matching the archive's
	// 20,000-file limit). go-git's checkout cost grows with the square of a folder's entries,
	// so a single folder cannot use the whole-repository cap.
	maxFolderEntries = 20_000
)

// cloneBudget limits the total bytes read from HTTP responses during one clone.
type cloneBudget struct {
	mu        sync.Mutex
	remaining int64
}

func (b *cloneBudget) take(n int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n > b.remaining {
		b.remaining = 0
		return false
	}
	b.remaining -= n
	return true
}

type cloneBudgetKey struct{}

type limitedHTTPTransport struct {
	base http.RoundTripper
}

func (t *limitedHTTPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	budget, _ := req.Context().Value(cloneBudgetKey{}).(*cloneBudget)
	if budget == nil || res.Body == nil {
		return res, nil
	}
	res.Body = &budgetBody{ReadCloser: res.Body, budget: budget}
	return res, nil
}

type budgetBody struct {
	io.ReadCloser
	budget *cloneBudget
}

func (b *budgetBody) Read(p []byte) (int, error) {
	if b.budget.remaining <= 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > b.budget.remaining {
		p = p[:b.budget.remaining+1]
	}
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !b.budget.take(int64(n)) {
		return 0, ErrTooLarge
	}
	return n, err
}

type treeEntryWalker interface {
	Next() (string, object.TreeEntry, error)
}

// validateTree refuses a commit with more entries than maxTreeEntries in the repository or
// maxFolderEntries in one folder, one whose total file size exceeds maxBytes, or one that
// contains symbolic links, before anything is written to the working tree. Directories and
// submodules count too: a tree of empty folders can name an enormous number of entries
// without a single file.
func validateTree(ctx context.Context, tree *object.Tree, maxBytes int64) error {
	walker := object.NewTreeWalker(tree, true, nil)
	defer walker.Close()
	return validateTreeEntries(ctx, walker, maxBytes, func(entry object.TreeEntry) (int64, error) {
		f, err := tree.TreeEntryFile(&entry)
		if err != nil {
			return 0, err
		}
		return f.Size, nil
	})
}

func validateTreeEntries(ctx context.Context, walker treeEntryWalker, maxBytes int64, fileSize func(object.TreeEntry) (int64, error)) error {
	entries := 0
	folders := map[string]int{}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, entry, err := walker.Next()
		if err == io.EOF {
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		}
		if err != nil {
			return ErrClone
		}
		if entry.Mode == filemode.Symlink {
			return ErrSymlink
		}
		entries++
		if entries > maxTreeEntries {
			return ErrTooLarge
		}
		folder := path.Dir(name)
		folders[folder]++
		if folders[folder] > maxFolderEntries {
			return ErrTooLarge
		}
		if entry.Mode == filemode.Dir || entry.Mode == filemode.Submodule {
			continue
		}
		size, err := fileSize(entry)
		if err != nil {
			return ErrClone
		}
		total += size
		if maxBytes > 0 && total > maxBytes {
			return ErrTooLarge
		}
	}
}
