package control

import (
	"context"
	"encoding/json"
	"testing"
)

// Whoever asks while a job ends must see it running or see its result. Neither of both left the panel
// on its start page for good.
func TestPerformanceNeverMissesTheEndOfAJob(t *testing.T) {
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "Race", "race.example.com", map[string]string{"index.html": "<p>race</p>"})
	for range 60 {
		if _, err := e.s.db.W.Exec(`DELETE FROM site_analysis WHERE site_id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/analyze", cookie: cookie, csrf: csrf, origin: origin, body: "{}"}); rec.Code != 202 {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		ended := make(chan error, 1)
		go func() { ended <- e.s.jobs.RunOnce(context.Background()) }()
		for done := false; !done; {
			var v struct {
				Analysis *struct{} `json:"analysis"`
				Pending  map[string]bool
			}
			rec := e.do(req{method: "GET", path: "/api/sites/" + id + "/performance", cookie: cookie})
			if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
			if v.Analysis == nil && !v.Pending[JobAnalyze] {
				t.Fatal("the analysis is neither running nor there")
			}
			done = v.Analysis != nil && !v.Pending[JobAnalyze]
		}
		if err := <-ended; err != nil {
			t.Fatal(err)
		}
	}
}
