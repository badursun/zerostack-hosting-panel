package content

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/andybalholm/brotli"

	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/textenc"
)

// Store writes to the content store. Only the control process uses it; origin only reads.
type Store struct {
	Root string
	// SyncObserver, when non-nil, is called after an object file's own fsync. It is nil in
	// production; tests use it to verify that all files are durable before the directory sync.
	SyncObserver func(kind, target string)
	// FileSync, when non-nil, replaces the temporary file's fsync call. It is nil in
	// production; tests use it to inject sync failures.
	FileSync func(*os.File) error
}

func (s Store) abs(rel string) string { return filepath.Join(s.Root, filepath.FromSlash(rel)) }

// PutObject stores data as a content-addressed object of site and returns its hash.
// Existing objects are reused. The object's file and its directory entry are durable before
// it returns.
func (s Store) PutObject(site string, r io.Reader) (hash string, size int64, err error) {
	hash, size, created, err := s.putObject(site, r)
	if err != nil {
		return "", 0, err
	}
	if created {
		if err := s.SyncObjects(site); err != nil {
			return "", 0, err
		}
	}
	return hash, size, nil
}

// PutObjectStage writes an object and fsyncs its file, but not the objects directory. A batch
// caller (publication ingest) must call SyncObjects once after all its PutObjectStage calls
// and before an index or manifest refers to any of them.
func (s Store) PutObjectStage(site string, r io.Reader) (hash string, size int64, err error) {
	hash, size, _, err = s.putObject(site, r)
	return hash, size, err
}

func (s Store) putObject(site string, r io.Reader) (hash string, size int64, created bool, err error) {
	if !ValidSiteID(site) {
		return "", 0, false, fmt.Errorf("invalid site id %q", site)
	}
	dir := s.abs(SiteDir(site) + "/objects")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, false, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", 0, false, err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		return "", 0, false, err
	}
	hash = hex.EncodeToString(h.Sum(nil))
	final := filepath.Join(dir, hash)
	if _, statErr := os.Stat(final); statErr == nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return hash, size, false, nil
	}
	if err = tmp.Chmod(0o644); err != nil {
		return "", 0, false, err
	}
	syncFile := func() error { return tmp.Sync() }
	if s.FileSync != nil {
		syncFile = func() error { return s.FileSync(tmp) }
	}
	if err = syncFile(); err != nil {
		return "", 0, false, err
	}
	if s.SyncObserver != nil {
		s.SyncObserver("file", final)
	}
	if err = tmp.Close(); err != nil {
		return "", 0, false, err
	}
	if err = os.Rename(tmp.Name(), final); err != nil {
		return "", 0, false, err
	}
	return hash, size, true, nil
}

