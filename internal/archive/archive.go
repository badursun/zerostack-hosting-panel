// Package archive validates site ZIP files before anything is written: path safety, entry
// types, sizes, counts, compression ratios, duplicates and case conflicts. Files that may not
// be published (server-side source, secrets, executables, ...) are skipped and reported.
package archive

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

// Limits bound what an archive may contain.
type Limits struct {
	MaxFiles      int   // entries that are files
	MaxEntries    int   // all entries, folders included (read before the archive is opened)
	MaxTotalBytes int64 // sum of uncompressed sizes
	MaxFileBytes  int64 // one uncompressed file
	MaxRatio      int64 // uncompressed/compressed per entry
	MaxDepth      int
}

// DefaultLimits are generous for static sites and small for attackers.
var DefaultLimits = Limits{MaxFiles: 20000, MaxEntries: 40000, MaxTotalBytes: 2 << 30, MaxFileBytes: 512 << 20, MaxRatio: 200, MaxDepth: 32}

// Error is a validation failure with a stable code for the UI and an optional example entry.
type Error struct {
	Code  string // e.g. "archive.traversal"
	Entry string
}

func (e *Error) Error() string {
	if e.Entry != "" {
		return fmt.Sprintf("%s: %q", e.Code, e.Entry)
	}
	return e.Code
}

func fail(code, entry string) error { return &Error{Code: code, Entry: entry} }

// File is one publishable file of the archive.
type File struct {
	URLPath string
	zf      *zip.File
}

// Size is the declared uncompressed size.
func (f File) Size() int64 { return int64(f.zf.UncompressedSize64) }

// Plan is a validated archive, ready to be streamed into the content store.
type Plan struct {
	Files   []File
	Skipped map[string][]string // reason → site paths (sorted)
	Root    string              // wrapper folder that was stripped, if any
	closer  io.Closer
	limits  Limits
}

// Close releases the archive.
func (p *Plan) Close() error {
	if p.closer == nil {
		return nil
	}
	return p.closer.Close()
}

// SkippedCount is the number of skipped files.
func (p *Plan) SkippedCount() int {
	n := 0
	for _, v := range p.Skipped {
		n += len(v)
	}
	return n
}

// Inspect validates the archive at zipPath and builds a plan. Nothing is extracted.
func Inspect(zipPath string, lim Limits) (*Plan, error) {
	// The ZIP reader holds every central directory entry in memory, folders too: millions of
	// empty folder entries in a small upload would fill it before any check runs. The count in
	// the end record is read first.
	if err := checkEntryCount(zipPath, lim); err != nil {
		return nil, err
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		if errors.Is(err, zip.ErrInsecurePath) {
			return nil, fail("archive.traversal", "")
		}
		return nil, fail("archive.invalid", "")
	}
	plan, err := inspect(r.File, lim)
	if err != nil {
		r.Close()
		return nil, err
	}
	plan.closer = r
	return plan, nil
}

