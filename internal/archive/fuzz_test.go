package archive

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

func zipBytesForFuzz(t testing.TB, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// FuzzInspect checks that arbitrary archive bytes never panic or escape the validator's
// invariants: Inspect returns an error or a plan whose files are safe publishable paths,
// and streaming a planned file stays within the plan's limits.
func FuzzInspect(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("not a zip"))
	f.Add(zipBytesForFuzz(f, entry{"index.html", page, 0}))
	f.Add(zipBytesForFuzz(f, entry{"site/index.html", page, 0}, entry{"site/css/a.css", []byte("a{}"), 0}))
	f.Add(zipBytesForFuzz(f, entry{"index.html", page, 0}, entry{"../evil.html", page, 0}))
	f.Add(zipBytesForFuzz(f, entry{"index.html", page, 0}, entry{"link.html", []byte("/etc/passwd"), fs.ModeSymlink | 0o777}))
	f.Add(zipBytesForFuzz(f, entry{"index.html", page, 0}, entry{"site/hakkimizda.asp", []byte("<% %>"), 0}))
	lim := Limits{MaxFiles: 100, MaxTotalBytes: 1 << 20, MaxFileBytes: 1 << 20, MaxRatio: 50, MaxDepth: 8}
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		plan, err := inspect(r.File, lim)
		if err != nil {
			if plan != nil {
				t.Fatalf("plan returned with error %v", err)
			}
			return
		}
		defer plan.Close()
		if len(plan.Files) == 0 {
			t.Fatal("accepted archive without publishable files")
		}
		for _, file := range plan.Files {
			p := file.URLPath
			if !strings.HasPrefix(p, "/") || strings.Contains(p, "..") || strings.ContainsAny(p, "\\\x00") {
				t.Fatalf("unsafe planned path %q", p)
			}
			if ok, reason := policy.Publishable(p); !ok {
				t.Fatalf("planned unpublishable path %q (%s)", p, reason)
			}
			rc, err := plan.Open(file)
			if err != nil {
				// Malformed compressed data is reported when the file is opened/streamed.
				continue
			}
			n, rerr := io.Copy(io.Discard, io.LimitReader(rc, lim.MaxFileBytes+1))
			rc.Close()
			if n > lim.MaxFileBytes {
				t.Fatalf("streamed %d bytes past limit for %q", n, p)
			}
			if rerr != nil && !strings.HasPrefix(code(rerr), "archive.") {
				t.Fatalf("unexpected streaming error for %q: %v", p, rerr)
			}
		}
	})
}
