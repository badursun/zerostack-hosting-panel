package content

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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
	good := []Redirect{{"/a.asp", "/a.html", 301}, {"/old/", "/new/", 308}, {"/x", "https://example.org/y?z=1", 301}, {"/haber.asp?id=7", "/haber-7.html", 301}, {"/p?a=1&b=%C3%BC", "/p.html", 301}}
	bad := []Redirect{
		{"/a", "/b", 302}, {"a", "/b", 301}, {"/a", "//evil.example", 301}, {"/a", "http://example.org", 301},
		{"/a", "/b\r\nSet-Cookie: x", 301}, {"/a", "javascript:alert(1)", 301}, {"/a", "", 301}, {"/a/../b", "/c", 301},
		{"/a?", "/b", 301}, {"/a?x=1#y", "/b", 301}, {"/a?x 1", "/b", 301}, {"/a?x=1?y", "/b", 301}, {"/a/../b?x=1", "/c", 301},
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

func TestRedirectKeySortsTheQuery(t *testing.T) {
	for in, want := range map[string]string{
		"/a": "/a", "/a?id=7": "/a?id=7", "/a?lang=tr&id=7": "/a?id=7&lang=tr", "/a?b=2&a=1&a=0": "/a?a=0&a=1&b=2",
	} {
		if got := RedirectKey(in); got != want {
			t.Errorf("RedirectKey(%q) = %q, want %q", in, got, want)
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

func TestOpenRefusesPlantedSymlink(t *testing.T) {
	st := Store{Root: t.TempDir()}
	ix := &Index{Version: IndexVersion, Site: "s_t", Generation: 1}
	if err := st.AddFile(ix, "/a.txt", []byte("aaaa"), time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := st.AddFile(ix, "/b.txt", []byte("bbbb"), time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteIndex(ix); err != nil {
		t.Fatal(err)
	}
	e := ix.Files["/a.txt"]
	r, err := OpenReader(st.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	objects := filepath.Join(st.Root, filepath.FromSlash(SiteDir("s_t")+"/objects"))
	obj := filepath.Join(objects, e.SHA256)
	if err := os.Remove(obj); err != nil {
		t.Fatal(err)
	}
	// A symlink to another regular file inside objects/ with the same size must not be
	// followed (the old os.Root.Open would have served the target bytes).
	decoy := filepath.Join(objects, "decoy")
	if err := os.WriteFile(decoy, []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("decoy", obj); err != nil {
		t.Fatal(err)
	}
	if f, err := r.OpenObject("s_t", e); err == nil || !errors.Is(err, ErrMismatch) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("planted symlink opened: %v", err)
	}

	// A hard link is the same file under a second name, as snapshot tools make: still served.
	b := ix.Files["/b.txt"]
	if err := os.Link(filepath.Join(objects, b.SHA256), filepath.Join(t.TempDir(), "snapshot")); err != nil {
		t.Logf("hard links not supported here: %v", err)
	}
	if f, err := r.OpenObject("s_t", b); err != nil {
		t.Fatalf("object with a second hard link refused: %v", err)
	} else {
		f.Close()
	}

	// The index generation itself is also opened without following a final symlink.
	idx := filepath.Join(st.Root, filepath.FromSlash(IndexPath("s_t", 1)))
	target := filepath.Join(st.Root, "elsewhere.json")
	if err := os.WriteFile(target, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(idx); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../elsewhere.json", idx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.LoadIndex("s_t", 1); err == nil {
		t.Fatal("symlinked index opened")
	}
}

func TestHTMLFileAndFold(t *testing.T) {
	for in, want := range map[string]string{
		"/about": "/about.html", "/a/b": "/a/b.html", "/about/": "", "/": "", "/a.htm": "", "/v1.2": "", "/dir.d/page": "/dir.d/page.html",
	} {
		if got := HTMLFile(in); got != want {
			t.Errorf("HTMLFile(%q) = %q, want %q", in, got, want)
		}
	}
	f := Fold(&Index{Files: map[string]*Entry{"/About.html": {}, "/team/index.html": {}, "/team.html": {}}})
	for in, want := range map[string]string{
		"/about": "/About", "/ABOUT.HTML": "/About.html", "/Team": "/team", "/TEAM/": "/team/", "/missing": "",
	} {
		if got := f.File(in); got != want {
			t.Errorf("Fold.File(%q) = %q, want %q", in, got, want)
		}
	}
}
