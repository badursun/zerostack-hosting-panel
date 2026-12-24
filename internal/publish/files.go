package publish

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/textenc"
)

// MaxEditableBytes is the largest file opened in the text editor.
const MaxEditableBytes = 2 << 20

// FileInfo describes one file for the file manager.
type FileInfo struct {
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Type     string    `json:"type"`
	MTime    time.Time `json:"mtime"`
	ETag     string    `json:"etag"`
	Editable bool      `json:"editable"`
}

// Listing is the file manager's view of a site.
type Listing struct {
	Files []FileInfo `json:"files"`
	Dirs  []string   `json:"dirs"`
}

func info(p string, e *content.Entry) FileInfo {
	return FileInfo{Path: p, Size: e.Size, Type: e.Type, MTime: e.MTime, ETag: e.ETag(),
		Editable: policy.Editable(e.Type) && e.Size <= MaxEditableBytes}
}

// ListFiles returns every file and empty folder of the current generation.
func (p *Publisher) ListFiles(ctx context.Context, id string) (Listing, error) {
	return p.ListFilesIn(ctx, Live(id))
}

// ListFilesIn returns every file and empty folder of a target: the live site or a draft.
func (p *Publisher) ListFilesIn(ctx context.Context, t Target) (Listing, error) {
	ix, _, err := p.targetIndex(ctx, t)
	if err != nil {
		return Listing{}, err
	}
	l := Listing{Files: []FileInfo{}, Dirs: []string{}}
	if ix == nil {
		return l, nil
	}
	for _, path := range slices.Sorted(maps.Keys(ix.Files)) {
		l.Files = append(l.Files, info(path, ix.Files[path]))
	}
	l.Dirs = append(l.Dirs, ix.Dirs...)
	return l, nil
}

// cleanFilePath validates a file path from the API.
func cleanFilePath(p string) (string, error) {
	if !content.ValidURLPath(p) || p == "/" || strings.HasSuffix(p, "/") {
		return "", refuse("files.invalid_path", nil)
	}
	if ok, reason := policy.Publishable(p); !ok {
		return "", refuse("files.blocked_type", map[string]any{"reason": reason})
	}
	return p, nil
}

func cleanDirPath(p string) (string, error) {
	p = strings.TrimSuffix(p, "/")
	if p == "" || !content.ValidURLPath(p) {
		return "", refuse("files.invalid_path", nil)
	}
	if ok, reason := policy.Publishable(p + "/x.html"); !ok {
		return "", refuse("files.blocked_type", map[string]any{"reason": reason})
	}
	return p, nil
}

// OpenFile returns a reader for a file of the current generation.
func (p *Publisher) OpenFile(ctx context.Context, id, path string) (*os.File, FileInfo, error) {
	return p.OpenFileIn(ctx, Live(id), path)
}

// OpenFileIn returns a reader for a file of a target.
func (p *Publisher) OpenFileIn(ctx context.Context, t Target, path string) (*os.File, FileInfo, error) {
	ix, _, err := p.targetIndex(ctx, t)
	if err != nil {
		return nil, FileInfo{}, err
	}
	if ix == nil || ix.Files[path] == nil {
		return nil, FileInfo{}, refuse("files.not_found", nil)
	}
	e := ix.Files[path]
	f, err := os.Open(p.store.ObjectFile(t.Site, e.SHA256))
	return f, info(path, e), err
}

// ReadText returns a file's content as UTF-8 text for the editor. A file in another known
// encoding is decoded from that encoding (without its byte order mark).
func (p *Publisher) ReadText(ctx context.Context, id, path string) (string, FileInfo, error) {
	return p.ReadTextIn(ctx, Live(id), path)
}

