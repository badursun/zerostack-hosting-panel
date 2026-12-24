package publish

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/imageconv"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

// SessionFile is a file given to an agent session. Its bytes are an object of the site's store.
type SessionFile struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	SiteID    string    `json:"site_id"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	MediaType string    `json:"media_type"`
	CreatedAt time.Time `json:"created_at"`
}

// ErrUploadNotFound: no such upload in this session.
var ErrUploadNotFound = refuse("upload.not_found", nil)

// textUploads are the text files an upload may be, by extension; the content must be UTF-8.
var textUploads = map[string]bool{".html": true, ".htm": true, ".css": true, ".js": true, ".mjs": true, ".json": true,
	".txt": true, ".md": true, ".csv": true, ".xml": true, ".svg": true}

// uploadType returns the media type of an upload judged by its content (ADR-0028: images,
// text/HTML/CSS/JS/JSON, PDF, fonts), or "" when it is none of those.
func uploadType(name string, head []byte, whole func() ([]byte, error)) string {
	sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";")
	switch sniffed {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "application/pdf",
		"font/woff", "font/woff2", "font/ttf", "font/otf":
		return sniffed
	case "text/plain", "text/html", "text/xml":
		ext := strings.ToLower(path.Ext(name))
		if !textUploads[ext] {
			return ""
		}
		b, err := whole()
		if err != nil || !utf8.Valid(b) {
			return ""
		}
		if t := policy.MIMEType("/x" + ext); t != "" {
			return t
		}
		return "text/plain"
	}
	return ""
}

// cleanUploadName keeps the base name of an uploaded file, without control characters.
func cleanUploadName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if len(name) > 200 {
		name = name[len(name)-200:]
	}
	if name == "." || name == "/" || name == "" {
		name = "file"
	}
	return name
}

// AddUpload stores a file for an agent session on a site: at most the panel's file size limit,
// and only images, text/HTML/CSS/JS/JSON, PDF or fonts, judged by the content.
func (p *Publisher) AddUpload(ctx context.Context, site, session, name string, r io.Reader) (SessionFile, error) {
	if session == "" {
		return SessionFile{}, refuse("upload.no_session", nil)
	}
	var exists int
	if err := p.db.R.QueryRowContext(ctx, `SELECT count(*) FROM sites WHERE id = ? AND deleted_at IS NULL`, site).Scan(&exists); err != nil {
		return SessionFile{}, err
	}
	if exists == 0 {
		return SessionFile{}, ErrNotFound
	}
	name = cleanUploadName(name)
	hash, size, err := p.store.PutObject(site, io.LimitReader(r, p.Limits.MaxFileBytes+1))
	if err != nil {
		return SessionFile{}, err
	}
	// The object may be shared with the site's files; GC removes it if nothing names it.
	if size > p.Limits.MaxFileBytes {
		return SessionFile{}, refuse("files.too_large", nil)
	}
	obj := p.store.ObjectFile(site, hash)
	f, err := os.Open(obj)
	if err != nil {
		return SessionFile{}, err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	f.Close()
	media := uploadType(name, head[:n], func() ([]byte, error) {
		if size > MaxEditableBytes*4 {
			return nil, errors.New("too large for a text file")
		}
		return os.ReadFile(obj)
	})
	if media == "" {
		return SessionFile{}, refuse("upload.type_not_allowed", nil)
	}
	b := make([]byte, 10)
	rand.Read(b)
	u := SessionFile{ID: "u_" + hex.EncodeToString(b), SessionID: session, SiteID: site, Name: name, Size: size, SHA256: hash,
		MediaType: media, CreatedAt: p.now().UTC().Truncate(time.Millisecond)}
	_, err = p.db.W.ExecContext(ctx, `INSERT INTO agent_uploads (id, session_id, site_id, name, size, sha256, media_type, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, u.ID, u.SessionID, u.SiteID, u.Name, u.Size, u.SHA256, u.MediaType, u.CreatedAt.UnixMilli())
	return u, err
}

