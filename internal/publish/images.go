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
	maxRewriteText         = 5 << 20 // a larger page, style or script is not rewritten
	maxImageResults        = 200     // images named in the result
	maxNamedMatchesPerScan = 10000   // occurrences of picture-like names read for unused listings
)

// Skips of this package, beside those of imageconv.
const (
	skipInPinned = "pinned" // only named in files that must not change
	skipChosen   = "chosen" // the person wants to keep it
	// Why an image is not part of a plan.
	imageUnused    = "unused"    // no page, style or script has its name
	imageElsewhere = "elsewhere" // its name is there, but not as a picture: site icon, og:image, comment
)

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
	Lossy  bool   `json:"lossy,omitempty"` // a large PNG converted with loss because of size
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
	Lossy      int               `json:"lossy"` // large PNGs converted with loss because of size
	References int               `json:"references"`
	Files      int               `json:"files"` // pages, styles and scripts with new names
	Images     []ImageConversion `json:"images"`
	Pages      []ImagePage       `json:"pages"` // the heaviest first
}

// ImagesChoice is what the person decided after seeing the plan.
type ImagesChoice struct {
	Generation int64    `json:"generation"`  // of the plan; 0 takes the current one
	KeepImages []string `json:"keep_images"` // not converted
	KeepFiles  []string `json:"keep_files"`  // not rewritten
}

// PlannedImage is an image that would get a WebP copy.
type PlannedImage struct {
	Path   string   `json:"path"`
	Size   int64    `json:"size"`
	Files  []string `json:"files"`            // the files that name it
	Reason string   `json:"reason,omitempty"` // why it cannot be converted
}

// PlannedFile is a page, style or script that would get new names.
type PlannedFile struct {
	Path   string   `json:"path"`
	Images []string `json:"images"`           // the images it names
	Reason string   `json:"reason,omitempty"` // why it cannot be changed
}

// UnusedImage is a JPEG or PNG of the site that no page loads as a picture.
type UnusedImage struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Reason string `json:"reason"` // unused | elsewhere
}

// ImagesPlan is what a conversion would touch. Making it changes nothing.
type ImagesPlan struct {
	Generation  int64          `json:"generation"`
	Version     string         `json:"version"`
	Images      []PlannedImage `json:"images"`
	Files       []PlannedFile  `json:"files"`
	Unused      []UnusedImage  `json:"unused"` // the first maxImageResults
	UnusedTotal int            `json:"unused_total"`
}

type imageText struct {
	path string
	refs []imageRef
}

// imageScan is which files of a generation name which images.
type imageScan struct {
	index  *content.Index
	gen    int64
	texts  []imageText
	pinned map[string]bool
	usedIn map[string][]string // image → files
	named  map[string]bool     // file names with an image ending that appear anywhere in a text
}

func (s *imageScan) exists(p string) bool { return s.index.Files[p] != nil }

func (p *Publisher) scanImages(ctx context.Context, site string, reader *content.Reader) (*imageScan, error) {
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return nil, err
	}
	if ix == nil {
		return nil, ErrNotFound
	}
	s := &imageScan{index: ix, gen: gen, pinned: map[string]bool{}, usedIn: map[string][]string{}, named: map[string]bool{}}
	var pageDirs []string
	seenDirs := map[string]bool{}
	imageBases := map[string]bool{}
	for pth := range ix.Files {
		dir := path.Dir(pth)
		switch strings.ToLower(path.Ext(pth)) {
		case ".jpg", ".jpeg", ".png":
			imageBases[path.Base(pth)] = true
		}
		if textKindOf(pth) == kindHTML && !seenDirs[dir] {
			seenDirs[dir] = true
			pageDirs = append(pageDirs, dir)
		}
	}
	slices.Sort(pageDirs)
	refBudget := maxImageMatchesPerScan
	dirBudget := maxImageDirChecks
	namedBudget := maxNamedMatchesPerScan
	seen := 0
	for _, pth := range sortedPaths(ix.Files) {
		kind := textKindOf(pth)
		if kind == kindNone || ix.Files[pth].Size > maxRewriteText {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, err := p.readTextObject(reader, site, ix.Files[pth], maxRewriteText)
		if err != nil {
			return nil, err
		}
		if kind == kindHTML {
			for _, target := range pinnedFiles(pth, text) {
				s.pinned[target] = true
			}
		}
		if namedBudget > 0 {
			imageNameRe.ForEach(text, func(start, end int) bool {
				namedBudget--
				if base := path.Base(string(text[start:end])); imageBases[base] {
					s.named[base] = true
				}
				return namedBudget > 0
			})
		}
		refs := findImageRefsBounded(ctx, pth, text, pageDirs, s.exists, &refBudget, &dirBudget)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, ref := range refs {
			seen++
			if seen%256 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			for _, target := range ref.targets {
				if s.exists(target) && !slices.Contains(s.usedIn[target], pth) {
					s.usedIn[target] = append(s.usedIn[target], pth)
				}
			}
		}
		if len(refs) > 0 {
			s.texts = append(s.texts, imageText{pth, refs})
		}
	}
	return s, nil
}

