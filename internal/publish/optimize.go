package publish

import (
	"context"
	"errors"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

// OptimizeBrotliQuality is the brotli level used by the Optimize action (publishing uses 9).
const OptimizeBrotliQuality = 11

// OptimizeResult reports what Optimize changed.
type OptimizeResult struct {
	Generation          int64  `json:"generation"`
	Files               int    `json:"files"`
	BrotliQuality       int    `json:"brotli_quality"`
	BeforeTransferBytes int64  `json:"before_transfer_bytes"`
	AfterTransferBytes  int64  `json:"after_transfer_bytes"`
	SavingsBytes        int64  `json:"savings_bytes"`
	Fingerprint         string `json:"fingerprint"`
	DerivatizedFiles    int    `json:"derivatized_files"`
}

// Optimize re-derives every precompressed representation at brotli 11 and gzip 9, re-applies
// the cache policy and publishes a new generation with identical source objects (the content
// fingerprint before and after is asserted to be equal). Source files are never modified.
func (p *Publisher) Optimize(ctx context.Context, site string) (OptimizeResult, error) {
	unlock := p.lock(site)
	defer unlock()
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return OptimizeResult{}, err
	}
	if ix == nil {
		return OptimizeResult{}, ErrNotFound
	}
	beforeFP := Fingerprint(ix.Files)
	beforeTransfer := transferBytes(ix.Files)
	files := make(map[string]*content.Entry, len(ix.Files))
	derivatized := 0
	for pth, e := range ix.Files {
		if err := ctx.Err(); err != nil {
			return OptimizeResult{}, err
		}
		ne := *e
		ne.Cache = policy.CacheClass(pth)
		enc, err := p.store.DeriveForce(site, ne.SHA256, ne.Type, ne.Size, OptimizeBrotliQuality)
		if err != nil {
			return OptimizeResult{}, err
		}
		ne.Enc = enc
		if len(enc) > 0 {
			derivatized++
		}
		files[pth] = &ne
	}
	if after := Fingerprint(files); after != beforeFP {
		return OptimizeResult{}, errors.New("optimize would change the source fingerprint; refusing")
	}
	newGen := gen
	if !optimizedUnchanged(ix.Files, files) {
		newGen, err = p.commit(ctx, site, gen, change{files: files, dirs: ix.Dirs, reason: "optimize", source: "optimize"})
		if err != nil {
			return OptimizeResult{}, err
		}
	}
	afterTransfer := transferBytes(files)
	return OptimizeResult{
		Generation: newGen, Files: len(files), BrotliQuality: OptimizeBrotliQuality,
		BeforeTransferBytes: beforeTransfer, AfterTransferBytes: afterTransfer,
		SavingsBytes: beforeTransfer - afterTransfer, Fingerprint: beforeFP,
		DerivatizedFiles: derivatized,
	}, nil
}

// optimizedUnchanged reports whether Optimize produced the same entries as the current
// generation. Repeating the action then must not create another release (which would push
// real rollback history out of the retained window).
func optimizedUnchanged(old, cur map[string]*content.Entry) bool {
	if len(old) != len(cur) {
		return false
	}
	for pth, e := range old {
		ne, ok := cur[pth]
		if !ok || ne.Cache != e.Cache || len(ne.Enc) != len(e.Enc) {
			return false
		}
		for enc, size := range e.Enc {
			if ne.Enc[enc] != size {
				return false
			}
		}
	}
	return true
}
