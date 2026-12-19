package forms

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// Origin opens a site again when its maintenance ends, without a new manifest; its forms follow.
func TestFormsReturnWhenMaintenanceEnds(t *testing.T) {
	f := newFx(t)
	until := f.now.Add(time.Hour)
	m := &manifest.Manifest{Version: manifest.Version, Serial: 2, GeneratedAt: f.now, PublicLang: "en",
		Sites: map[string]manifest.Site{testSite: {State: manifest.StateSuspended, Index: 1, Maintenance: &manifest.Maintenance{Until: &until}}},
		Hosts: map[string]manifest.Host{testHost: {Site: testSite}}}
	if err := manifest.Write(filepath.Join(f.dir, "content", manifest.FileName), m); err != nil {
		t.Fatal(err)
	}
	if code := f.do(http.MethodGet, pathToken, "", nil).Code; code != http.StatusNotFound {
		t.Errorf("in maintenance: %d", code)
	}
	f.advance(time.Hour)
	if code := f.do(http.MethodGet, pathToken, "", nil).Code; code != http.StatusOK {
		t.Errorf("after it: %d", code)
	}
}