// SyncObjects fsyncs a site's objects directory once after a batch of PutObjectStage calls.
func (s Store) SyncObjects(site string) error {
	if !ValidSiteID(site) {
		return fmt.Errorf("invalid site id %q", site)
	}
	err := fsutil.SyncDir(s.abs(SiteDir(site) + "/objects"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// PutDerived stores a precompressed representation of an object.
func (s Store) PutDerived(site, hash, enc string, data []byte) error {
	if err := s.PutDerivedStage(site, hash, enc, data); err != nil {
		return err
	}
	return s.SyncDerived(site)
}

// PutDerivedStage writes a derived representation and fsyncs its file without fsyncing the
// derived directory; SyncDerived does that once for a batch.
func (s Store) PutDerivedStage(site, hash, enc string, data []byte) error {
	if !ValidSiteID(site) || !ValidHash(hash) {
		return errors.New("invalid site or hash")
	}
	if _, ok := DerivedSuffix[enc]; !ok {
		return fmt.Errorf("unknown encoding %q", enc)
	}
	dir := s.abs(SiteDir(site) + "/derived")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomicNoDirSync(s.abs(DerivedPath(site, hash, enc)), data, 0o644)
}

// SyncDerived fsyncs a site's derived directory once after PutDerivedStage calls.
func (s Store) SyncDerived(site string) error {
	if !ValidSiteID(site) {
		return fmt.Errorf("invalid site id %q", site)
	}
	err := fsutil.SyncDir(s.abs(SiteDir(site) + "/derived"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// WriteIndex validates and writes an index generation. Generations are immutable: an existing
// file is never overwritten.
func (s Store) WriteIndex(ix *Index) error {
	if err := ix.Validate(ix.Site, ix.Generation); err != nil {
		return err
	}
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	p := s.abs(IndexPath(ix.Site, ix.Generation))
	if _, err := os.Stat(p); err == nil {
		return fmt.Errorf("index %s/%d already exists", ix.Site, ix.Generation)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, b, 0o644)
}

// WriteDraft writes a draft's index, replacing the one before. Its Generation is the base
// generation the draft started from.
func (s Store) WriteDraft(ix *Index, draft string) error {
	if !ValidDraftID(draft) {
		return fmt.Errorf("invalid draft id %q", draft)
	}
	if err := ix.Validate(ix.Site, ix.Generation); err != nil {
		return err
	}
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	p := s.abs(DraftPath(ix.Site, draft))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, b, 0o644)
}

// ReadDraft reads a draft's index.
func (s Store) ReadDraft(site, draft string, base int64) (*Index, error) {
	if !ValidDraftID(draft) {
		return nil, fmt.Errorf("invalid draft id %q", draft)
	}
	b, err := os.ReadFile(s.abs(DraftPath(site, draft)))
	if err != nil {
		return nil, err
	}
	return ParseIndex(b, site, base)
}

// RemoveDraft deletes a draft's index; its objects go with the next garbage collection.
func (s Store) RemoveDraft(site, draft string) error {
	if !ValidDraftID(draft) {
		return fmt.Errorf("invalid draft id %q", draft)
	}
	if err := os.Remove(s.abs(DraftPath(site, draft))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Compress produces brotli and gzip derivatives for data at the given brotli quality and
// returns only those that are at least 5% smaller than the source.
func Compress(data []byte, brotliQuality int) map[string][]byte {
	out := map[string][]byte{}
	var br bytes.Buffer
	bw := brotli.NewWriterLevel(&br, brotliQuality)
	bw.Write(data)
	bw.Close()
	var gz bytes.Buffer
	gw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	gw.Write(data)
	gw.Close()
	limit := len(data) - len(data)/20
	if br.Len() < limit {
		out[EncBrotli] = br.Bytes()
	}
	if gz.Len() < limit {
		out[EncGzip] = gz.Bytes()
	}
	return out
}

// MaxCompressSize is the largest file that is precompressed (larger text files are rare and
// would hold a worker for long).
const MaxCompressSize = 32 << 20

// Derive makes sure the precompressed representations of an object exist and returns their
// sizes. Existing derivatives (same content in an earlier generation) are reused.
func (s Store) Derive(site, hash, contentType string, size int64, brotliQuality int) (map[string]int64, error) {
	return s.derive(site, hash, contentType, size, brotliQuality, false)
}

// DeriveStaged is Derive without fsyncing the derived directory per file; a batch caller calls
// SyncDerived once after all DeriveStaged calls.
func (s Store) DeriveStaged(site, hash, contentType string, size int64, brotliQuality int) (map[string]int64, error) {
	return s.derive(site, hash, contentType, size, brotliQuality, true)
}

func (s Store) derive(site, hash, contentType string, size int64, brotliQuality int, staged bool) (map[string]int64, error) {
	if !policy.Compressible(contentType) || size < policy.MinCompressSize || size > MaxCompressSize {
		return nil, nil
	}
	out := map[string]int64{}
	for enc := range DerivedSuffix {
		if st, err := os.Stat(s.abs(DerivedPath(site, hash, enc))); err == nil && st.Mode().IsRegular() {
			out[enc] = st.Size()
		}
	}
	if len(out) == len(DerivedSuffix) {
		return out, nil
	}
	data, err := os.ReadFile(s.abs(ObjectPath(site, hash)))
	if err != nil {
		return nil, err
	}
	out = map[string]int64{}
	for enc, b := range Compress(data, brotliQuality) {
		var werr error
		if staged {
			werr = s.PutDerivedStage(site, hash, enc, b)
		} else {
			werr = s.PutDerived(site, hash, enc, b)
		}
		if werr != nil {
			return nil, werr
		}
		out[enc] = int64(len(b))
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// DeriveForce recompresses an object at the given brotli quality and gzip 9, overwriting
// existing derivatives (used by the Optimize action at brotli 11). It returns the new
// derivative sizes, or nil when the file is not worth compressing.
func (s Store) DeriveForce(site, hash, contentType string, size int64, brotliQuality int) (map[string]int64, error) {
	if !policy.Compressible(contentType) || size < policy.MinCompressSize || size > MaxCompressSize {
		return nil, nil
	}
	data, err := os.ReadFile(s.abs(ObjectPath(site, hash)))
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for enc, b := range Compress(data, brotliQuality) {
		if err := s.PutDerived(site, hash, enc, b); err != nil {
			return nil, err
		}
		out[enc] = int64(len(b))
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// ObjectFile returns the absolute path of an object (control-plane use only).
func (s Store) ObjectFile(site, hash string) string { return s.abs(ObjectPath(site, hash)) }

// SiteRoot returns the absolute directory of a site.
func (s Store) SiteRoot(site string) string { return s.abs(SiteDir(site)) }

// AddFile is a convenience used by tests and simple publishers: it stores data as path in ix,
// with policy-derived type and cache class, and precompresses it when worthwhile.
func (s Store) AddFile(ix *Index, urlPath string, data []byte, mtime time.Time) error {
	typ := policy.MIMEType(urlPath)
	if typ == "" {
		typ = "application/octet-stream"
	}
	if policy.IsTextType(typ) {
		typ = textenc.WithCharset(typ, textenc.InspectBytes(urlPath, data).Charset)
	}
	hash, size, err := s.PutObject(ix.Site, bytes.NewReader(data))
	if err != nil {
		return err
	}
	e := &Entry{SHA256: hash, Size: size, MTime: mtime.UTC().Truncate(time.Second), Type: typ, Cache: policy.CacheClass(urlPath)}
	if policy.Compressible(typ) && len(data) >= policy.MinCompressSize {
		for enc, b := range Compress(data, 9) {
			if err := s.PutDerived(ix.Site, hash, enc, b); err != nil {
				return err
			}
			if e.Enc == nil {
				e.Enc = map[string]int64{}
			}
			e.Enc[enc] = int64(len(b))
		}
	}
	if ix.Files == nil {
		ix.Files = map[string]*Entry{}
	}
	ix.Files[urlPath] = e
	return nil
}