// ReadTextIn is ReadText for a target.
func (p *Publisher) ReadTextIn(ctx context.Context, t Target, path string) (string, FileInfo, error) {
	f, fi, err := p.OpenFileIn(ctx, t, path)
	if err != nil {
		return "", fi, err
	}
	defer f.Close()
	if !fi.Editable {
		return "", fi, refuse("files.not_text", nil)
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxEditableBytes+1))
	if err != nil {
		return "", fi, err
	}
	label := textenc.CharsetFromType(fi.Type)
	if label == "" {
		if !utf8.Valid(b) {
			return "", fi, refuse("files.not_text", nil)
		}
		return string(b), fi, nil
	}
	text, err := textenc.Decode(label, b)
	if err != nil {
		if errors.Is(err, textenc.ErrUnsupportedCharset) {
			return "", fi, refuse("files.encoding_unsupported", map[string]any{"charset": label})
		}
		return "", fi, refuse("files.not_text", nil)
	}
	return text, fi, nil
}

// edit applies fn to a copy of the current files and publishes the result.
func (p *Publisher) edit(ctx context.Context, id, reason, source string, fn func(files map[string]*content.Entry, dirs *[]string) error) error {
	return p.editIn(ctx, Live(id), reason, source, fn)
}

// editIn is the one write path for files: it applies fn to a copy of the target's files and
// publishes the result (live) or stores it as the draft's new state (draft). Both get the same
// checks, derivatives and minification.
func (p *Publisher) editIn(ctx context.Context, t Target, reason, source string, fn func(files map[string]*content.Entry, dirs *[]string) error) error {
	id := t.Site
	unlock := p.lock(id)
	defer unlock()
	ix, gen, err := p.targetIndex(ctx, t)
	if err != nil {
		return err
	}
	if ix == nil {
		return ErrNotFound
	}
	files := maps.Clone(ix.Files)
	dirs := slices.Clone(ix.Dirs)
	if err := fn(files, &dirs); err != nil {
		return err
	}
	if _, ok := files["/index.html"]; !ok {
		return refuse("files.index_required", nil)
	}
	if err := p.derive(ctx, id, files); err != nil {
		return err
	}
	changed := map[string]bool{}
	for path := range files {
		if ix.Files[path] == nil || ix.Files[path] != files[path] {
			changed[path] = true
		}
	}
	if err := p.applyMinifyIfEnabled(ctx, id, files, changed); err != nil {
		return err
	}
	if t.Draft != "" {
		return p.saveDraft(ctx, t, ix, files, dirs)
	}
	_, err = p.commit(ctx, id, gen, change{files: files, dirs: dirs, reason: reason, source: source})
	return err
}

func (p *Publisher) newEntry(id, path string, r io.Reader) (*content.Entry, error) {
	hash, size, err := p.store.PutObject(id, r)
	if err != nil {
		return nil, err
	}
	return &content.Entry{SHA256: hash, Size: size, MTime: p.now().UTC().Truncate(time.Second),
		Type: p.typeOfObject(id, path, hash), Cache: policy.CacheClass(path)}, nil
}

// WriteFile creates or replaces a file. ifMatch must be the current ETag of an existing file
// ("" to create a new one): a stale editor tab can never silently overwrite newer content.
func (p *Publisher) WriteFile(ctx context.Context, id, path, ifMatch string, data []byte) (FileInfo, error) {
	return p.WriteFileIn(ctx, Live(id), path, ifMatch, data)
}