func inspect(zipFiles []*zip.File, lim Limits) (*Plan, error) {
	type item struct {
		name string
		zf   *zip.File
	}
	var files []item
	seen := map[string]string{}
	var total int64
	if lim.MaxEntries > 0 && len(zipFiles) > lim.MaxEntries {
		return nil, fail("archive.too_many_files", "")
	}
	for _, zf := range zipFiles {
		name := zf.Name
		if !utf8.ValidString(name) {
			return nil, fail("archive.name_encoding", strings.ToValidUTF8(name, "?"))
		}
		if strings.ContainsRune(name, '\\') || strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") ||
			(len(name) > 1 && name[1] == ':') {
			return nil, fail("archive.traversal", name)
		}
		for _, c := range name {
			if c < 0x20 || c == 0x7f {
				return nil, fail("archive.traversal", name)
			}
		}
		clean := path.Clean("/" + name)
		for seg := range strings.SplitSeq(name, "/") {
			if seg == ".." {
				return nil, fail("archive.traversal", name)
			}
		}
		// The same rule the content index and origin use: '?' and '#' (and anything else that
		// cannot be a canonical URL path) has no place in a published file name.
		if !content.ValidURLPath(clean) {
			return nil, fail("archive.invalid_name", name)
		}
		mode := zf.Mode()
		if mode&fs.ModeSymlink != 0 {
			return nil, fail("archive.symlink", name)
		}
		if mode.IsDir() || strings.HasSuffix(name, "/") {
			continue
		}
		if !mode.IsRegular() {
			return nil, fail("archive.special_file", name)
		}
		if strings.Count(clean, "/") > lim.MaxDepth || len(clean) > 1024 {
			return nil, fail("archive.too_deep", name)
		}
		if len(files) >= lim.MaxFiles {
			return nil, fail("archive.too_many_files", "")
		}
		size := int64(zf.UncompressedSize64)
		if size > lim.MaxFileBytes || zf.UncompressedSize64 > uint64(lim.MaxFileBytes) {
			return nil, fail("archive.file_too_large", name)
		}
		if comp := int64(zf.CompressedSize64); size > 1<<20 && (comp == 0 || size/comp > lim.MaxRatio) {
			return nil, fail("archive.ratio", name)
		}
		total += size
		if total > lim.MaxTotalBytes {
			return nil, fail("archive.too_large", "")
		}
		key := strings.ToLower(clean)
		if prev, dup := seen[key]; dup {
			if prev == clean {
				return nil, fail("archive.duplicate", name)
			}
			return nil, fail("archive.case_conflict", name)
		}
		seen[key] = clean
		files = append(files, item{clean, zf})
	}
	if len(files) == 0 {
		return nil, fail("archive.empty", "")
	}

	// Strip a single wrapper folder (site.zip → site/index.html ...) unless index.html is at the root.
	// System entries (__MACOSX/, .DS_Store) are skipped anyway, so they do not count: archives
	// made with macOS Finder carry a __MACOSX/ folder next to the wrapper.
	root := ""
	if _, atRoot := seen["/index.html"]; !atRoot {
		first := ""
		common := true
		for _, f := range files {
			if _, reason := policy.Publishable(f.name); reason == policy.SkipSystem {
				continue
			}
			if first == "" {
				first = strings.SplitN(strings.TrimPrefix(f.name, "/"), "/", 2)[0]
			}
			if !strings.HasPrefix(f.name, "/"+first+"/") {
				common = false
				break
			}
		}
		if common && first != "" {
			root = first
		}
	}

	plan := &Plan{Skipped: map[string][]string{}, Root: root, limits: lim}
	hasIndex := false
	for _, f := range files {
		p := f.name
		if root != "" && strings.HasPrefix(p, "/"+root+"/") {
			p = p[len(root)+1:]
		}
		ok, reason := policy.Publishable(p)
		if !ok {
			plan.Skipped[reason] = append(plan.Skipped[reason], p)
			continue
		}
		if p == "/index.html" {
			hasIndex = true
		}
		plan.Files = append(plan.Files, File{URLPath: p, zf: f.zf})
	}
	if !hasIndex {
		return nil, fail("archive.no_index", "")
	}
	for _, v := range plan.Skipped {
		sort.Strings(v)
	}
	sort.Slice(plan.Files, func(i, j int) bool { return plan.Files[i].URLPath < plan.Files[j].URLPath })
	return plan, nil
}

// Open returns a reader for a planned file that fails if the entry's real content exceeds its
// declared size (zip bombs that lie in their headers).
func (p *Plan) Open(f File) (io.ReadCloser, error) {
	rc, err := f.zf.Open()
	if err != nil {
		return nil, fail("archive.invalid", f.URLPath)
	}
	return &bounded{rc: rc, left: int64(f.zf.UncompressedSize64), name: f.URLPath}, nil
}

type bounded struct {
	rc   io.ReadCloser
	left int64
	name string
}

func (b *bounded) Read(buf []byte) (int, error) {
	if b.left <= 0 {
		var one [1]byte
		// Anything beyond the declared size — data, or the zip reader's own format error —
		// means the header lied.
		if n, err := b.rc.Read(one[:]); n > 0 || (err != nil && err != io.EOF) {
			return 0, fail("archive.size_mismatch", b.name)
		}
		return 0, io.EOF
	}
	if int64(len(buf)) > b.left {
		buf = buf[:b.left]
	}
	n, err := b.rc.Read(buf)
	b.left -= int64(n)
	if err == io.EOF && b.left > 0 {
		return n, fail("archive.size_mismatch", b.name)
	}
	if err != nil && err != io.EOF {
		return n, fail("archive.corrupt", b.name)
	}
	return n, err
}

func (b *bounded) Close() error { return b.rc.Close() }
