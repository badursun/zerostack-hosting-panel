package gitsrc

import (
	"io"
	"net/http"
	"sync"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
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

// validateTree refuses a commit whose total file size exceeds maxBytes or that contains
// symbolic links, before anything is written to the working tree.
func validateTree(files *object.FileIter, maxBytes int64) error {
	defer files.Close()
	var total int64
	for {
		f, err := files.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrClone
		}
		if f.Mode == filemode.Symlink {
			return ErrSymlink
		}
		if f.Mode == filemode.Dir || f.Mode == filemode.Submodule {
			continue
		}
		total += f.Size
		if maxBytes > 0 && total > maxBytes {
			return ErrTooLarge
		}
	}
}
