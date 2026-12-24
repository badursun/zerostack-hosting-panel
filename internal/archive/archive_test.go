package archive

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name string
	data []byte
	mode fs.FileMode
}

func writeZip(t *testing.T, entries ...entry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "site.zip")
	f, _ := os.Create(p)
	w := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(e.data)
	}
	w.Close()
	f.Close()
	return p
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return "other:" + err.Error()
}

var page = []byte("<!doctype html><title>x</title>")

func TestValidArchiveWithWrapperAndSkips(t *testing.T) {
	p := writeZip(t,
		entry{"site/", nil, fs.ModeDir | 0o755},
		entry{"site/index.html", page, 0},
		entry{"site/css/a.css", []byte("body{}"), 0},
		entry{"site/hakkimizda.asp", []byte("<% x %>"), 0},
		entry{"site/web.config", []byte("<x/>"), 0},
		entry{"site/.DS_Store", []byte{0}, 0},
		entry{"site/img/Logo.PNG", []byte{1, 2, 3}, 0},
	)
	plan, err := Inspect(p, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if plan.Root != "site" {
		t.Fatalf("wrapper not stripped: %q", plan.Root)
	}
	var paths []string
	for _, f := range plan.Files {
		paths = append(paths, f.URLPath)
	}
	if strings.Join(paths, ",") != "/css/a.css,/img/Logo.PNG,/index.html" {
		t.Fatalf("files: %v", paths)
	}
	if plan.SkippedCount() != 3 || plan.Skipped["server_side"][0] != "/hakkimizda.asp" {
		t.Fatalf("skipped: %v", plan.Skipped)
	}
	rc, _ := plan.Open(plan.Files[2])
	b, _ := io.ReadAll(rc)
	if !bytes.Equal(b, page) {
		t.Fatal("content")
	}
}

func TestRejectedArchives(t *testing.T) {
	zeros := make([]byte, 64<<20) // compresses ~1000:1
	cases := map[string]struct {
		entries []entry
		want    string
	}{
		"traversal":     {[]entry{{"index.html", page, 0}, {"../evil.html", page, 0}}, "archive.traversal"},
		"nested trav":   {[]entry{{"index.html", page, 0}, {"a/../../evil.html", page, 0}}, "archive.traversal"},
		"absolute":      {[]entry{{"index.html", page, 0}, {"/etc/passwd.html", page, 0}}, "archive.traversal"},
		"backslash":     {[]entry{{"index.html", page, 0}, {`..\evil.html`, page, 0}}, "archive.traversal"},
		"drive":         {[]entry{{"index.html", page, 0}, {"C:/x.html", page, 0}}, "archive.traversal"},
		"symlink":       {[]entry{{"index.html", page, 0}, {"link.html", []byte("/etc/passwd"), fs.ModeSymlink | 0o777}}, "archive.symlink"},
		"device":        {[]entry{{"index.html", page, 0}, {"dev.html", nil, fs.ModeDevice | 0o644}}, "archive.special_file"},
		"fifo":          {[]entry{{"index.html", page, 0}, {"pipe.html", nil, fs.ModeNamedPipe | 0o644}}, "archive.special_file"},
		"duplicate":     {[]entry{{"index.html", page, 0}, {"index.html", page, 0}}, "archive.duplicate"},
		"case conflict": {[]entry{{"index.html", page, 0}, {"About.html", page, 0}, {"about.html", page, 0}}, "archive.case_conflict"},
		"no index":      {[]entry{{"home.html", page, 0}}, "archive.no_index"},
		"index blocked": {[]entry{{"index.asp", page, 0}}, "archive.no_index"},
		"empty":         {[]entry{{"dir/", nil, fs.ModeDir}}, "archive.empty"},
		"bomb":          {[]entry{{"index.html", page, 0}, {"big.txt", zeros, 0}}, "archive.ratio"},
		"bad encoding":  {[]entry{{"index.html", page, 0}, {"\xff\xfe.html", page, 0}}, "archive.name_encoding"},
		"question mark": {[]entry{{"index.html", page, 0}, {"a?b.html", page, 0}}, "archive.invalid_name"},
		"hash":          {[]entry{{"index.html", page, 0}, {"a#b.html", page, 0}}, "archive.invalid_name"},
		"dir question":  {[]entry{{"index.html", page, 0}, {"a?b/c.html", page, 0}}, "archive.invalid_name"},
		"control char":  {[]entry{{"index.html", page, 0}, {"a\nb.html", page, 0}}, "archive.traversal"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Inspect(writeZip(t, c.entries...), DefaultLimits)
			if code(err) != c.want {
				t.Fatalf("got %q, want %q", code(err), c.want)
			}
		})
	}
}

func TestInvalidNameReportsEntry(t *testing.T) {
	_, err := Inspect(writeZip(t, entry{"index.html", page, 0}, entry{"photos/a?b.html", page, 0}), DefaultLimits)
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != "archive.invalid_name" || ae.Entry != "photos/a?b.html" {
		t.Fatalf("want archive.invalid_name naming the entry, got %#v (%v)", ae, err)
	}
	if !strings.Contains(err.Error(), "photos/a?b.html") {
		t.Fatalf("error does not name the file: %v", err)
	}
}