// WriteFileIn is WriteFile for a target.
func (p *Publisher) WriteFileIn(ctx context.Context, t Target, path, ifMatch string, data []byte) (FileInfo, error) {
	id := t.Site
	path, err := cleanFilePath(path)
	if err != nil {
		return FileInfo{}, err
	}
	var out FileInfo
	err = p.editIn(ctx, t, "edit", path, func(files map[string]*content.Entry, _ *[]string) error {
		cur := files[path]
		switch {
		case cur == nil && ifMatch != "":
			return refuse("files.conflict", nil)
		case cur != nil && ifMatch == "":
			return refuse("files.exists", nil)
		case cur != nil && ifMatch != cur.ETag():
			return refuse("files.conflict", map[string]any{"etag": cur.ETag()})
		}
		payload := data
		label := ""
		if cur != nil {
			label = textenc.CharsetFromType(cur.Type)
			if label != "" {
				old, err := os.ReadFile(p.store.ObjectFile(id, cur.SHA256))
				if err != nil {
					return err
				}
				hadBOM := textenc.HasBOM(label, old)
				// Whoever changes what the page says about its encoding wants it in that encoding.
				if says := textenc.DeclaredEncoding(path, data); !hadBOM && says != "" && says != textenc.DeclaredEncoding(path, old) && !strings.HasPrefix(says, "utf-16") {
					label = says
				}
				if !strings.EqualFold(label, "utf-8") {
					encoded, err := textenc.Encode(label, string(data))
					if err != nil {
						var ur *textenc.UnrepresentableError
						if errors.As(err, &ur) {
							return refuse("files.encoding_unrepresentable", map[string]any{"charset": ur.Charset, "character": string(ur.Rune)})
						}
						return refuse("files.encoding_unsupported", map[string]any{"charset": label})
					}
					payload = encoded
				}
				if hadBOM {
					payload = textenc.PrependBOM(label, payload)
				}
			}
		}
		e, err := p.newEntry(id, path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		if cur != nil && label != "" {
			if base := policy.MIMEType(path); policy.IsTextType(base) {
				e.Type = textenc.WithCharset(base, label)
			}
		}
		files[path] = e
		out = info(path, e)
		return nil
	})
	return out, err
}

// Upload is one uploaded file.
type Upload struct {
	Name string
	R    io.Reader
}

// UploadFiles stores uploaded files into dir, replacing files with the same name.
func (p *Publisher) UploadFiles(ctx context.Context, id, dir string, uploads []Upload) ([]FileInfo, error) {
	return p.UploadFilesIn(ctx, Live(id), dir, uploads)
}

// UploadFilesIn is UploadFiles for a target.
func (p *Publisher) UploadFilesIn(ctx context.Context, t Target, dir string, uploads []Upload) ([]FileInfo, error) {
	id := t.Site
	if dir != "/" {
		d, err := cleanDirPath(dir)
		if err != nil {
			return nil, err
		}
		dir = d + "/"
	}
	var out []FileInfo
	err := p.editIn(ctx, t, "upload", dir, func(files map[string]*content.Entry, _ *[]string) error {
		for _, u := range uploads {
			if u.Name == "" || strings.ContainsAny(u.Name, "/\\") {
				return refuse("files.invalid_path", nil)
			}
			path, err := cleanFilePath(dir + u.Name)
			if err != nil {
				return err
			}
			e, err := p.newEntry(id, path, io.LimitReader(u.R, p.Limits.MaxFileBytes+1))
			if err != nil {
				return err
			}
			if e.Size > p.Limits.MaxFileBytes {
				return refuse("files.too_large", nil)
			}
			files[path] = e
			out = append(out, info(path, e))
		}
		return nil
	})
	return out, err
}

// MakeDir creates an empty folder.
func (p *Publisher) MakeDir(ctx context.Context, id, dir string) error {
	return p.MakeDirIn(ctx, Live(id), dir)
}

// MakeDirIn is MakeDir for a target.
func (p *Publisher) MakeDirIn(ctx context.Context, t Target, dir string) error {
	d, err := cleanDirPath(dir)
	if err != nil {
		return err
	}
	return p.editIn(ctx, t, "mkdir", d, func(files map[string]*content.Entry, dirs *[]string) error {
		if files[d] != nil || slices.Contains(*dirs, d) || hasPrefix(files, d+"/") {
			return refuse("files.exists", nil)
		}
		*dirs = append(*dirs, d)
		return nil
	})
}

func hasPrefix(files map[string]*content.Entry, prefix string) bool {
	for f := range files {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}

// Rename moves a file or a folder (with everything below it).
func (p *Publisher) Rename(ctx context.Context, id, from, to string) error {
	return p.RenameIn(ctx, Live(id), from, to)
}

// RenameIn is Rename for a target.
func (p *Publisher) RenameIn(ctx context.Context, t Target, from, to string) error {
	id := t.Site
	if from == to {
		return nil
	}
	return p.editIn(ctx, t, "rename", from+" → "+to, func(files map[string]*content.Entry, dirs *[]string) error {
		if e := files[from]; e != nil {
			dst, err := cleanFilePath(to)
			if err != nil {
				return err
			}
			if files[dst] != nil || hasPrefix(files, dst+"/") {
				return refuse("files.exists", nil)
			}
			delete(files, from)
			ne := cloneEntry(e)
			ne.Type = p.typeOfObject(id, dst, e.SHA256)
			ne.Cache = policy.CacheClass(dst)
			files[dst] = ne
			return nil
		}
		src, err := cleanDirPath(from)
		if err != nil {
			return err
		}
		dst, err := cleanDirPath(to)
		if err != nil {
			return err
		}
		if strings.HasPrefix(dst+"/", src+"/") {
			return refuse("files.invalid_path", nil)
		}
		moved := false
		for f, e := range maps.Clone(files) {
			if !strings.HasPrefix(f, src+"/") {
				continue
			}
			np := dst + strings.TrimPrefix(f, src)
			if _, err := cleanFilePath(np); err != nil {
				return err
			}
			if files[np] != nil {
				return refuse("files.exists", nil)
			}
			delete(files, f)
			files[np] = e
			moved = true
		}
		for i, d := range *dirs {
			if d == src || strings.HasPrefix(d, src+"/") {
				(*dirs)[i] = dst + strings.TrimPrefix(d, src)
				moved = true
			}
		}
		if !moved {
			return refuse("files.not_found", nil)
		}
		return nil
	})
}

// Remove deletes a file or a folder with everything below it.
func (p *Publisher) Remove(ctx context.Context, id, path string) error {
	return p.RemoveIn(ctx, Live(id), path)
}

// RemoveIn is Remove for a target.
func (p *Publisher) RemoveIn(ctx context.Context, t Target, path string) error {
	return p.editIn(ctx, t, "delete", path, func(files map[string]*content.Entry, dirs *[]string) error {
		if files[path] != nil {
			delete(files, path)
			return nil
		}
		dir := strings.TrimSuffix(path, "/")
		removed := false
		for f := range files {
			if strings.HasPrefix(f, dir+"/") {
				delete(files, f)
				removed = true
			}
		}
		kept := (*dirs)[:0]
		for _, d := range *dirs {
			if d == dir || strings.HasPrefix(d, dir+"/") {
				removed = true
				continue
			}
			kept = append(kept, d)
		}
		*dirs = kept
		if !removed {
			return refuse("files.not_found", nil)
		}
		return nil
	})
}

// SearchHit is one line of a text file that contains what was searched for.
type SearchHit struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Search limits: lines are clipped, and the search stops after maxHits hits or once maxBytes of
// text were read, saying so.
const (
	searchLineMax  = 240
	searchBytesMax = 64 << 20
)

// SearchText finds the lines of the site's text files (those the editor opens) that contain
// query, case-insensitive, in path order. truncated tells that a limit ended the search early.
func (p *Publisher) SearchText(ctx context.Context, id, query string, maxHits int) (hits []SearchHit, truncated bool, err error) {
	return p.SearchTextIn(ctx, Live(id), query, maxHits)
}

// SearchTextIn is SearchText for a target.
func (p *Publisher) SearchTextIn(ctx context.Context, t Target, query string, maxHits int) (hits []SearchHit, truncated bool, err error) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, false, refuse("files.search_empty", nil)
	}
	l, err := p.ListFilesIn(ctx, t)
	if err != nil {
		return nil, false, err
	}
	hits = []SearchHit{}
	read := int64(0)
	for _, f := range l.Files {
		if !f.Editable {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if read+f.Size > searchBytesMax {
			return hits, true, nil
		}
		read += f.Size
		text, _, err := p.ReadTextIn(ctx, t, f.Path)
		if err != nil {
			continue // not text after all, or an encoding the editor cannot open
		}
		for n, line := range strings.Split(text, "\n") {
			if !strings.Contains(strings.ToLower(line), query) {
				continue
			}
			if len(hits) == maxHits {
				return hits, true, nil
			}
			line = strings.TrimSpace(line)
			if r := []rune(line); len(r) > searchLineMax {
				line = string(r[:searchLineMax]) + "…"
			}
			hits = append(hits, SearchHit{Path: f.Path, Line: n + 1, Text: line})
		}
	}
	return hits, false, nil
}
