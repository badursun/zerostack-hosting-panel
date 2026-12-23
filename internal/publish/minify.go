package publish

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/brotli"
	"github.com/evanw/esbuild/pkg/api"
	tminify "github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/html"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/textenc"
	"github.com/badursun/zerostack-hosting-panel/internal/workerproc"
)

// Code minification (ADR-0020): HTML, CSS and JavaScript get a smaller served copy. Source
// objects never change; an index entry can point at a serve object with its own hash, size and
// encodings. Turning the site setting on or off is a release.

const (
	// maxMinifyBytes leaves larger files as they are.
	maxMinifyBytes = 5 << 20
	// maxCodeNesting keeps the minifiers from recursing without a bound on deeply nested code.
	maxCodeNesting = 1000
)

// Reasons a code file is left as it is.
const (
	MinifyIntegrity  = "integrity"   // named with an integrity checksum in a page
	MinifySyntax     = "syntax"      // the minifier could not parse it
	MinifyEncoding   = "encoding"    // not UTF-8, as old sites can be: the minifier would damage its letters
	MinifyTooLarge   = "too_large"   // over 5 MB
	MinifyFailed     = "failed"      // the worker ran out of memory, time or crashed
	MinifyNotSmaller = "not_smaller" // no smaller after Brotli at quality 11
	MinifyChosen     = "chosen"      // left out by the person
)

// MinifyFile is one code file in a plan. Before and After are the source and minified byte
// counts; the plan totals carry the Brotli 11 sizes that visitors actually download.
type MinifyFile struct {
	Path   string `json:"path"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
	Reason string `json:"reason,omitempty"`
}

// MinifyPlan is what turning minification on would touch. Making it changes nothing.
type MinifyPlan struct {
	Generation int64        `json:"generation"`
	Version    string       `json:"version"`
	Enabled    bool         `json:"enabled"`
	Files      []MinifyFile `json:"files"`
	Before     int64        `json:"before"` // Brotli 11 size of the files that would be minified
	After      int64        `json:"after"`  // Brotli 11 size of their minified copies
}

// MinifyStep is one line of the progress of minification, or of turning it off.
type MinifyStep struct {
	Kind   string `json:"kind"` // scan | minify | skip | off | publish | done | error
	Path   string `json:"path,omitempty"`
	Before int64  `json:"before,omitempty"`
	After  int64  `json:"after,omitempty"`
	Count  int    `json:"count,omitempty"`
	Reason string `json:"reason,omitempty"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
}

// MinifyResult is what enabling or disabling minification brought.
type MinifyResult struct {
	Generation  int64          `json:"generation"`
	Enabled     bool           `json:"enabled"`
	Files       int            `json:"files"`
	Skipped     map[string]int `json:"skipped"`
	BeforeBytes int64          `json:"before_bytes"` // Brotli 11 before, over minified files
	AfterBytes  int64          `json:"after_bytes"`  // Brotli 11 after, over minified files
}

// MinifyEnabled reports the per-site setting (off by default).
func (p *Publisher) MinifyEnabled(ctx context.Context, site string) (bool, error) {
	enabled, _, err := p.MinifySetting(ctx, site)
	return enabled, err
}

// MinifySetting is the per-site setting with the files the person left out.
func (p *Publisher) MinifySetting(ctx context.Context, site string) (enabled bool, keep []string, err error) {
	var raw string
	err = p.db.R.QueryRowContext(ctx, `SELECT minify_enabled, minify_keep FROM sites WHERE id = ? AND deleted_at IS NULL`, site).Scan(&enabled, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, ErrNotFound
	}
	if err != nil {
		return false, nil, err
	}
	return enabled, keep, json.Unmarshal([]byte(raw), &keep)
}

func keepJSON(keep []string) string {
	if len(keep) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(keep)
	return string(b)
}

func minifyCandidate(p string) textKind {
	switch textKindOf(p) {
	case kindHTML, kindCSS, kindJS:
		return textKindOf(p)
	}
	return kindNone
}