func TestLimits(t *testing.T) {
	lim := DefaultLimits
	lim.MaxFiles = 3
	if _, err := Inspect(writeZip(t, entry{"index.html", page, 0}, entry{"a.css", nil, 0}, entry{"b.css", nil, 0}, entry{"c.css", nil, 0}), lim); code(err) != "archive.too_many_files" {
		t.Fatalf("file count: %v", err)
	}
	lim = DefaultLimits
	lim.MaxTotalBytes = 100
	if _, err := Inspect(writeZip(t, entry{"index.html", bytes.Repeat([]byte("x"), 101), 0}), lim); code(err) != "archive.too_large" {
		t.Fatalf("total size: %v", err)
	}
	lim = DefaultLimits
	lim.MaxDepth = 2
	if _, err := Inspect(writeZip(t, entry{"index.html", page, 0}, entry{"a/b/c/d.html", page, 0}), lim); code(err) != "archive.too_deep" {
		t.Fatalf("depth: %v", err)
	}
	p := filepath.Join(t.TempDir(), "garbage.zip")
	os.WriteFile(p, []byte("not a zip"), 0o644)
	if _, err := Inspect(p, DefaultLimits); code(err) != "archive.invalid" {
		t.Fatalf("garbage: %v", err)
	}
}

// A header that understates the uncompressed size must be caught while streaming.
func TestLyingHeaderIsCaughtWhileStreaming(t *testing.T) {
	real := bytes.Repeat([]byte("abcdefgh"), 1<<15) // 256 KiB
	var comp bytes.Buffer
	fw, _ := flate.NewWriter(&comp, flate.BestCompression)
	fw.Write(real)
	fw.Close()

	p := filepath.Join(t.TempDir(), "lie.zip")
	f, _ := os.Create(p)
	w := zip.NewWriter(f)
	iw, _ := w.Create("index.html")
	iw.Write(page)
	h := &zip.FileHeader{Name: "data.txt", Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(real),
		CompressedSize64: uint64(comp.Len()), UncompressedSize64: 1000}
	rw, _ := w.CreateRaw(h)
	rw.Write(comp.Bytes())
	w.Close()
	f.Close()

	plan, err := Inspect(p, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	for _, file := range plan.Files {
		if file.URLPath != "/data.txt" {
			continue
		}
		rc, _ := plan.Open(file)
		n, err := io.Copy(io.Discard, rc)
		if code(err) != "archive.size_mismatch" || n > 1000 {
			t.Fatalf("read %d bytes, err %v", n, err)
		}
		return
	}
	t.Fatal("data.txt not planned")
}

// Finder's "Compress" adds a __MACOSX/ folder next to the wrapper; it must not prevent stripping.
func TestMacOSWrapperIsStripped(t *testing.T) {
	p := writeZip(t,
		entry{"site/index.html", page, 0},
		entry{"site/css/a.css", []byte("a{}"), 0},
		entry{"__MACOSX/site/._index.html", []byte{0}, 0},
		entry{".DS_Store", []byte{0}, 0},
	)
	plan, err := Inspect(p, DefaultLimits)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	defer plan.Close()
	if plan.Root != "site" {
		t.Fatalf("wrapper not stripped: %q", plan.Root)
	}
	var got []string
	for _, f := range plan.Files {
		got = append(got, f.URLPath)
	}
	if strings.Join(got, ",") != "/css/a.css,/index.html" {
		t.Fatalf("files: %v", got)
	}
	if plan.SkippedCount() != 2 {
		t.Fatalf("skipped: %v", plan.Skipped)
	}
}

// A sibling that only shares the wrapper's name prefix must not be cut into a broken path.
func TestWrapperPrefixSibling(t *testing.T) {
	p := writeZip(t,
		entry{"site/index.html", page, 0},
		entry{"site2/.DS_Store", []byte{0}, 0},
	)
	plan, err := Inspect(p, DefaultLimits)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	defer plan.Close()
	if plan.Root != "site" || strings.Join(plan.Skipped["system"], ",") != "/site2/.DS_Store" {
		t.Fatalf("root %q skipped %v", plan.Root, plan.Skipped)
	}
}

// Folder entries count too, and the count is checked before the ZIP reader loads the whole
// central directory (an upload of empty folder entries must not fill the memory).
func TestFolderEntriesAreCountedBeforeOpening(t *testing.T) {
	for _, n := range []int{50, 70_000} { // 70,000 entries need the ZIP64 end record
		p := filepath.Join(t.TempDir(), "folders.zip")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		if fw, err := w.Create("index.html"); err == nil {
			fw.Write(page)
		}
		for i := 0; i < n; i++ {
			if _, err := w.Create(fmt.Sprintf("d%d/", i)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		f.Close()
		lim := DefaultLimits
		lim.MaxEntries = n / 2
		if err := checkEntryCount(p, lim); code(err) != "archive.too_many_files" {
			t.Fatalf("%d entries, before opening: %v", n, err)
		}
		if _, err := Inspect(p, lim); code(err) != "archive.too_many_files" {
			t.Fatalf("%d entries: %v", n, err)
		}
		lim.MaxEntries = n + 1
		if _, err := Inspect(p, lim); err != nil {
			t.Fatalf("%d entries within the limit: %v", n, err)
		}
	}
}
