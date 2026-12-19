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
type Store struct{ Root string }

func (s Store) abs(rel string) string { return filepath.Join(s.Root, filepath.FromSlash(rel)) }

// PutObject stores data as a content-addressed object of site and returns its hash.
// Existing objects are reused.
func (s Store) PutObject(site string, r io.Reader) (hash string, size int64, err error) {
	if !ValidSiteID(site) {
		return "", 0, fmt.Errorf("invalid site id %q", site)
	}
	dir := s.abs(SiteDir(site) + "/objects")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", 0, err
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
		return "", 0, err
	}
	hash = hex.EncodeToString(h.Sum(nil))
	final := filepath.Join(dir, hash)
	if _, statErr := os.Stat(final); statErr == nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return hash, size, nil
	}
	if err = tmp.Chmod(0o644); err != nil {
		return "", 0, err
	}
	if err = tmp.Sync(); err != nil {
		return "", 0, err
	}
	if err = tmp.Close(); err != nil {
		return "", 0, err
	}
	if err = os.Rename(tmp.Name(), final); err != nil {
		return "", 0, err
	}
	return hash, size, fsutil.SyncDir(dir)
}

// PutDerived stores a precompressed representation of an object.
func (s Store) PutDerived(site, hash, enc string, data []byte) error {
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
	return fsutil.WriteFileAtomic(s.abs(DerivedPath(site, hash, enc)), data, 0o644)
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