func brotliSize(data []byte, quality int) int64 {
	var out bytes.Buffer
	w := brotli.NewWriterLevel(&out, quality)
	_, _ = w.Write(data)
	_ = w.Close()
	return int64(out.Len())
}

// codeNestingTooDeep reports whether brackets nest deeper than the minifiers should parse.
// The count is deliberately conservative; a page with this much nesting is left as it is.
func codeNestingTooDeep(src []byte) bool {
	depth := 0
	for _, c := range src {
		switch c {
		case '[', '{', '(':
			depth++
			if depth > maxCodeNesting {
				return true
			}
		case ']', '}', ')':
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

const (
	minifyWorkerMemory  = 256 << 20
	minifyWorkerTimeout = 60 * time.Second
	minifyWorkerOutput  = 16 << 20
)

var (
	errMinifySyntax = errors.New("minify syntax")
	errMinifyFailed = errors.New("minify worker failed")
)

func init() {
	workerproc.Configure("minify", 2)
	workerproc.Main("minify", maxMinifyBytes, minifyWorkerMemory, func(arg string, src []byte) ([]byte, error) {
		kind, err := minifyKind(arg)
		if err != nil {
			return nil, err
		}
		return minifyLocal(kind, src)
	})
}

func minifyKind(arg string) (textKind, error) {
	switch arg {
	case "js":
		return kindJS, nil
	case "css":
		return kindCSS, nil
	case "html":
		return kindHTML, nil
	}
	return kindNone, fmt.Errorf("not a code file: %q", arg)
}

func minifyKindArg(kind textKind) (string, error) {
	switch kind {
	case kindJS:
		return "js", nil
	case kindCSS:
		return "css", nil
	case kindHTML:
		return "html", nil
	}
	return "", errors.New("not a code file")
}

// minifyCode minifies one file in a child process. No bundling, no target lowering, no name
// changes at top level. A crash or limit in the child leaves only this file unchanged.
func minifyCode(kind textKind, src []byte) (out []byte, err error) {
	return minifyCodeContext(context.Background(), kind, src)
}

func minifyCodeContext(ctx context.Context, kind textKind, src []byte) (out []byte, err error) {
	if len(src) > maxMinifyBytes {
		return nil, fmt.Errorf("%w: code is too large", errMinifySyntax)
	}
	arg, err := minifyKindArg(kind)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errMinifySyntax, err)
	}
	if codeNestingTooDeep(src) {
		return nil, fmt.Errorf("%w: code is nested too deeply", errMinifySyntax)
	}
	out, err = workerproc.Run(ctx, workerproc.Request{
		Mode: "minify", Arg: arg, Timeout: minifyWorkerTimeout,
		InputLimit: maxMinifyBytes, OutputLimit: minifyWorkerOutput, MemoryBytes: minifyWorkerMemory,
	}, src)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exitErr *workerproc.WorkerExitError
		if errors.As(err, &exitErr) && exitErr.Code == 1 {
			return nil, fmt.Errorf("%w: %s", errMinifySyntax, exitErr.Stderr)
		}
		return nil, fmt.Errorf("%w: %v", errMinifyFailed, err)
	}
	return out, nil
}

