package publish

import (
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/imageconv"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

const (
	maxRewriteText  = 5 << 20 // a larger page, style or script is not rewritten
	maxImageResults = 200     // images named in the result
)

// Skips of this package, beside those of imageconv.
const skipInPinned = "pinned" // only named in files that must not change

// ImageStep is one line of the progress of a conversion.
type ImageStep struct {
	Kind   string `json:"kind"` // scan | convert | skip | rewrite | keep | publish | done
	Path   string `json:"path,omitempty"`
	To     string `json:"to,omitempty"`
	Before int64  `json:"before,omitempty"`
	After  int64  `json:"after,omitempty"`
	Count  int    `json:"count,omitempty"`
	Reason string `json:"reason,omitempty"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
}

// ImageConversion is one image that has a smaller copy now.
type ImageConversion struct {
	Path   string `json:"path"`
	To     string `json:"to"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
}

// ImagePage is what the images of one page weigh.
type ImagePage struct {
	Path   string `json:"path"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
}

// ImagesResult is what a conversion brought.
type ImagesResult struct {
	Generation int64             `json:"generation"`
	Used       int               `json:"used"` // images the site's files name
	Converted  int               `json:"converted"`
	Skipped    map[string]int    `json:"skipped"` // by reason
	Before     int64             `json:"before_bytes"`
	After      int64             `json:"after_bytes"`
	References int               `json:"references"`
	Files      int               `json:"files"` // pages, styles and scripts with new names
	Images     []ImageConversion `json:"images"`
	Pages      []ImagePage       `json:"pages"` // the heaviest first
}

// ConvertImages makes a WebP copy of every JPEG and PNG the site's files name, writes the new names
// into pages, styles and scripts, and publishes that as one release. The originals stay: whatever
// names them from elsewhere goes on working, and the release before can be brought back.
//
// Copies wait in tempDir until then. The site is only locked for publishing. When it changed meanwhile, nothing is published.
func (p *Publisher) ConvertImages(ctx context.Context, site, tempDir string, step func(ImageStep)) (ImagesResult, error) {
	res := ImagesResult{Skipped: map[string]int{}, Images: []ImageConversion{}, Pages: []ImagePage{}}
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return res, err
	}
	if ix == nil {
		return res, ErrNotFound
	}
	res.Generation = gen
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return res, err
	}
	defer reader.Close()
	exists := func(target string) bool { return ix.Files[target] != nil }

	// Which images are named, and where.
	var pageDirs []string
	for pth := range ix.Files {
		if dir := path.Dir(pth); textKindOf(pth) == kindHTML && !slices.Contains(pageDirs, dir) {
			pageDirs = append(pageDirs, dir)
		}
	}
	slices.Sort(pageDirs)
	type textFile struct {
		path string
		refs []imageRef
	}
	var texts []textFile
	pinned := map[string]bool{}
	for _, pth := range sortedPaths(ix.Files) {
		kind := textKindOf(pth)
		if kind == kindNone || ix.Files[pth].Size > maxRewriteText {
			continue
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		text, err := p.readTextObject(reader, site, ix.Files[pth], maxRewriteText)
		if err != nil {
			return res, err
		}
		if kind == kindHTML {
			for _, target := range pinnedFiles(pth, text) {
				pinned[target] = true
			}
		}
		if refs := findImageRefs(pth, text, pageDirs); len(refs) > 0 {
			texts = append(texts, textFile{pth, refs})
		}
	}
	used, reachable := map[string]bool{}, map[string]bool{}
	for _, f := range texts {
		for _, ref := range f.refs {
			for _, target := range ref.targets {
				if exists(target) {
					used[target] = true
					reachable[target] = reachable[target] || !pinned[f.path]
				}
			}
		}
	}
	images := make([]string, 0, len(used))
	for pth := range used {
		images = append(images, pth)
	}
	slices.Sort(images)
	res.Used = len(images)
	step(ImageStep{Kind: "scan", Count: len(texts), Total: len(images)})

	// The copies wait in a temporary directory: the store would clean up what no release names.
	tmp, err := os.MkdirTemp(tempDir, "images-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)
	converted := map[string]string{}
	files := map[string]string{} // new path → temporary file
	for i, pth := range images {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		e := ix.Files[pth]
		s := ImageStep{Kind: "skip", Path: pth, Before: e.Size, Done: i + 1, Total: len(images)}
		var out []byte
		switch {
		case !reachable[pth]:
			s.Reason = skipInPinned
		case e.Size > imageconv.MaxBytes:
			s.Reason = imageconv.SkipTooLarge
		default:
			data, err := p.readTextObject(reader, site, e, imageconv.MaxBytes)
			if err != nil {
				return res, err
			}
			out, s.Reason = imageconv.Convert(data)
		}
		if s.Reason != "" {
			res.Skipped[s.Reason]++
			step(s)
			continue
		}
		to := strings.TrimSuffix(pth, path.Ext(pth)) + ".webp"
		if exists(to) || files[to] != "" {
			to = pth + ".webp"
		}
		if exists(to) || files[to] != "" {
			s.Reason = "name_taken"
			res.Skipped[s.Reason]++
			step(s)
			continue
		}
		file := filepath.Join(tmp, strconv.Itoa(i))
		if err := os.WriteFile(file, out, 0o600); err != nil {
			return res, err
		}
		converted[pth], files[to] = to, file
		s.Kind, s.To, s.After = "convert", to, int64(len(out))
		res.Converted++
		res.Before += s.Before
		res.After += s.After
		if len(res.Images) < maxImageResults {
			res.Images = append(res.Images, ImageConversion{Path: pth, To: to, Before: s.Before, After: s.After})
		}
		step(s)
	}

	changed := map[string]string{} // path → temporary file
	for i, f := range texts {
		if pinned[f.path] {
			step(ImageStep{Kind: "keep", Path: f.path, Reason: skipInPinned, Done: len(images), Total: len(images)})
			continue
		}
		old, err := p.readTextObject(reader, site, ix.Files[f.path], maxRewriteText)
		if err != nil {
			return res, err
		}
		text, n := replaceImageRefs(old, f.refs, converted, exists)
		if n == 0 {
			continue
		}
		changed[f.path] = filepath.Join(tmp, "t"+strconv.Itoa(i))
		if err := os.WriteFile(changed[f.path], text, 0o600); err != nil {
			return res, err
		}
		res.References += n
		res.Files++
		step(ImageStep{Kind: "rewrite", Path: f.path, Count: n, Done: len(images), Total: len(images)})
	}
	for _, f := range texts {
		if textKindOf(f.path) != kindHTML {
			continue
		}
		page, seen := ImagePage{Path: f.path}, map[string]bool{}
		for _, ref := range f.refs {
			target := ref.targets[0]
			if seen[target] || !exists(target) {
				continue
			}
			seen[target] = true
			size := ix.Files[target].Size
			page.Before += size
			if to, ok := converted[target]; ok && changed[f.path] != "" {
				if st, err := os.Stat(files[to]); err == nil {
					size = st.Size()
				}
			}
			page.After += size
		}
		if page.Before > 0 {
			res.Pages = append(res.Pages, page)
		}
	}
	slices.SortFunc(res.Pages, func(a, b ImagePage) int {
		if a.Before != b.Before {
			return int(b.Before - a.Before)
		}
		return strings.Compare(a.Path, b.Path)
	})
	res.Pages = res.Pages[:min(len(res.Pages), 20)]
	if len(changed) == 0 {
		step(ImageStep{Kind: "done", Done: len(images), Total: len(images)})
		return res, nil
	}

	unlock := p.lock(site)
	defer unlock()
	now, current, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return res, err
	}
	if now == nil || current != gen {
		return res, refuse("site.conflict", nil)
	}
	step(ImageStep{Kind: "publish", Done: len(images), Total: len(images)})
	next := make(map[string]*content.Entry, len(ix.Files)+len(files))
	maps.Copy(next, now.Files)
	maps.Copy(files, changed)
	for pth, file := range files {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		f, err := os.Open(file)
		if err != nil {
			return res, err
		}
		hash, size, err := p.store.PutObject(site, f)
		f.Close()
		if err != nil {
			return res, err
		}
		next[pth] = &content.Entry{SHA256: hash, Size: size, MTime: p.now().UTC().Truncate(time.Second), Type: policy.MIMEType(pth), Cache: policy.CacheClass(pth)}
	}
	if err := p.derive(ctx, site, next); err != nil {
		return res, err
	}
	if res.Generation, err = p.commit(ctx, site, gen, change{files: next, dirs: now.Dirs, reason: "images", source: "webp"}); err != nil {
		return res, err
	}
	step(ImageStep{Kind: "done", Done: len(images), Total: len(images)})
	return res, nil
}

func sortedPaths(files map[string]*content.Entry) []string {
	out := make([]string, 0, len(files))
	for pth := range files {
		out = append(out, pth)
	}
	slices.Sort(out)
	return out
}
