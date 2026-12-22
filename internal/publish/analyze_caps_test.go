package publish

import (
	"fmt"
	"strings"
	"testing"
)

func TestScanReferencesIsCappedPerPage(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxAnalyzeRefsPerPage*2; i++ {
		fmt.Fprintf(&b, `<img src="/img-%d.png">`, i)
	}
	refs := scanReferences([]byte(b.String()), true, false)
	if len(refs) != maxAnalyzeRefsPerPage {
		t.Fatalf("references from a huge page: %d, want %d", len(refs), maxAnalyzeRefsPerPage)
	}
	css := strings.Repeat(`a{background:url(/a.png)}`, maxAnalyzeRefsPerPage)
	if got := scanReferences([]byte(css), false, true); len(got) != maxAnalyzeRefsPerPage {
		t.Fatalf("CSS references: %d, want %d", len(got), maxAnalyzeRefsPerPage)
	}
}