// minifyLocal is the in-process minifier used only inside the worker child.
func minifyLocal(kind textKind, src []byte) (out []byte, err error) {
	if codeNestingTooDeep(src) {
		return nil, errors.New("code is nested too deeply")
	}
	switch kind {
	case kindJS:
		res := api.Transform(string(src), api.TransformOptions{
			Loader:            api.LoaderJS,
			MinifyWhitespace:  true,
			MinifySyntax:      true,
			MinifyIdentifiers: true,
			LegalComments:     api.LegalCommentsInline,
			Charset:           api.CharsetUTF8,
		})
		if len(res.Errors) > 0 {
			return nil, fmt.Errorf("js: %s", res.Errors[0].Text)
		}
		return res.Code, nil
	case kindCSS:
		res := api.Transform(string(src), api.TransformOptions{
			Loader:            api.LoaderCSS,
			MinifyWhitespace:  true,
			MinifySyntax:      true,
			MinifyIdentifiers: true,
			Charset:           api.CharsetUTF8,
		})
		if len(res.Errors) > 0 {
			return nil, fmt.Errorf("css: %s", res.Errors[0].Text)
		}
		return res.Code, nil
	case kindHTML:
		m := tminify.New()
		m.Add("text/html", &html.Minifier{
			KeepSpecialComments: true,
			KeepDefaultAttrVals: true,
			KeepDocumentTags:    true,
			KeepEndTags:         true,
			KeepQuotes:          true,
			// A stylesheet can make any element stand in a line, where a space is seen.
			KeepWhitespace: true,
		})
		var buf bytes.Buffer
		if err := m.Minify("text/html", &buf, bytes.NewReader(src)); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	default:
		return nil, errors.New("not a code file")
	}
}

// evaluateMinify returns the smaller copy and the Brotli sizes of source and result, or
// why the file is left alone. Only files that are smaller after Brotli are minified.
func evaluateMinify(kind textKind, contentType string, src []byte, quality int) (out []byte, reason string, beforeBr, afterBr int64) {
	return evaluateMinifyContext(context.Background(), kind, contentType, src, quality)
}

func evaluateMinifyContext(ctx context.Context, kind textKind, contentType string, src []byte, quality int) (out []byte, reason string, beforeBr, afterBr int64) {
	// A page in another encoding can be plain ASCII, with letters as &#351;: the minifiers write UTF-8.
	if charset := textenc.CharsetFromType(contentType); charset != "" && charset != "utf-8" || !utf8.Valid(src) {
		return nil, MinifyEncoding, 0, 0
	}
	out, err := minifyCodeContext(ctx, kind, src)
	if err != nil {
		if errors.Is(err, errMinifySyntax) {
			return nil, MinifySyntax, 0, 0
		}
		return nil, MinifyFailed, 0, 0
	}
	beforeBr = brotliSize(src, quality)
	afterBr = brotliSize(out, quality)
	if afterBr >= beforeBr {
		return nil, MinifyNotSmaller, 0, 0
	}
	return out, "", beforeBr, afterBr
}

func readIndexObject(reader *content.Reader, site string, e *content.Entry, limit int64) ([]byte, error) {
	if limit <= 0 || limit > e.Size+1 {
		limit = e.Size + 1
	}
	f, err := reader.OpenObject(site, e)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != e.Size {
		return nil, content.ErrMismatch
	}
	return b, nil
}

// minifyPinned returns the files that pages name with an integrity checksum. Changing such a
// file would make browsers refuse it.
func (p *Publisher) minifyPinned(reader *content.Reader, site string, files map[string]*content.Entry) (map[string]bool, error) {
	pinned := map[string]bool{}
	for _, path := range sortedPaths(files) {
		if textKindOf(path) != kindHTML {
			continue
		}
		e := files[path]
		if e.Size > maxMinifyBytes {
			continue
		}
		html, err := readIndexObject(reader, site, e, maxMinifyBytes+1)
		if err != nil {
			return nil, err
		}
		for _, target := range pinnedFiles(path, html) {
			pinned[target] = true
		}
	}
	return pinned, nil
}

