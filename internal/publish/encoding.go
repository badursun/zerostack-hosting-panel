package publish

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/textenc"
)

// typeOfObject returns the stored Content-Type of an object: the base type for its path plus
// the detected charset for text files. The bytes are only read, never changed.
func (p *Publisher) typeOfObject(site, urlPath, hash string) string {
	base := policy.MIMEType(urlPath)
	if base == "" {
		base = "application/octet-stream"
	}
	if !policy.IsTextType(base) {
		return base
	}
	f, err := os.Open(p.store.ObjectFile(site, hash))
	if err != nil {
		return base
	}
	defer f.Close()
	info, err := textenc.Inspect(urlPath, f)
	if err != nil || info.Charset == "" {
		return base
	}
	return textenc.WithCharset(base, info.Charset)
}

// refreshTypes updates the stored Content-Type of text entries in files using the object
// bytes. Entries whose type is unchanged keep their pointer; changed ones are cloned.
func (p *Publisher) refreshTypes(site string, files map[string]*content.Entry) bool {
	changed := false
	for path, e := range files {
		base := policy.MIMEType(path)
		if base == "" || !policy.IsTextType(base) {
			continue
		}
		typ := p.typeOfObject(site, path, e.SHA256)
		if typ != e.Type {
			ne := *e
			ne.Type = typ
			files[path] = &ne
			changed = true
		}
	}
	return changed
}

// MigrateEncodings gives sites published before encoding detection the right Content-Type
// without a new upload: each site whose current index still has old types gets one new
// generation with the same files, bytes and derivatives. It returns how many sites changed and
// is safe to run more than once. A site that cannot be changed does not hold up the others.
func (p *Publisher) MigrateEncodings(ctx context.Context) (int, error) {
	rows, err := p.db.W.QueryContext(ctx, `SELECT id FROM sites WHERE deleted_at IS NULL AND current_generation > 0 ORDER BY id`)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	updated := 0
	var failed []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return updated, err
		}
		ok, err := p.migrateSiteEncodings(ctx, id)
		if err != nil {
			failed = append(failed, fmt.Errorf("site %s: %w", id, err))
		}
		if ok {
			updated++
		}
	}
	return updated, errors.Join(failed...)
}

func (p *Publisher) migrateSiteEncodings(ctx context.Context, id string) (bool, error) {
	unlock := p.lock(id)
	defer unlock()
	ix, gen, err := p.CurrentIndex(ctx, id)
	if err != nil || ix == nil {
		return false, err
	}
	files := maps.Clone(ix.Files)
	if !p.refreshTypes(id, files) {
		return false, nil
	}
	redirects := ix.Redirects
	_, err = p.commit(ctx, id, gen, change{files: files, dirs: ix.Dirs, redirects: &redirects, reason: "encoding", source: "encoding"})
	return err == nil, err
}
