package control

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func TestConnectFormsAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "Forms", "forms.example.com", map[string]string{
		"index.html": `<form action="send.asp"><textarea name="message"></textarea></form>`,
	})
	path := "/api/sites/" + id + "/forms/connect"
	post := func(body string) (int, string) {
		rec := e.do(req{method: "POST", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
		return rec.Code, rec.Body.String()
	}
	rec := e.do(req{method: "GET", path: path, cookie: cookie})
	var plan publish.FormsPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil || rec.Code != 200 || len(plan.Forms) != 1 || !plan.Forms[0].Suggested {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	for body, want := range map[string]int{
		`{"generation":1,"forms":[]}`:                                 422,
		`{"generation":1,"forms":[{"path":"/other.html","index":0}]}`: 422,
		`{"generation":9,"forms":[{"path":"/index.html","index":0}]}`: 409,
	} {
		if code, got := post(body); code != want {
			t.Errorf("%s: %d %s, want %d", body, code, got, want)
		}
	}
	if code, got := post(`{"generation":1,"forms":[{"path":"/index.html","index":0}]}`); code != 200 || !strings.Contains(got, `"connected":1`) {
		t.Fatalf("%d %s", code, got)
	}
}