// PlanMinify tells what enabling minification would change. It reads only source objects and
// changes nothing.
func (p *Publisher) PlanMinify(ctx context.Context, site string) (MinifyPlan, error) {
	plan := MinifyPlan{Files: []MinifyFile{}}
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return plan, err
	}
	defer reader.Close()
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return plan, err
	}
	if ix == nil {
		return plan, ErrNotFound
	}
	enabled, err := p.MinifyEnabled(ctx, site)
	if err != nil {
		return plan, err
	}
	pinned, err := p.minifyPinned(reader, site, ix.Files)
	if err != nil {
		return plan, err
	}
	plan.Generation, plan.Enabled = gen, enabled
	for _, path := range sortedPaths(ix.Files) {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		kind := minifyCandidate(path)
		if kind == kindNone {
			continue
		}
		e := ix.Files[path]
		file := MinifyFile{Path: path, Before: e.Size, After: e.Size}
		if pinned[path] {
			file.Reason = MinifyIntegrity
			plan.Files = append(plan.Files, file)
			continue
		}
		if e.Size > maxMinifyBytes {
			file.Reason = MinifyTooLarge
			plan.Files = append(plan.Files, file)
			continue
		}
		src, err := readIndexObject(reader, site, e, maxMinifyBytes+1)
		if err != nil {
			return plan, err
		}
		out, reason, beforeBr, afterBr := evaluateMinifyContext(ctx, kind, e.Type, src, OptimizeBrotliQuality)
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		if reason != "" {
			file.Reason = reason
			file.Before, file.After = int64(len(src)), int64(len(src))
		} else {
			file.Before, file.After = int64(len(src)), int64(len(out))
			plan.Before += beforeBr
			plan.After += afterBr
		}
		plan.Files = append(plan.Files, file)
	}
	return plan, nil
}

func cloneEntry(e *content.Entry) *content.Entry {
	ne := *e
	if e.Enc != nil {
		ne.Enc = maps.Clone(e.Enc)
	}
	if e.Serve != nil {
		s := *e.Serve
		if e.Serve.Enc != nil {
			s.Enc = maps.Clone(e.Serve.Enc)
		}
		ne.Serve = &s
	}
	return &ne
}

func servedChanged(old, cur map[string]*content.Entry) bool {
	if len(old) != len(cur) {
		return true
	}
	for path, e := range cur {
		oe := old[path]
		if oe == nil {
			return true
		}
		if (oe.Serve == nil) != (e.Serve == nil) {
			return true
		}
		if oe.Serve == nil {
			continue
		}
		if oe.Serve.SHA256 != e.Serve.SHA256 || oe.Serve.Size != e.Serve.Size || len(oe.Serve.Enc) != len(e.Serve.Enc) {
			return true
		}
		for enc, size := range oe.Serve.Enc {
			if e.Serve.Enc[enc] != size {
				return true
			}
		}
	}
	return false
}

