package content

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

func TestValidURLPath(t *testing.T) {
	good := []string{"/", "/a", "/a/b.html", "/dir/", "/ü/ğ.html", "/a b.html"}
	bad := []string{"", "a", "//a", "/a/../b", "/..", "/a/.", "/a\\b", "/a\x00", "/a?b", "/a#b", "/a\nb", "/./a", "/" + strings.Repeat("a", 2048)}
	for _, p := range good {
		if !ValidURLPath(p) {
			t.Errorf("rejected %q", p)
		}
	}
	for _, p := range bad {
		if ValidURLPath(p) {
			t.Errorf("accepted %q", p)
		}
	}
}

func TestRedirectValidate(t *testing.T) {
	good := []Redirect{{"/a.asp", "/a.html", 301}, {"/old/", "/new/", 308}, {"/x", "https://example.org/y?z=1", 301}}
	bad := []Redirect{
		{"/a", "/b", 302}, {"a", "/b", 301}, {"/a", "//evil.example", 301}, {"/a", "http://example.org", 301},
		{"/a", "/b\r\nSet-Cookie: x", 301}, {"/a", "javascript:alert(1)", 301}, {"/a", "", 301}, {"/a/../b", "/c", 301},
	}
	for _, r := range good {
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	for _, r := range bad {
		if r.Validate() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestStoreRoundTripAndImmutability(t *testing.T) {
	dir := t.TempDir()
	st := Store{Root: dir}
	ix := &Index{Version: IndexVersion, Site: "s_t", Generation: 1}
	html := bytes.Repeat([]byte("<p>hello</p>"), 200)
	if err := st.AddFile(ix, "/index.html", html, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := st.AddFile(ix, "/copy.html", html, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if ix.Files["/index.html"].SHA256 != ix.Files["/copy.html"].SHA256 {
		t.Fatal("identical content must share one object")
	}
	e := ix.Files["/index.html"]
	if e.Enc["br"] == 0 || e.Enc["gzip"] == 0 || e.Cache != policy.CacheRevalidate {
		t.Fatalf("entry: %+v", e)
	}
	if err := st.WriteIndex(ix); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteIndex(ix); err == nil {
		t.Fatal("index generations must be immutable")
	}
	r, err := OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := r.LoadIndex("s_t", 1)
	if err != nil || got.Files["/index.html"].SHA256 != e.SHA256 {
		t.Fatalf("load: %v", err)
	}
	f, err := r.OpenDerived("s_t", e, "br")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := r.LoadIndex("s_t", 2); err == nil {
		t.Fatal("missing generation loaded")
	}
	if _, err := r.LoadIndex("../x", 1); err == nil {
		t.Fatal("invalid site id accepted")
	}
}

func TestIndexValidateRejects(t *testing.T) {
	entry := func() *Entry {
		return &Entry{SHA256: strings.Repeat("a", 64), Size: 1, Type: "text/plain", Cache: policy.CacheRevalidate}
	}
	cases := map[string]func(ix *Index){
		"version":   func(ix *Index) { ix.Version = 7 },
		"site":      func(ix *Index) { ix.Site = "s_other" },
		"path":      func(ix *Index) { ix.Files["../x"] = entry() },
		"dir path":  func(ix *Index) { ix.Files["/dir/"] = entry() },
		"hash":      func(ix *Index) { e := entry(); e.SHA256 = "ZZ"; ix.Files["/a"] = e },
		"type crlf": func(ix *Index) { e := entry(); e.Type = "text/html\r\nX: y"; ix.Files["/a"] = e },
		"cache":     func(ix *Index) { e := entry(); e.Cache = "forever"; ix.Files["/a"] = e },
		"encoding":  func(ix *Index) { e := entry(); e.Enc = map[string]int64{"zstd": 1}; ix.Files["/a"] = e },
		"redirect":  func(ix *Index) { ix.Redirects = []Redirect{{"/a", "//x", 301}} },
		"nil entry": func(ix *Index) { ix.Files["/a"] = nil },
	}
	for name, mutate := range cases {
		ix := &Index{Version: IndexVersion, Site: "s_t", Generation: 1, Files: map[string]*Entry{"/ok": entry()}}
		mutate(ix)
		if ix.Validate("s_t", 1) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