// PlanImages tells what ConvertImages would touch.
func (p *Publisher) PlanImages(ctx context.Context, site string) (ImagesPlan, error) {
	plan := ImagesPlan{Images: []PlannedImage{}, Files: []PlannedFile{}, Unused: []UnusedImage{}}
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return plan, err
	}
	defer reader.Close()
	s, err := p.scanImages(ctx, site, reader)
	if err != nil {
		return plan, err
	}
	plan.Generation = s.gen
	for _, pth := range slices.Sorted(maps.Keys(s.usedIn)) {
		img := PlannedImage{Path: pth, Size: s.index.Files[pth].Size, Files: s.usedIn[pth]}
		switch {
		case !slices.ContainsFunc(img.Files, func(f string) bool { return !s.pinned[f] }):
			img.Reason = skipInPinned
		case img.Size > imageconv.MaxBytes:
			img.Reason = imageconv.SkipTooLarge
		}
		plan.Images = append(plan.Images, img)
	}
	for _, pth := range sortedPaths(s.index.Files) {
		ext := path.Ext(pth)
		switch strings.ToLower(ext) {
		case ".jpg", ".jpeg", ".png":
		default:
			continue
		}
		// An original whose WebP copy took its place is not news.
		if s.usedIn[pth] != nil || s.exists(strings.TrimSuffix(pth, ext)+".webp") || s.exists(pth+".webp") {
			continue
		}
		plan.UnusedTotal++
		if len(plan.Unused) == maxImageResults {
			continue
		}
		img := UnusedImage{Path: pth, Size: s.index.Files[pth].Size, Reason: imageUnused}
		if s.named[path.Base(pth)] {
			img.Reason = imageElsewhere
		}
		plan.Unused = append(plan.Unused, img)
	}
	for _, f := range s.texts {
		file := PlannedFile{Path: f.path, Images: []string{}}
		for _, ref := range f.refs {
			for _, target := range ref.targets {
				if s.exists(target) && !slices.Contains(file.Images, target) {
					file.Images = append(file.Images, target)
				}
			}
		}
		if len(file.Images) == 0 {
			continue
		}
		if s.pinned[f.path] {
			file.Reason = skipInPinned
		}
		plan.Files = append(plan.Files, file)
	}
	return plan, nil
}

// ConvertImages makes a WebP copy of the JPEG and PNG the site's files name, writes the new names
// into pages, styles and scripts, and publishes that as one release. What choice keeps is left as it
// is. The originals stay: whatever names them from elsewhere goes on working, and the release before
// can be brought back.
//
// Copies wait in tempDir until then. The site is only locked for publishing. When it changed since
// the plan or meanwhile, nothing is published.
func (p *Publisher) ConvertImages(ctx context.Context, site, tempDir string, choice ImagesChoice, step func(ImageStep)) (ImagesResult, error) {
	res := ImagesResult{Skipped: map[string]int{}, Images: []ImageConversion{}, Pages: []ImagePage{}}
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return res, err
	}
	defer reader.Close()
	scan, err := p.scanImages(ctx, site, reader)
	if err != nil {
		return res, err
	}
	ix, gen, exists, texts := scan.index, scan.gen, scan.exists, scan.texts
	if choice.Generation != 0 && choice.Generation != gen {
		return res, refuse("site.conflict", nil)
	}
	res.Generation = gen
	// Why a file keeps its names.
	kept := map[string]string{}
	for pth := range scan.pinned {
		kept[pth] = skipInPinned
	}
	for _, pth := range choice.KeepFiles {
		kept[pth] = skipChosen
	}
	images := slices.Sorted(maps.Keys(scan.usedIn))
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
		var lossy bool
		switch {
		case slices.Contains(choice.KeepImages, pth):
			s.Reason = skipChosen
		case !slices.ContainsFunc(scan.usedIn[pth], func(f string) bool { return kept[f] == "" }):
			s.Reason = skipInPinned
			if slices.ContainsFunc(scan.usedIn[pth], func(f string) bool { return kept[f] == skipChosen }) {
				s.Reason = skipChosen
			}
		case e.Size > imageconv.MaxBytes:
			s.Reason = imageconv.SkipTooLarge
		default:
			data, err := p.readTextObject(reader, site, e, imageconv.MaxBytes)
			if err != nil {
				return res, err
			}
			out, s.Reason, lossy = imageconv.ConvertContext(ctx, data)
			if err := ctx.Err(); err != nil {
				return res, err
			}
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
		if lossy {
			res.Lossy++
		}
		if len(res.Images) < maxImageResults {
			res.Images = append(res.Images, ImageConversion{Path: pth, To: to, Before: s.Before, After: s.After, Lossy: lossy})
		}
		step(s)
	}

	changed := map[string]string{} // path → temporary file
	for i, f := range texts {
		if kept[f.path] != "" {
			step(ImageStep{Kind: "keep", Path: f.path, Reason: kept[f.path], Done: len(images), Total: len(images)})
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
		next[pth] = &content.Entry{SHA256: hash, Size: size, MTime: p.now().UTC().Truncate(time.Second), Type: p.typeOfObject(site, pth, hash), Cache: policy.CacheClass(pth)}
	}
	if err := p.derive(ctx, site, next); err != nil {
		return res, err
	}
	rewritten := map[string]bool{}
	for pth := range changed {
		rewritten[pth] = true
	}
	if err := p.applyMinifyIfEnabled(ctx, site, next, rewritten); err != nil {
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
