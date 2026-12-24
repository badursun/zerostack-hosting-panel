// Package siteops is the one operation layer through which MCP clients and the site agent reach
// a site's files (ADR-0028). It holds the policy: who may read or change which site, live or in
// a draft. Paths are site-relative and cleaned by the publish package; every change is audited
// with the principal as the actor.
package siteops

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/imageconv"
	"github.com/badursun/zerostack-hosting-panel/internal/preview"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// Principal kinds.
const (
	KindAdmin = "admin" // the panel's administrator
	KindMCP   = "mcp"   // an MCP token
	KindAgent = "agent" // a site agent session
)

// MCP scopes (ADR-0027).
const (
	ScopeRead      = "read"
	ScopeContent   = "content"
	ScopePublish   = "publish"
	ScopeLifecycle = "lifecycle"
)

// Principal is who asks.
type Principal struct {
	Kind    string
	ID      string   // token id or session id
	Name    string   // shown in the audit log and the release list: the token's name
	Scopes  []string // mcp only; an agent has the fixed rules below
	SiteIDs []string // mcp: optional list (empty = every site); agent: exactly one
}

// Actor is how the audit log and the release list name the principal.
func (p Principal) Actor() string {
	switch p.Kind {
	case KindMCP:
		return "mcp:" + p.Name
	case KindAgent:
		return "agent:" + p.ID
	}
	return "admin"
}

// Target is where an operation reads and writes: the live site, or one draft.
type Target struct {
	SiteID  string
	DraftID string // "" = live
}

func (t Target) pub() publish.Target { return publish.Target{Site: t.SiteID, Draft: t.DraftID} }

// Limits of one call (ADR-0028): they keep what reaches a model small.
const (
	MaxListPage   = 500
	MaxSearchHits = 100
	// MaxSearchHitsMCP is the MCP search tool's limit (ADR-0027).
	MaxSearchHitsMCP = 200
	MaxSearchText    = 64 << 10
	MaxReadText      = 256 << 10
)

// Entry is one file of a listing.
type Entry = publish.FileInfo

// Page selects part of a listing.
type Page struct {
	Offset int
	Limit  int // 0 or more than MaxListPage: MaxListPage
}

// Listing is one page of a target's files.
type Listing struct {
	Files []Entry  `json:"files"`
	Dirs  []string `json:"dirs"`
	Total int      `json:"total"`
	Next  int      `json:"next,omitempty"` // offset of the next page; 0 at the end
}

// Range selects part of a text file, in bytes of its UTF-8 text.
type Range struct {
	Offset int
	Length int // 0 or more than MaxReadText: MaxReadText
}

// File is what Read returns: the text of a text file (or a part of it), metadata otherwise.
type File struct {
	Info Entry  `json:"info"`
	Text string `json:"text,omitempty"`
	// Binary: not text; only Info is filled.
	Binary bool `json:"binary,omitempty"`
	// Next is the offset of the rest of the text when Text is a part; 0 at the end.
	Next int `json:"next,omitempty"`
	Size int `json:"text_size,omitempty"` // bytes of the whole text
}

// Hit is one search result.
type Hit = publish.SearchHit

// SearchOpts tunes a search.
type SearchOpts struct {
	MaxHits int // 0 or more than MaxSearchHits: MaxSearchHits
}

