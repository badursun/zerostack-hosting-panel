package forms

import (
	"fmt"
	"net/http"
	"testing"
)

// A page on another site cannot post into a site's form through its visitors' browsers, even
// from a sandboxed frame whose origin is "null"; the site's own pages still can.
func TestCrossSitePostsAreRefused(t *testing.T) {
	f := newFx(t)
	for i := 0; i < 5; i++ {
		rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", fmt.Sprintf("filler %d", i)), func(r *http.Request) {
			r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1", i+1)
			r.Header.Set("Origin", "null")
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-site post %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	var stored int
	f.store.R.QueryRow(`SELECT count(*) FROM form_messages`).Scan(&stored)
	if stored != 0 {
		t.Fatalf("cross-site posts stored %d messages", stored)
	}
	// The site's own form under Referrer-Policy: no-referrer, and a client that sends neither header.
	for i, headers := range []map[string]string{
		{"Origin": "null", "Sec-Fetch-Site": "same-origin"},
		{},
	} {
		rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", fmt.Sprintf("own %d", i)), func(r *http.Request) {
			r.RemoteAddr = fmt.Sprintf("198.51.100.%d:1", i+1)
			for k, v := range headers {
				r.Header.Set(k, v)
			}
		})
		if rec.Code == http.StatusForbidden {
			t.Fatalf("own post %d refused: %d %s", i, rec.Code, rec.Body.String())
		}
	}
}
