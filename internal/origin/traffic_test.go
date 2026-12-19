package origin

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func (f *fixture) traffic() Traffic {
	f.t.Helper()
	rec := httptest.NewRecorder()
	f.srv.AdminHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/traffic", nil))
	var out Traffic
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func TestTrafficIsCountedForEachSite(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	size := int64(f.do("GET", testsite.AlphaHost, "/index.html").Body.Len())
	f.do("HEAD", testsite.AlphaHost, "/index.html")
	f.do("GET", testsite.AlphaHost, "/not-there.html")
	f.do("GET", testsite.OffHost, "/")      // suspended: nobody sees the site
	f.do("GET", "unknown.example.net", "/") // no site
	token := f.srv.h.snap.Load().probeToken
	if token == "" {
		f.srv.h.snap.Load().probeToken = "test-token"
		token = "test-token"
	}
	f.do("GET", testsite.AlphaHost, "/index.html", manifest.ProbeHeader, token) // the panel itself

	got := f.traffic()
	if len(got.Sites) != 1 || got.Run == "" {
		t.Fatalf("%+v", got)
	}
	a := got.Sites[testsite.Alpha]
	if a.Requests != 3 || a.S2xx != 2 || a.S4xx != 1 || a.S5xx != 0 || a.Bytes <= size {
		t.Errorf("%+v, page of %d bytes", a, size)
	}
	// A new manifest and a dropped cache keep the sums.
	f.srv.Reload(true)
	f.srv.DropCache()
	f.do("GET", testsite.AlphaHost, "/index.html")
	if again := f.traffic(); again.Sites[testsite.Alpha].Requests != 4 || again.Run != got.Run {
		t.Errorf("after a reload: %+v", again)
	}
}