// SetMinify enables or disables code minification for a site as a new release. The generation
// is the plan the person saw; a changed site is refused with site.conflict.
func (p *Publisher) SetMinify(ctx context.Context, site string, generation int64, enabled bool, keepFiles []string, tempDir string, step func(MinifyStep)) (MinifyResult, error) {
	res := MinifyResult{Enabled: enabled, Skipped: map[string]int{}}
	emit := func(s MinifyStep) {
		if step != nil {
			step(s)
		}
	}
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return res, err
	}
	defer reader.Close()
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return res, err
	}
	if ix == nil {
		return res, ErrNotFound
	}
	if generation != 0 && generation != gen {
		return res, refuse("site.conflict", nil)
	}
	wasEnabled, err := p.MinifyEnabled(ctx, site)
	if err != nil {
		return res, err
	}
	res.Generation = gen

	if !enabled {
		emit(MinifyStep{Kind: "off"})
		unlock := p.lock(site)
		defer unlock()
		now, cur, err := p.CurrentIndex(ctx, site)
		if err != nil {
			return res, err
		}
		if now == nil {
			return res, ErrNotFound
		}
		if cur != gen {
			return res, refuse("site.conflict", nil)
		}
		next := make(map[string]*content.Entry, len(now.Files))
		for path, e := range now.Files {
			ne := cloneEntry(e)
			ne.Serve = nil
			next[path] = ne
		}
		if wasEnabled || servedChanged(now.Files, next) {
			emit(MinifyStep{Kind: "publish"})
			gen, err = p.commit(ctx, site, cur, change{files: next, dirs: now.Dirs, reason: "minify_off", source: "minify",
				tx: func(t *sql.Tx) error {
					_, err := t.ExecContext(ctx, `UPDATE sites SET minify_enabled = 0, minify_keep = '[]' WHERE id = ?`, site)
					return err
				}})
			if err != nil {
				return res, err
			}
			res.Generation = gen
		}
		emit(MinifyStep{Kind: "done"})
		return res, nil
	}

	pinned, err := p.minifyPinned(reader, site, ix.Files)
	if err != nil {
		return res, err
	}
	kept := map[string]bool{}
	for _, path := range keepFiles {
		kept[path] = true
	}
	candidates := make([]string, 0)
	for _, path := range sortedPaths(ix.Files) {
		if minifyCandidate(path) != kindNone {
			candidates = append(candidates, path)
		}
	}
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	tmp, err := os.MkdirTemp(tempDir, "minify-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)

	type decision struct {
		file     string // temporary minified file; "" when skipped
		before   int64
		after    int64
		reason   string
		beforeBr int64
		afterBr  int64
		minified bool
	}
	decisions := make(map[string]decision, len(candidates))
	emit(MinifyStep{Kind: "scan", Count: len(candidates), Total: len(candidates)})
	for i, path := range candidates {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		e := ix.Files[path]
		d := decision{reason: "", before: e.Size, after: e.Size}
		switch {
		case kept[path]:
			d.reason = MinifyChosen
		case pinned[path]:
			d.reason = MinifyIntegrity
		case e.Size > maxMinifyBytes:
			d.reason = MinifyTooLarge
		default:
			src, rerr := readIndexObject(reader, site, e, maxMinifyBytes+1)
			if rerr != nil {
				return res, rerr
			}
			out, reason, beforeBr, afterBr := evaluateMinifyContext(ctx, minifyCandidate(path), e.Type, src, OptimizeBrotliQuality)
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if reason == "" {
				file := filepath.Join(tmp, fmt.Sprintf("%d", i))
				if werr := os.WriteFile(file, out, 0o600); werr != nil {
					return res, werr
				}
				d = decision{file: file, before: int64(len(src)), after: int64(len(out)), beforeBr: beforeBr, afterBr: afterBr, minified: true}
				res.Files++
				res.BeforeBytes += beforeBr
				res.AfterBytes += afterBr
			} else {
				d.reason = reason
			}
		}
		decisions[path] = d
		if d.minified {
			emit(MinifyStep{Kind: "minify", Path: path, Before: d.before, After: d.after, Done: i + 1, Total: len(candidates)})
		} else {
			res.Skipped[d.reason]++
			emit(MinifyStep{Kind: "skip", Path: path, Reason: d.reason, Done: i + 1, Total: len(candidates)})
		}
	}

	unlock := p.lock(site)
	defer unlock()
	now, cur, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return res, err
	}
	if now == nil {
		return res, ErrNotFound
	}
	if cur != gen {
		return res, refuse("site.conflict", nil)
	}
	next := make(map[string]*content.Entry, len(now.Files))
	maps.Copy(next, now.Files)
	for _, path := range candidates {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		ne := cloneEntry(now.Files[path])
		d := decisions[path]
		if !d.minified {
			ne.Serve = nil
			next[path] = ne
			continue
		}
		f, err := os.Open(d.file)
		if err != nil {
			return res, err
		}
		hash, size, err := p.store.PutObject(site, f)
		f.Close()
		if err != nil {
			return res, err
		}
		enc, derr := p.store.DeriveForce(site, hash, ne.Type, size, OptimizeBrotliQuality)
		if derr != nil {
			enc = nil
			if p.log != nil {
				p.log.Warn("minified precompression failed; serving identity", "site", site, "sha256", hash, "error", derr)
			}
		}
		ne.Serve = &content.Serve{SHA256: hash, Size: size, Enc: enc}
		next[path] = ne
	}
	if !wasEnabled || servedChanged(now.Files, next) {
		emit(MinifyStep{Kind: "publish"})
		gen, err = p.commit(ctx, site, cur, change{files: next, dirs: now.Dirs, reason: "minify", source: "minify",
			tx: func(t *sql.Tx) error {
				_, err := t.ExecContext(ctx, `UPDATE sites SET minify_enabled = 1, minify_keep = ? WHERE id = ?`, keepJSON(keepFiles), site)
				return err
			}})
		if err != nil {
			return res, err
		}
		res.Generation = gen
	}
	emit(MinifyStep{Kind: "done"})
	return res, nil
}