// Change is what an operation changed.
type Change struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // created | changed | deleted | moved
	To   string `json:"to,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// Draft is a draft as the layer shows it.
type Draft = publish.Draft

// DraftChange is one file a draft adds, changes or removes.
type DraftChange = publish.DraftChange

// Release is a published draft.
type Release struct {
	SiteID     string `json:"site_id"`
	Generation int64  `json:"generation"`
}

// Recorder writes one audit entry. err nil means the operation succeeded.
type Recorder func(ctx context.Context, actor, action, target string, err error, details map[string]any)

// Layer implements the operations over a publisher.
type Layer struct {
	pub        *publish.Publisher
	record     Recorder
	previewURL string
}

// New returns the layer. record may be nil (tests).
func New(pub *publish.Publisher, record Recorder) *Layer {
	if record == nil {
		record = func(context.Context, string, string, string, error, map[string]any) {}
	}
	return &Layer{pub: pub, record: record}
}

// ErrDenied: the principal may not do this. The message never says whether the thing exists.
var ErrDenied = &publish.Error{Code: "access.denied"}

func (p Principal) has(scope string) bool { return slices.Contains(p.Scopes, scope) }

func (p Principal) seesSite(site string) bool {
	switch p.Kind {
	case KindAdmin:
		return true
	case KindAgent:
		return len(p.SiteIDs) == 1 && p.SiteIDs[0] == site
	case KindMCP:
		return len(p.SiteIDs) == 0 || slices.Contains(p.SiteIDs, site)
	}
	return false
}

type access int

const (
	readAccess access = iota
	writeAccess
)

// allow is the policy table of ADR-0028.
func (l *Layer) allow(ctx context.Context, p Principal, t Target, a access) error {
	if t.SiteID == "" || !p.seesSite(t.SiteID) {
		return ErrDenied
	}
	switch p.Kind {
	case KindAdmin:
		return nil
	case KindMCP:
		if t.DraftID != "" {
			return ErrDenied // an MCP token never reaches a draft
		}
		if a == writeAccess {
			if !p.has(ScopeContent) {
				return ErrDenied
			}
			return nil
		}
		if !p.has(ScopeRead) {
			return ErrDenied
		}
		return nil
	case KindAgent:
		if t.DraftID == "" {
			if a == writeAccess {
				return ErrDenied // the agent never writes live
			}
			return nil
		}
		return l.ownDraft(ctx, p, t.SiteID, t.DraftID)
	}
	return ErrDenied
}

// ownDraft checks that draft belongs to the agent session p and to site.
func (l *Layer) ownDraft(ctx context.Context, p Principal, site, draft string) error {
	d, err := l.pub.GetDraft(ctx, draft)
	if err != nil {
		if errors.Is(err, publish.ErrDraftNotFound) {
			return ErrDenied
		}
		return err
	}
	if d.SiteID != site || d.SessionID != p.ID {
		return ErrDenied
	}
	return nil
}

// draftFor checks access to a draft by id for drafts operations and returns it.
func (l *Layer) draftFor(ctx context.Context, p Principal, draft string) (Draft, error) {
	d, err := l.pub.GetDraft(ctx, draft)
	if err != nil {
		if errors.Is(err, publish.ErrDraftNotFound) && p.Kind != KindAdmin {
			return Draft{}, ErrDenied
		}
		return Draft{}, err
	}
	switch p.Kind {
	case KindAdmin:
		return d, nil
	case KindAgent:
		if p.seesSite(d.SiteID) && d.SessionID == p.ID {
			return d, nil
		}
	}
	return Draft{}, ErrDenied
}

func (l *Layer) audit(ctx context.Context, p Principal, action string, t Target, err error, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	if t.DraftID != "" {
		details["draft"] = t.DraftID
	}
	if p.Kind == KindMCP {
		details["via"], details["token"] = "mcp", p.ID
	}
	l.record(ctx, p.Actor(), action, t.SiteID, err, details)
}

// actorCtx names the principal on releases made under ctx.
func actorCtx(ctx context.Context, p Principal) context.Context {
	if p.Kind == KindAdmin {
		return ctx
	}
	return publish.WithActor(ctx, p.Actor())
}

// CreateDraft starts the agent session's draft of a site from its live generation; an admin may
// start one without a session.
func (l *Layer) CreateDraft(ctx context.Context, p Principal, siteID string) (Draft, error) {
	if p.Kind != KindAgent && p.Kind != KindAdmin || !p.seesSite(siteID) {
		return Draft{}, ErrDenied
	}
	session := ""
	if p.Kind == KindAgent {
		session = p.ID
	}
	d, err := l.pub.CreateDraft(ctx, siteID, session)
	l.audit(ctx, p, "draft.create", Target{SiteID: siteID, DraftID: d.ID}, err, nil)
	return d, err
}

// GetDraft returns a draft: site, base generation, state and expiry.
func (l *Layer) GetDraft(ctx context.Context, p Principal, id string) (Draft, error) {
	return l.draftFor(ctx, p, id)
}

// DiscardDraft deletes a draft.
func (l *Layer) DiscardDraft(ctx context.Context, p Principal, id string) error {
	d, err := l.draftFor(ctx, p, id)
	if err != nil {
		return err
	}
	err = l.pub.DiscardDraft(ctx, d.SiteID, id)
	l.audit(ctx, p, "draft.discard", Target{SiteID: d.SiteID, DraftID: id}, err, nil)
	return err
}

// List returns one page of a target's files, in path order.
func (l *Layer) List(ctx context.Context, p Principal, t Target, dir string, page Page) (Listing, error) {
	if err := l.allow(ctx, p, t, readAccess); err != nil {
		return Listing{}, err
	}
	all, err := l.pub.ListFilesIn(ctx, t.pub())
	if err != nil {
		return Listing{}, err
	}
	prefix := ""
	if d := strings.Trim(dir, "/"); d != "" {
		prefix = "/" + d + "/"
	}
	files := make([]Entry, 0, len(all.Files))
	for _, f := range all.Files {
		if strings.HasPrefix(f.Path, prefix) {
			files = append(files, f)
		}
	}
	out := Listing{Files: []Entry{}, Dirs: []string{}, Total: len(files)}
	for _, d := range all.Dirs {
		if strings.HasPrefix(d+"/", prefix) {
			out.Dirs = append(out.Dirs, d)
		}
	}
	limit := page.Limit
	if limit <= 0 || limit > MaxListPage {
		limit = MaxListPage
	}
	start := min(max(page.Offset, 0), len(files))
	end := min(start+limit, len(files))
	out.Files = append(out.Files, files[start:end]...)
	if end < len(files) {
		out.Next = end
	}
	return out, nil
}

// Search finds the lines of the target's text files that contain q.
func (l *Layer) Search(ctx context.Context, p Principal, t Target, q string, o SearchOpts) ([]Hit, bool, error) {
	if err := l.allow(ctx, p, t, readAccess); err != nil {
		return nil, false, err
	}
	// The agent's answers go to a model and stay small; an MCP client keeps its own limit.
	most := MaxSearchHits
	if p.Kind != KindAgent {
		most = MaxSearchHitsMCP
	}
	n := o.MaxHits
	if n <= 0 || n > most {
		n = most
	}
	hits, truncated, err := l.pub.SearchTextIn(ctx, t.pub(), q, n)
	if err != nil || p.Kind != KindAgent {
		return hits, truncated, err
	}
	size := 0
	for i, h := range hits {
		size += len(h.Path) + len(h.Text) + 16
		if size > MaxSearchText {
			return hits[:i], true, nil
		}
	}
	return hits, truncated, nil
}

// Read returns a text file's text, at most MaxReadText bytes from r's offset; a file that is
// not text gives its metadata only.
func (l *Layer) Read(ctx context.Context, p Principal, t Target, path string, r *Range) (File, error) {
	if err := l.allow(ctx, p, t, readAccess); err != nil {
		return File{}, err
	}
	text, fi, err := l.pub.ReadTextIn(ctx, t.pub(), path)
	if err != nil {
		var pe *publish.Error
		if errors.As(err, &pe) && pe.Code == "files.not_text" {
			return File{Info: fi, Binary: true}, nil
		}
		return File{Info: fi}, err
	}
	out := File{Info: fi, Size: len(text)}
	off, length := 0, MaxReadText
	if r != nil {
		off = min(max(r.Offset, 0), len(text))
		if r.Length > 0 && r.Length < MaxReadText {
			length = r.Length
		}
	}
	for off > 0 && off < len(text) && !utf8.RuneStart(text[off]) {
		off-- // never start inside a character
	}
	end := min(off+length, len(text))
	for end > off && end < len(text) && !utf8.RuneStart(text[end]) {
		end-- // nor end inside one
	}
	out.Text = text[off:end]
	if end < len(text) {
		out.Next = end
	}
	return out, nil
}

// Write creates or replaces a file.
func (l *Layer) Write(ctx context.Context, p Principal, t Target, path string, data []byte) (Change, error) {
	if len(data) > publish.MaxEditableBytes {
		return Change{}, &publish.Error{Code: "files.too_large"}
	}
	if err := l.allow(ctx, p, t, writeAccess); err != nil {
		l.audit(ctx, p, "file.write", t, err, map[string]any{"path": path})
		return Change{}, err
	}
	kind, etag := "created", ""
	if f, fi, err := l.pub.OpenFileIn(ctx, t.pub(), path); err == nil {
		f.Close()
		kind, etag = "changed", fi.ETag
	}
	fi, err := l.pub.WriteFileIn(actorCtx(ctx, p), t.pub(), path, etag, data)
	l.audit(ctx, p, "file.write", t, err, map[string]any{"path": path, "size": len(data)})
	if err != nil {
		return Change{}, err
	}
	return Change{Path: fi.Path, Kind: kind, Size: fi.Size}, nil
}

// Delete removes a file, or a folder with everything below it.
func (l *Layer) Delete(ctx context.Context, p Principal, t Target, path string) (Change, error) {
	if err := l.allow(ctx, p, t, writeAccess); err != nil {
		l.audit(ctx, p, "file.delete", t, err, map[string]any{"path": path})
		return Change{}, err
	}
	err := l.pub.RemoveIn(actorCtx(ctx, p), t.pub(), path)
	l.audit(ctx, p, "file.delete", t, err, map[string]any{"path": path})
	if err != nil {
		return Change{}, err
	}
	return Change{Path: path, Kind: "deleted"}, nil
}

// Move renames a file or a folder.
func (l *Layer) Move(ctx context.Context, p Principal, t Target, from, to string) (Change, error) {
	if err := l.allow(ctx, p, t, writeAccess); err != nil {
		l.audit(ctx, p, "file.move", t, err, map[string]any{"from": from, "to": to})
		return Change{}, err
	}
	err := l.pub.RenameIn(actorCtx(ctx, p), t.pub(), from, to)
	l.audit(ctx, p, "file.rename", t, err, map[string]any{"from": from, "to": to})
	if err != nil {
		return Change{}, err
	}
	return Change{Path: from, Kind: "moved", To: to}, nil
}

// Changes lists what a draft adds, changes and removes against the release it started from.
func (l *Layer) Changes(ctx context.Context, p Principal, draftID string) ([]DraftChange, error) {
	d, err := l.draftFor(ctx, p, draftID)
	if err != nil {
		return nil, err
	}
	return l.pub.DraftChanges(ctx, d.SiteID, draftID)
}

// Publish makes a draft live. Only the administrator publishes, from the panel; never a tool.
// It refuses with publish.ErrLiveChanged when live moved on since the draft started.
func (l *Layer) Publish(ctx context.Context, p Principal, draftID string) (Release, error) {
	if p.Kind != KindAdmin {
		return Release{}, ErrDenied
	}
	d, err := l.draftFor(ctx, p, draftID)
	if err != nil {
		return Release{}, err
	}
	source := "agent"
	if d.SessionID != "" {
		source = "agent:" + d.SessionID
	}
	gen, err := l.pub.PublishDraft(ctx, d.SiteID, draftID, source)
	l.audit(ctx, p, "draft.publish", Target{SiteID: d.SiteID, DraftID: draftID}, err, map[string]any{"generation": gen, "base": d.BaseGeneration})
	if err != nil {
		return Release{}, err
	}
	return Release{SiteID: d.SiteID, Generation: gen}, nil
}

// SetPreviewURL sets the preview host's base URL (ZEROSTACK_PREVIEW_URL); "" turns draft
// previews off.
func (l *Layer) SetPreviewURL(base string) { l.previewURL = base }

// PreviewLink returns a link that opens a draft on the preview host, away from the live site
// and from the panel's origin. Like the panel's preview link it works once and opens a preview
// that lasts preview.TTL.
func (l *Layer) PreviewLink(ctx context.Context, p Principal, draftID string) (string, time.Time, error) {
	if l.previewURL == "" {
		return "", time.Time{}, &publish.Error{Code: "preview.disabled"}
	}
	d, err := l.draftFor(ctx, p, draftID)
	if err != nil {
		return "", time.Time{}, err
	}
	if d.State != publish.DraftOpen {
		return "", time.Time{}, &publish.Error{Code: "draft.closed", Params: map[string]any{"state": d.State}}
	}
	key, err := l.pub.PreviewKey(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(preview.LinkTTL)
	link := l.previewURL + preview.OpenPath + preview.SignDraft(key, d.SiteID, d.ID, preview.PurposeDraft, exp)
	l.audit(ctx, p, "draft.preview", Target{SiteID: d.SiteID, DraftID: d.ID}, nil, nil)
	return link, exp.UTC(), nil
}

// Upload is a file given to an agent session.
type Upload = publish.SessionFile

// ImageOpts says what ResizeImages makes.
type ImageOpts = imageconv.ResizeOptions

// ImageResult is what ResizeImages did with one image.
type ImageResult = publish.ImageResize

// sessionAllowed: the administrator acts for any session; an agent only for its own.
func sessionAllowed(p Principal, session string) bool {
	return session != "" && (p.Kind == KindAdmin || p.Kind == KindAgent && p.ID == session)
}

// AddUpload stores a file for a session on a site (the panel's upload route, for the
// administrator). It stays private to that session until the agent places it in its draft.
func (l *Layer) AddUpload(ctx context.Context, p Principal, siteID, sessionID, name string, r io.Reader) (Upload, error) {
	if !sessionAllowed(p, sessionID) || !p.seesSite(siteID) {
		return Upload{}, ErrDenied
	}
	u, err := l.pub.AddUpload(ctx, siteID, sessionID, name, r)
	l.audit(ctx, p, "agent.upload", Target{SiteID: siteID}, err, map[string]any{"session": sessionID, "name": u.Name, "size": u.Size})
	return u, err
}

// Uploads lists a session's files.
func (l *Layer) Uploads(ctx context.Context, p Principal, sessionID string) ([]Upload, error) {
	if !sessionAllowed(p, sessionID) {
		return nil, ErrDenied
	}
	return l.pub.Uploads(ctx, sessionID)
}

// PlaceUpload puts one of the session's files into its draft at path.
func (l *Layer) PlaceUpload(ctx context.Context, p Principal, t Target, uploadID, path string) (Change, error) {
	if err := l.allow(ctx, p, t, writeAccess); err != nil || p.Kind == KindMCP {
		if err == nil {
			err = ErrDenied
		}
		l.audit(ctx, p, "file.place_upload", t, err, map[string]any{"path": path, "upload": uploadID})
		return Change{}, err
	}
	u, err := l.pub.GetUpload(ctx, uploadID)
	if err != nil || u.SiteID != t.SiteID || p.Kind == KindAgent && u.SessionID != p.ID {
		return Change{}, publish.ErrUploadNotFound
	}
	kind := "created"
	if f, _, err := l.pub.OpenFileIn(ctx, t.pub(), path); err == nil {
		f.Close()
		kind = "changed"
	}
	fi, err := l.pub.PlaceUpload(actorCtx(ctx, p), t.pub(), u, path)
	l.audit(ctx, p, "file.place_upload", t, err, map[string]any{"path": path, "upload": uploadID})
	if err != nil {
		return Change{}, err
	}
	return Change{Path: fi.Path, Kind: kind, Size: fi.Size}, nil
}

// ResizeImages makes images of a target at most o.MaxSide pixels on their longest side.
func (l *Layer) ResizeImages(ctx context.Context, p Principal, t Target, paths []string, o ImageOpts) ([]ImageResult, error) {
	if err := l.allow(ctx, p, t, writeAccess); err != nil || p.Kind == KindMCP {
		if err == nil {
			err = ErrDenied
		}
		l.audit(ctx, p, "images.resize", t, err, map[string]any{"count": len(paths)})
		return nil, err
	}
	if len(paths) == 0 || len(paths) > MaxResizeImages {
		return nil, &publish.Error{Code: "images.count", Params: map[string]any{"max": MaxResizeImages}}
	}
	res, err := l.pub.ResizeImages(actorCtx(ctx, p), t.pub(), paths, o)
	l.audit(ctx, p, "images.resize", t, err, map[string]any{"count": len(paths), "max_side": o.MaxSide, "webp": o.WebP})
	return res, err
}

// MaxResizeImages bounds one ResizeImages call; the worker does one image at a time.
const MaxResizeImages = 50

// DeleteSessionData removes an agent session's open draft and its files (session delete).
func (l *Layer) DeleteSessionData(ctx context.Context, sessionID string) error {
	return l.pub.DeleteSessionData(ctx, sessionID)
}

// ListAll returns every file and empty folder of a target (the MCP list_files tool and the
// panel's file manager; the agent pages with List).
func (l *Layer) ListAll(ctx context.Context, p Principal, t Target) (publish.Listing, error) {
	if err := l.allow(ctx, p, t, readAccess); err != nil {
		return publish.Listing{}, err
	}
	return l.pub.ListFilesIn(ctx, t.pub())
}

// ReadText returns a whole text file as the editor opens it (at most publish.MaxEditableBytes).
func (l *Layer) ReadText(ctx context.Context, p Principal, t Target, path string) (string, Entry, error) {
	if err := l.allow(ctx, p, t, readAccess); err != nil {
		return "", Entry{}, err
	}
	return l.pub.ReadTextIn(ctx, t.pub(), path)
}

// WriteIfMatch creates or replaces a text file only when ifMatch is its current ETag ("" to
// create a new file): a stale client never overwrites newer content.
func (l *Layer) WriteIfMatch(ctx context.Context, p Principal, t Target, path, ifMatch string, data []byte) (Entry, error) {
	if len(data) > publish.MaxEditableBytes {
		return Entry{}, &publish.Error{Code: "files.too_large"}
	}
	if err := l.allow(ctx, p, t, writeAccess); err != nil {
		l.audit(ctx, p, "file.write", t, err, map[string]any{"path": path})
		return Entry{}, err
	}
	fi, err := l.pub.WriteFileIn(actorCtx(ctx, p), t.pub(), path, ifMatch, data)
	l.audit(ctx, p, "file.write", t, err, map[string]any{"path": path})
	return fi, err
}

// MakeDir creates an empty folder.
func (l *Layer) MakeDir(ctx context.Context, p Principal, t Target, dir string) error {
	if err := l.allow(ctx, p, t, writeAccess); err != nil {
		l.audit(ctx, p, "file.mkdir", t, err, map[string]any{"path": dir})
		return err
	}
	err := l.pub.MakeDirIn(actorCtx(ctx, p), t.pub(), dir)
	l.audit(ctx, p, "file.mkdir", t, err, map[string]any{"path": dir})
	return err
}

// DraftUpdate is what UpdateDraft did.
type DraftUpdate = publish.DraftUpdate

// UpdateDraft moves a draft onto the current live release; files both changed are listed and
// keep the live version (publish.UpdateDraftFromLive).
func (l *Layer) UpdateDraft(ctx context.Context, p Principal, draftID string) (DraftUpdate, error) {
	d, err := l.draftFor(ctx, p, draftID)
	if err != nil {
		return DraftUpdate{}, err
	}
	up, err := l.pub.UpdateDraftFromLive(ctx, d.SiteID, draftID)
	l.audit(ctx, p, "draft.update", Target{SiteID: d.SiteID, DraftID: draftID}, err, map[string]any{"from": d.BaseGeneration, "to": up.Base, "conflicts": len(up.Conflicts)})
	return up, err
}

// Edit replaces an exact piece of text in a text file: old must appear exactly once, or every
// occurrence is replaced when all is set. Only the change travels, so a small edit in a large
// page costs little and cannot touch the rest of it. A file with Windows line ends matches text
// given with plain ones.
func (l *Layer) Edit(ctx context.Context, p Principal, t Target, path, old, repl string, all bool) (Change, int, error) {
	if err := l.allow(ctx, p, t, writeAccess); err != nil {
		l.audit(ctx, p, "file.write", t, err, map[string]any{"path": path, "edit": true})
		return Change{}, 0, err
	}
	if old == "" {
		return Change{}, 0, &publish.Error{Code: "edit.empty"}
	}
	text, fi, err := l.pub.ReadTextIn(ctx, t.pub(), path)
	if err != nil {
		return Change{}, 0, err
	}
	n := strings.Count(text, old)
	if n == 0 && strings.Contains(text, "\r\n") && !strings.Contains(old, "\r\n") {
		old, repl = strings.ReplaceAll(old, "\n", "\r\n"), strings.ReplaceAll(repl, "\n", "\r\n")
		n = strings.Count(text, old)
	}
	switch {
	case n == 0:
		return Change{}, 0, &publish.Error{Code: "edit.not_found"}
	case n > 1 && !all:
		return Change{}, 0, &publish.Error{Code: "edit.ambiguous", Params: map[string]any{"count": n}}
	}
	if !all {
		n = 1
	}
	next := strings.Replace(text, old, repl, n)
	if len(next) > publish.MaxEditableBytes {
		return Change{}, 0, &publish.Error{Code: "files.too_large"}
	}
	nf, err := l.pub.WriteFileIn(actorCtx(ctx, p), t.pub(), path, fi.ETag, []byte(next))
	l.audit(ctx, p, "file.write", t, err, map[string]any{"path": path, "edit": true, "replacements": n})
	if err != nil {
		return Change{}, 0, err
	}
	return Change{Path: nf.Path, Kind: "changed", Size: nf.Size}, n, nil
}
