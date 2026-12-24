package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestScanReferencesIsCappedPerPage(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxAnalyzeRefsPerPage*2; i++ {
		fmt.Fprintf(&b, `<img src="/img-%d.png">`, i)
	}
	refs, limited := scanReferences([]byte(b.String()), true, false)
	if len(refs) != maxAnalyzeRefsPerPage || !limited {
		t.Fatalf("references from a huge page: %d limited=%v, want %d true", len(refs), limited, maxAnalyzeRefsPerPage)
	}
	css := strings.Repeat(`a{background:url(/a.png)}`, maxAnalyzeRefsPerPage)
	got, limited := scanReferences([]byte(css), false, true)
	if len(got) != maxAnalyzeRefsPerPage || !limited {
		t.Fatalf("CSS references: %d limited=%v, want %d true", len(got), limited, maxAnalyzeRefsPerPage)
	}
}

func TestAnalyzeReportsReferencesPastOldSiteCap(t *testing.T) {
	f := newFx(t)
	pages := map[string]string{"style.css": "body{color:red}", "index.html": `<a href="/p000.html">x</a>`}
	for i := 0; i < 90; i++ {
		pages[fmt.Sprintf("p%03d.html", i)] = strings.Repeat(`<a href="/style.css">x</a>`, 60)
	}
	pages["zz-last.html"] = strings.Repeat(`<a href="/style.css">x</a>`, 60) + `<img src="/missing.png">`
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "Many Pages", Domain: "many.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(pages),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range a.MissingReferences {
		if m.From == "/zz-last.html" && m.Target == "/missing.png" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing reference on the last page not reported: files=%d scanned=%d missing=%+v", a.Files, a.ReferencesScanned, a.MissingReferences)
	}
	if a.ReferenceScanLimited || a.ReferencesScanned == 0 {
		t.Fatalf("normal many-page site reported limited=%v scanned=%d", a.ReferenceScanLimited, a.ReferencesScanned)
	}
}

func TestAnalyzeReportsWhenReferenceLimitIsReached(t *testing.T) {
	f := newFx(t)
	page := "<!doctype html><html><head><meta charset=\"utf-8\"></head><body>" +
		strings.Repeat(`<a href="/style.css">x</a>`, maxAnalyzeRefsPerPage+5) + "</body></html>"
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "Limited", Domain: "limited.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(map[string]string{"index.html": page, "style.css": "body{}"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !a.ReferenceScanLimited || a.ReferencesScanned != maxAnalyzeRefsPerPage {
		t.Fatalf("limit report: limited=%v scanned=%d", a.ReferenceScanLimited, a.ReferencesScanned)
	}
}

func TestScanKnownNamesKeepsOnlySiteFiles(t *testing.T) {
	known := map[string]bool{"real.png": true, "page.html": true}
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "fake%04d.png ", i)
	}
	b.WriteString("real.png REAL.PNG page.html")
	names := scanKnownNames([]byte(b.String()), known)
	if len(names) != 2 || names[0] != "real.png" || names[1] != "page.html" {
		t.Fatalf("names not limited to site files: %v", names)
	}
}

func TestClipAnalyzeRefBoundsReportedReference(t *testing.T) {
	long := strings.Repeat("a", maxAnalyzeRefValue*2)
	got := clipAnalyzeRef(long)
	if len(got) != maxAnalyzeRefValue {
		t.Fatalf("clipped reference length %d", len(got))
	}
	if unsafe.StringData(got) == unsafe.StringData(long) {
		t.Fatal("clipped reference still shares the full input string")
	}
	if got := clipAnalyzeRef("gone.png"); got != "gone.png" {
		t.Fatalf("short reference changed: %q", got)
	}
}

// unhurriedAnalysis lifts the analysis's time limits for a test about its size limits: on a slow
// or busy machine the worker could otherwise hit its time limit first (parse_timeout) and the
// test would check the clock instead of the limit. Not for parallel tests (package variables).
func unhurriedAnalysis(t *testing.T) {
	worker, total := analyzeWorkerTimeout, analyzeTotalBudget
	analyzeWorkerTimeout, analyzeTotalBudget = 10*time.Minute, 30*time.Minute
	t.Cleanup(func() { analyzeWorkerTimeout, analyzeTotalBudget = worker, total })
}

func TestAnalyzeSkipsFileThatFailsParsing(t *testing.T) {
	unhurriedAnalysis(t)
	f := newFx(t)
	// Control bytes are escaped six times in the worker's JSON reply, so this page exceeds its
	// output limit while staying compressible enough for the upload limits.
	var b strings.Builder
	b.WriteString(`<img src="/only-named-in-huge.png"><a href="`)
	rng := rand.New(rand.NewSource(1))
	for b.Len() < maxAnalyzeText-64 {
		b.WriteByte(byte(1 + rng.Intn(7)))
	}
	b.WriteString(`">x</a>`)
	huge := b.String()
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "Skip", Domain: "skip.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(map[string]string{"index.html": `<img src="/missing.png">`, "huge.html": huge, "only-named-in-huge.png": "x"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Skipped) != 1 || a.Skipped[0].Path != "/huge.html" || a.Skipped[0].Reason != "parse_too_large" {
		t.Fatalf("skipped files: %+v", a.Skipped)
	}
	found := false
	for _, m := range a.MissingReferences {
		if m.From == "/index.html" && m.Target == "/missing.png" {
			found = true
		}
	}
	if !found {
		t.Fatalf("other files were not analyzed: missing=%+v", a.MissingReferences)
	}
	if len(a.Unnamed) != 0 {
		t.Fatalf("unnamed files suggested after a skipped page: %+v", a.Unnamed)
	}
}

func TestAnalyzeTextsStopsWhenBudgetIsOver(t *testing.T) {
	res, err := analyzeTexts(context.Background(), []string{"x.html"}, []analyzeTextItem{{Path: "/x.html", Text: []byte("<html>")}}, time.Now().Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Analyzed || res[0].SkipReason != "parse_timeout" {
		t.Fatalf("past-deadline result: %+v", res)
	}
}

func TestAnalyzeClipsLongAbsoluteLinkResult(t *testing.T) {
	unhurriedAnalysis(t)
	f := newFx(t)
	var pad strings.Builder
	for x, k := uint32(1)*2654435761, 0; k < 5000; k++ {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		fmt.Fprintf(&pad, "%08x ", x)
	}
	page := "<!doctype html><!--" + pad.String() + "--><a href=http://h" + strings.Repeat("a", 1<<20-100) + "/>"
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "LongHost", Domain: "longhost.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(map[string]string{"index.html": page}),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.AbsoluteLinks) != 1 || len(a.AbsoluteLinks[0].Host) > maxAnalyzeRefValue || len(a.AbsoluteLinks[0].URL) > maxAnalyzeRefValue {
		t.Fatalf("absolute link was not clipped: %+v", a.AbsoluteLinks)
	}
	out, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 1<<20 {
		t.Fatalf("analysis result grew with the link: %d bytes", len(out))
	}
}
