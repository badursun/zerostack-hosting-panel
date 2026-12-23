package control

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Requests that never finish their body, for one site's webhook, do not stop another site's
// signed pushes, and they lose their place after the body timeout.
func TestHeldWebhookRequestsDoNotStopOtherSites(t *testing.T) {
	e := newEnv(t)
	cookie, csrf := e.login()
	hook := func(name string) (string, string) {
		id := e.createSite(cookie, csrf, name, name+".example.com")
		put := withVersion(`{"repo":"https://git.example.com/a/`+name+`.git","branch":"main","subdir":"","auto_deploy":true}`, "version", e.sourceVersion(t, cookie, id))
		if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin, body: put}); rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/source/webhook", cookie: cookie, csrf: csrf, origin: origin, body: "{}"})
		var o struct{ Secret string }
		_ = json.Unmarshal(rec.Body.Bytes(), &o)
		return id, o.Secret
	}
	held, heldSecret := hook("held")
	good, secret := hook("other")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.Host = panelHost; e.h.ServeHTTP(w, r) }))
	defer srv.Close()
	push := func(site, key string) int {
		body := `{"ref":"refs/heads/main"}`
		m := hmac.New(sha256.New, []byte(key))
		m.Write([]byte(body))
		q, _ := http.NewRequest("POST", srv.URL+"/hooks/git/"+site, strings.NewReader(body))
		q.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
		q.Header.Set("X-GitHub-Event", "push")
		q.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}
	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for i := 0; i < 8; i++ {
		c, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "POST /hooks/git/%s HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nX-Hub-Signature-256: sha256=00\r\nContent-Length: 1000\r\n\r\n{", held)
		conns = append(conns, c)
	}
	time.Sleep(300 * time.Millisecond)
	if code := push(good, secret); code != http.StatusAccepted {
		t.Fatalf("another site's signed push while one site's requests hang: %d", code)
	}
	// The held site's own pushes come back once the stalled bodies time out.
	deadline := time.Now().Add(webhookBodyTimeout + 3*time.Second)
	for push(held, heldSecret) != http.StatusAccepted {
		if time.Now().After(deadline) {
			t.Fatal("stalled bodies kept their places past the body timeout")
		}
		time.Sleep(250 * time.Millisecond)
	}
}