// Uploads lists a session's files, oldest first.
func (p *Publisher) Uploads(ctx context.Context, session string) ([]SessionFile, error) {
	rows, err := p.db.R.QueryContext(ctx, `SELECT id, session_id, site_id, name, size, sha256, media_type, created_at
		FROM agent_uploads WHERE session_id = ? ORDER BY created_at, id`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionFile{}
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetUpload returns one upload.
func (p *Publisher) GetUpload(ctx context.Context, id string) (SessionFile, error) {
	u, err := scanUpload(p.db.R.QueryRowContext(ctx, `SELECT id, session_id, site_id, name, size, sha256, media_type, created_at
		FROM agent_uploads WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return SessionFile{}, ErrUploadNotFound
	}
	return u, err
}

func scanUpload(row interface{ Scan(...any) error }) (SessionFile, error) {
	var u SessionFile
	var created int64
	err := row.Scan(&u.ID, &u.SessionID, &u.SiteID, &u.Name, &u.Size, &u.SHA256, &u.MediaType, &created)
	u.CreatedAt = time.UnixMilli(created).UTC()
	return u, err
}

// OpenUpload returns a reader for an upload's bytes.
func (p *Publisher) OpenUpload(u SessionFile) (*os.File, error) {
	return os.Open(p.store.ObjectFile(u.SiteID, u.SHA256))
}

// PlaceUpload puts an upload into a target at path, replacing a file there. The upload must be
// of the target's site.
func (p *Publisher) PlaceUpload(ctx context.Context, t Target, u SessionFile, dst string) (FileInfo, error) {
	if u.SiteID != t.Site {
		return FileInfo{}, ErrUploadNotFound
	}
	dst, err := cleanFilePath(dst)
	if err != nil {
		return FileInfo{}, err
	}
	var out FileInfo
	err = p.editIn(ctx, t, "upload", dst, func(files map[string]*content.Entry, _ *[]string) error {
		if _, err := os.Stat(p.store.ObjectFile(t.Site, u.SHA256)); err != nil {
			return ErrUploadNotFound
		}
		e := &content.Entry{SHA256: u.SHA256, Size: u.Size, MTime: p.now().UTC().Truncate(time.Second),
			Type: p.typeOfObject(t.Site, dst, u.SHA256), Cache: policy.CacheClass(dst)}
		files[dst] = e
		out = info(dst, e)
		return nil
	})
	return out, err
}

// DeleteSessionData removes what an agent session left: its open draft and its uploads. The
// objects go with the next garbage collection.
func (p *Publisher) DeleteSessionData(ctx context.Context, session string) error {
	if session == "" {
		return nil
	}
	rows, err := p.db.R.QueryContext(ctx, `SELECT id, site_id FROM drafts WHERE session_id = ? AND state = 'open'`, session)
	if err != nil {
		return err
	}
	type draft struct{ id, site string }
	var drafts []draft
	for rows.Next() {
		var d draft
		if err := rows.Scan(&d.id, &d.site); err != nil {
			rows.Close()
			return err
		}
		drafts = append(drafts, d)
	}
	rows.Close()
	for _, d := range drafts {
		if err := p.DiscardDraft(ctx, d.site, d.id); err != nil && !errors.Is(err, ErrDraftNotFound) {
			return err
		}
	}
	_, err = p.db.W.ExecContext(ctx, `DELETE FROM agent_uploads WHERE session_id = ?`, session)
	return err
}

// uploadObjects lists the objects a site's uploads use, for the garbage collection.
func (p *Publisher) uploadObjects(ctx context.Context, site string) ([]string, error) {
	rows, err := p.db.R.QueryContext(ctx, `SELECT sha256 FROM agent_uploads WHERE site_id = ?`, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ImageResize is what ResizeImages did with one image.
type ImageResize struct {
	Path   string `json:"path"`
	To     string `json:"to,omitempty"` // the new file; the same path when the format stayed
	Before int64  `json:"before"`
	After  int64  `json:"after,omitempty"`
	// Width and Height of the new file, or of the image as it is when it was left alone for being
	// small enough; for the page's img width and height. 0 when unknown.
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Skip   string `json:"skip,omitempty"` // why it was left as it is (imageconv reasons, not_found, changed)
}

// ResizeImages makes the named JPEG and PNG files of a target at most o.MaxSide pixels on their
// longest side, in the image worker. In their own format they replace the file; as WebP they
// are written beside it (photo.jpg → photo.webp) and the original stays, as with the image
// action. The work runs without the site lock; a file changed meanwhile is left alone.
func (p *Publisher) ResizeImages(ctx context.Context, t Target, paths []string, o imageconv.ResizeOptions) ([]ImageResize, error) {
	ix, _, err := p.targetIndex(ctx, t)
	if err != nil {
		return nil, err
	}
	if ix == nil {
		return nil, ErrNotFound
	}
	out := make([]ImageResize, 0, len(paths))
	type done struct {
		src, dst string
		was      string // source hash the result was made from
		e        *content.Entry
	}
	var made []done
	for _, src := range paths {
		r := ImageResize{Path: src}
		e := ix.Files[src]
		if e == nil {
			r.Skip = "not_found"
			out = append(out, r)
			continue
		}
		r.Before = e.Size
		if e.Size > imageconv.MaxBytes {
			r.Skip = imageconv.SkipTooLarge
			out = append(out, r)
			continue
		}
		data, err := os.ReadFile(p.store.ObjectFile(t.Site, e.SHA256))
		if err != nil {
			return nil, err
		}
		res := imageconv.Resize(ctx, data, o)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.Width, r.Height = res.Width, res.Height
		if res.Skip != "" {
			r.Skip = res.Skip
			out = append(out, r)
			continue
		}
		dst := src
		if res.Format == "webp" {
			dst = strings.TrimSuffix(src, path.Ext(src)) + ".webp"
		}
		if _, err := cleanFilePath(dst); err != nil {
			r.Skip = "invalid_path"
			out = append(out, r)
			continue
		}
		ne, err := p.newEntry(t.Site, dst, bytes.NewReader(res.Data))
		if err != nil {
			return nil, err
		}
		r.To, r.After = dst, ne.Size
		made = append(made, done{src: src, dst: dst, was: e.SHA256, e: ne})
		out = append(out, r)
	}
	if len(made) == 0 {
		return out, nil
	}
	err = p.editIn(ctx, t, "resize", "images", func(files map[string]*content.Entry, _ *[]string) error {
		for _, m := range made {
			if cur := files[m.src]; cur == nil || cur.SHA256 != m.was {
				for i := range out {
					if out[i].Path == m.src {
						out[i].To, out[i].After, out[i].Skip = "", 0, "changed"
					}
				}
				continue
			}
			files[m.dst] = m.e
		}
		return nil
	})
	return out, err
}
