package publish

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/transform"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

func encBytes(t *testing.T, label, text string) []byte {
	t.Helper()
	e, _ := charset.Lookup(label)
	if e == nil {
		t.Fatalf("no encoding %q", label)
	}
	b, _, err := transform.Bytes(e.NewEncoder(), []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func zipFiles(t *testing.T, files map[string][]byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "site.zip")
	out, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(out)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTextFilesGetTheirEncodingInTheHeader(t *testing.T) {
	f := newFx(t)
	utf16 := encBytes(t, "utf-16le", `<html><body>ğüş hello</body></html>`)
	files := map[string][]byte{
		"index.html": []byte(`<!doctype html><html><head><meta charset="utf-8"></head><body>ok</body></html>`),
		"tr.html":    encBytes(t, "windows-1254", `<html><head><meta charset="windows-1254"></head><body>Merhaba dünya! İİşşÜüÖöÇçĞğ</body></html>`),
		"fr.html":    encBytes(t, "windows-1252", `<html><head><meta http-equiv="Content-Type" content="text/html; charset=ISO-8859-1"></head><body>Café déjà vu — €</body></html>`),
		"jp.html":    encBytes(t, "shift_jis", `<html><head><meta charset="Shift_JIS"></head><body>こんにちは世界</body></html>`),
		"cn.html":    encBytes(t, "gbk", `<html><head><meta charset="gbk"></head><body>你好，世界</body></html>`),
		"kr.html":    encBytes(t, "euc-kr", `<html><head><meta charset="euc-kr"></head><body>안녕하세요 세계</body></html>`),
		"ru.html":    encBytes(t, "koi8-r", `<html><head><meta charset="koi8-r"></head><body>Привет, мир</body></html>`),
		"gr.html":    encBytes(t, "iso-8859-7", `<html><head><meta charset="iso-8859-7"></head><body>Καλημέρα κόσμε</body></html>`),
		"u16.html":   append([]byte{0xFF, 0xFE}, utf16...),
		"wrong.html": encBytes(t, "windows-1254", `<html><head><meta charset="utf-8"></head><body>ğüş</body></html>`),
		"bare.html":  encBytes(t, "windows-1254", `<html><head><title>eski</title></head><body>ğüş</body></html>`),
		"ok.css":     []byte(`body { color: black; }`),
		"tr.css":     encBytes(t, "windows-1254", `@charset "windows-1254"; body { content: "ğüş"; }`),
		"bare.css":   encBytes(t, "windows-1254", `body { content: "ğüş"; }`),
		"app.js":     encBytes(t, "windows-1254", `var s = "ğüş";`),
		"note.txt":   []byte("merhaba dünya ğüş"),
		"old.txt":    encBytes(t, "windows-1254", "eski metin ğüş"),
		"data.csv":   encBytes(t, "windows-1252", "name;city\ncafé;paris\n"),
		"feed.xml":   encBytes(t, "shift_jis", `<?xml version="1.0" encoding="Shift_JIS"?><urlset><loc>日本</loc></urlset>`),
		"logo.svg":   encBytes(t, "windows-1254", `<?xml version="1.0" encoding="windows-1254"?><svg><text>ğüş</text></svg>`),
	}
	site, _, err := f.p.Create(context.Background(), CreateInput{Name: "Enc", Domain: "enc.example.com", ExpiresOn: "2030-01-01", ZipPath: zipFiles(t, files)})
	if err != nil {
		t.Fatal(err)
	}
	_ = site
	want := map[string]string{
		"/tr.html":    "text/html; charset=windows-1254",
		"/fr.html":    "text/html; charset=windows-1252",
		"/jp.html":    "text/html; charset=shift_jis",
		"/cn.html":    "text/html; charset=gbk",
		"/kr.html":    "text/html; charset=euc-kr",
		"/ru.html":    "text/html; charset=koi8-r",
		"/gr.html":    "text/html; charset=iso-8859-7",
		"/u16.html":   "text/html; charset=utf-16le",
		"/wrong.html": "text/html; charset=utf-8",
		"/bare.html":  "text/html",
		"/ok.css":     "text/css; charset=utf-8",
		"/tr.css":     "text/css; charset=windows-1254",
		"/bare.css":   "text/css",
		"/app.js":     "text/javascript",
		"/note.txt":   "text/plain; charset=utf-8",
		"/old.txt":    "text/plain",
		"/data.csv":   "text/csv",
		"/feed.xml":   "application/xml; charset=shift_jis",
		"/logo.svg":   "image/svg+xml; charset=windows-1254",
	}
	for p, typ := range want {
		rec := f.get("enc.example.com", p)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", p, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != typ {
			t.Errorf("%s: Content-Type %q, want %q", p, got, typ)
		}
		// Bytes are never changed.
		if !bytes.Equal(rec.Body.Bytes(), files[strings.TrimPrefix(p, "/")]) {
			t.Errorf("%s: body bytes changed", p)
		}
	}
}

func TestEditorKeepsEncodingAndRefusesMissingLetter(t *testing.T) {
	ctx := context.Background()
	f := newFx(t)
	original := `<html><head><meta charset="windows-1254"></head><body>Merhaba dünya! ğüş</body></html>`
	u16text := `<html><body>Merhaba ğüş</body></html>`
	files := map[string][]byte{
		"index.html": []byte(`<!doctype html><html><body>ok</body></html>`),
		"tr.html":    encBytes(t, "windows-1254", original),
		"bom.html":   append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<html><body>hello</body></html>`)...),
		"u16.html":   append([]byte{0xFF, 0xFE}, encBytes(t, "utf-16le", u16text)...),
	}
	site, _, err := f.p.Create(ctx, CreateInput{Name: "Edit", Domain: "edit.example.com", ExpiresOn: "2030-01-01", ZipPath: zipFiles(t, files)})
	if err != nil {
		t.Fatal(err)
	}
	text, fi, err := f.p.ReadText(ctx, site.ID, "/tr.html")
	if err != nil || text != original {
		t.Fatalf("read tr.html: %q %v", text, err)
	}
	edited := strings.Replace(original, "Merhaba", "Selam", 1)
	fi2, err := f.p.WriteFile(ctx, site.ID, "/tr.html", fi.ETag, []byte(edited))
	if err != nil {
		t.Fatal(err)
	}
	if fi2.Type != "text/html; charset=windows-1254" {
		t.Fatalf("saved type %q", fi2.Type)
	}
	rec := f.get("edit.example.com", "/tr.html")
	if rec.Header().Get("Content-Type") != "text/html; charset=windows-1254" {
		t.Fatalf("header %q", rec.Header().Get("Content-Type"))
	}
	if !bytes.Equal(rec.Body.Bytes(), encBytes(t, "windows-1254", edited)) {
		t.Fatalf("saved bytes are not windows-1254: % x", rec.Body.Bytes())
	}
	// A letter that does not exist in windows-1254 is refused, nothing changes.
	_, err = f.p.WriteFile(ctx, site.ID, "/tr.html", fi2.ETag, []byte(edited+" 中文"))
	var pe *Error
	if !errorsAs(err, &pe) || pe.Code != "files.encoding_unrepresentable" || pe.Params["charset"] != "windows-1254" || pe.Params["character"] != "中" {
		t.Fatalf("unrepresentable error: %v", err)
	}
	if rec := f.get("edit.example.com", "/tr.html"); !bytes.Equal(rec.Body.Bytes(), encBytes(t, "windows-1254", edited)) {
		t.Fatal("refused save changed the file")
	}
	// UTF-8 BOM is preserved across an edit.
	text, fi, err = f.p.ReadText(ctx, site.ID, "/bom.html")
	if err != nil || strings.HasPrefix(text, "\uFEFF") {
		t.Fatalf("bom read: %q %v", text, err)
	}
	if _, err := f.p.WriteFile(ctx, site.ID, "/bom.html", fi.ETag, []byte(strings.Replace(text, "hello", "hi", 1))); err != nil {
		t.Fatal(err)
	}
	rec = f.get("edit.example.com", "/bom.html")
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte{0xEF, 0xBB, 0xBF}) || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("utf-8 BOM lost or type wrong: %q % x", rec.Header().Get("Content-Type"), rec.Body.Bytes()[:min(8, rec.Body.Len())])
	}
	// UTF-16LE with BOM opens, edits and saves with its BOM and encoding.
	text, fi, err = f.p.ReadText(ctx, site.ID, "/u16.html")
	if err != nil || text != u16text {
		t.Fatalf("utf-16 read: %q %v", text, err)
	}
	edited16 := strings.Replace(text, "Merhaba", "Selam", 1)
	if _, err := f.p.WriteFile(ctx, site.ID, "/u16.html", fi.ETag, []byte(edited16)); err != nil {
		t.Fatal(err)
	}
	rec = f.get("edit.example.com", "/u16.html")
	want16 := append([]byte{0xFF, 0xFE}, encBytes(t, "utf-16le", edited16)...)
	if !bytes.Equal(rec.Body.Bytes(), want16) || rec.Header().Get("Content-Type") != "text/html; charset=utf-16le" {
		t.Fatalf("utf-16 save: type %q bytes % x", rec.Header().Get("Content-Type"), rec.Body.Bytes())
	}
}

func errorsAs(err error, target **Error) bool {
	if pe, ok := err.(*Error); ok {
		*target = pe
		return true
	}
	return false
}

func TestAnalysisNamesEncodingsAndWrongStatement(t *testing.T) {
	ctx := context.Background()
	f := newFx(t)
	files := map[string][]byte{
		"index.html": []byte(`<!doctype html><html><head><meta charset="utf-8"></head><body>ok</body></html>`),
		"tr.html":    encBytes(t, "windows-1254", `<html><head><meta charset="windows-1254"></head><body>ğüş</body></html>`),
		"wrong.html": encBytes(t, "windows-1254", `<html><head><meta charset="utf-8"></head><body>ğüş</body></html>`),
		"jp.css":     encBytes(t, "shift_jis", `@charset "Shift_JIS"; body { content: "日本"; }`),
	}
	site, _, err := f.p.Create(ctx, CreateInput{Name: "Analyze", Domain: "an.example.com", ExpiresOn: "2030-01-01", ZipPath: zipFiles(t, files)})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	enc := map[string]string{}
	for _, e := range a.Encodings {
		enc[e.Path] = e.Encoding
	}
	if enc["/tr.html"] != "windows-1254" || enc["/jp.css"] != "shift_jis" {
		t.Fatalf("encodings: %+v", a.Encodings)
	}
	if len(a.WrongCharset) != 1 || a.WrongCharset[0] != "/wrong.html" {
		t.Fatalf("wrong charset: %v", a.WrongCharset)
	}
}

func TestMigrateEncodingsUpdatesOldSitesOnce(t *testing.T) {
	ctx := context.Background()
	f := newFx(t)
	files := map[string][]byte{
		"index.html": []byte(`<!doctype html><html><head><meta charset="utf-8"></head><body>ok</body></html>`),
		"tr.html":    encBytes(t, "windows-1254", `<html><head><meta charset="windows-1254"></head><body>ğüş</body></html>`),
	}
	site, _, err := f.p.Create(ctx, CreateInput{Name: "Old", Domain: "old.example.com", ExpiresOn: "2030-01-01", ZipPath: zipFiles(t, files)})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an index from before encoding detection: old default types.
	ix, gen, err := f.p.CurrentIndex(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	for p, e := range ix.Files {
		switch {
		case strings.HasSuffix(p, ".html"):
			e.Type = "text/html; charset=utf-8"
		case strings.HasSuffix(p, ".svg"):
			e.Type = "image/svg+xml"
		}
	}
	beforeFP := Fingerprint(ix.Files)
	raw, _ := json.Marshal(ix)
	if err := os.WriteFile(filepath.Join(f.dir, "content", filepath.FromSlash(content.IndexPath(site.ID, gen))), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := f.p.MigrateEncodings(ctx)
	if err != nil || n != 1 {
		t.Fatalf("migrate: %d %v", n, err)
	}
	now, newGen, err := f.p.CurrentIndex(ctx, site.ID)
	if err != nil || now == nil || newGen != gen+1 {
		t.Fatalf("new index: gen %d (%d) err %v", newGen, gen, err)
	}
	if now.Files["/tr.html"].Type != "text/html; charset=windows-1254" {
		t.Fatalf("old file type: %q", now.Files["/tr.html"].Type)
	}
	if Fingerprint(now.Files) != beforeFP {
		t.Fatal("fingerprint changed")
	}
	rec := f.get("old.example.com", "/tr.html")
	if rec.Header().Get("Content-Type") != "text/html; charset=windows-1254" || !bytes.Equal(rec.Body.Bytes(), files["tr.html"]) {
		t.Fatalf("origin after migration: %q", rec.Header().Get("Content-Type"))
	}
	// Second run changes nothing.
	if n, err := f.p.MigrateEncodings(ctx); err != nil || n != 0 {
		t.Fatalf("second migrate: %d %v", n, err)
	}
}