// minifyChangedEntries gives changed code files of a site that has minification on a smaller
// serve object. The caller holds the site lock. Files that cannot be minified, and those in keep,
// serve their source.
func (p *Publisher) minifyChangedEntries(ctx context.Context, site string, files map[string]*content.Entry, changed map[string]bool, keep []string) error {
	if len(changed) == 0 {
		return nil
	}
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return err
	}
	defer reader.Close()
	pinned, err := p.minifyPinned(reader, site, files)
	if err != nil {
		return err
	}
	var paths []string
	for path, e := range files {
		kind := minifyCandidate(path)
		if e.Serve != nil && (kind == kindNone || pinned[path]) {
			// A page now names it with a checksum, or it was renamed to something else than code.
			ne := cloneEntry(e)
			ne.Serve = nil
			files[path] = ne
			continue
		}
		if changed[path] && e.Serve == nil && kind != kindNone && !pinned[path] && e.Size <= maxMinifyBytes && !slices.Contains(keep, path) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)

	// A site can have thousands of pages and the person waits for the upload: several at once, and
	// with the everyday compression. Optimize makes the strongest one later.
	served := make([]*content.Serve, len(paths))
	errs := make([]error, len(paths))
	next := make(chan int)
	var wg sync.WaitGroup
	for range max(1, runtime.GOMAXPROCS(0)/2) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				served[i], errs[i] = p.minifyEntry(ctx, reader, site, minifyCandidate(paths[i]), files[paths[i]])
			}
		}()
	}
	for i := range paths {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()
	if err := errors.Join(append(errs, ctx.Err())...); err != nil {
		return err
	}
	for i, path := range paths {
		if served[i] != nil {
			ne := cloneEntry(files[path])
			ne.Serve = served[i]
			files[path] = ne
		}
	}
	return nil
}

// minifyEntry stores the smaller copy of one file; nil when there is none.
func (p *Publisher) minifyEntry(ctx context.Context, reader *content.Reader, site string, kind textKind, e *content.Entry) (*content.Serve, error) {
	src, err := readIndexObject(reader, site, e, maxMinifyBytes+1)
	if err != nil {
		return nil, err
	}
	out, reason, _, _ := evaluateMinifyContext(ctx, kind, e.Type, src, p.BrotliQuality)
	if reason != "" {
		return nil, nil
	}
	hash, size, err := p.store.PutObject(site, bytes.NewReader(out))
	if err != nil {
		return nil, err
	}
	enc, err := p.store.Derive(site, hash, e.Type, size, p.BrotliQuality)
	if err != nil {
		enc = nil
		p.log.Warn("minified precompression failed; serving identity", "site", site, "sha256", hash, "error", err)
	}
	return &content.Serve{SHA256: hash, Size: size, Enc: enc}, nil
}

// applyMinifyIfEnabled follows the per-site setting for a publication. The caller holds the
// site lock and has already stored the source objects.
func (p *Publisher) applyMinifyIfEnabled(ctx context.Context, site string, files map[string]*content.Entry, changed map[string]bool) error {
	enabled, keep, err := p.MinifySetting(ctx, site)
	if err != nil || !enabled {
		return err
	}
	return p.minifyChangedEntries(ctx, site, files, changed, keep)
}

func allChanged(files map[string]*content.Entry) map[string]bool {
	out := make(map[string]bool, len(files))
	for path := range files {
		out[path] = true
	}
	return out
}
