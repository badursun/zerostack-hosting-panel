package control

import (
	"encoding/json"
	"strings"
	"testing"
)

// Without a configured provider a turn still runs to its end: the stream reports the reason and
// the session is ready for the next message.
func TestAgentSessionRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := e.createSite(cookie, csrf, "Agent site", "agent.example.com")

	if rec := e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin, body: `{"site_id":"nope"}`}); rec.Code != 404 {
		t.Fatalf("unknown site: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"site_id":"` + site + `","provider_id":"p1","model":"m1"}`})
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	id := decodeBody(t, rec)["id"].(string)
	base := "/api/agent/sessions/" + id

	if rec := e.do(req{method: "GET", path: base + "/stream", cookie: cookie}); rec.Code != 204 {
		t.Fatalf("stream with nothing running: %d", rec.Code)
	}
	rec = e.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Change the title"}`})
	body := rec.Body.String()
	if rec.Code != 200 || rec.Header().Get("x-vercel-ai-ui-message-stream") != "v1" ||
		!strings.Contains(body, `"type":"start"`) || !strings.Contains(body, `"errorText":"agent.no_provider"`) ||
		!strings.Contains(body, `"finishReason":"error"`) || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("message: %d %v\n%s", rec.Code, rec.Header(), body)
	}
	if rec := e.do(req{method: "POST", path: base + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"  "}`}); rec.Code != 422 {
		t.Fatalf("empty message: %d", rec.Code)
	}

	var got struct {
		Session struct {
			Title, State, Error string
			Turn                int
		}
		Messages []struct {
			Role  string
			Parts []map[string]any
		}
	}
	rec = e.do(req{method: "GET", path: base, cookie: cookie})
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Session.Title != "Change the title" || got.Session.State != "idle" ||
		got.Session.Error != "agent.no_provider" || got.Session.Turn != 1 || len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("get: %v %s", err, rec.Body.String())
	}
	// Resume after a given event id replays from there.
	rec = e.do(req{method: "GET", path: base + "/stream", cookie: cookie, headers: map[string]string{"Last-Event-ID": "0"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "id: 1\n") || !strings.HasSuffix(rec.Body.String(), "data: [DONE]\n\n") {
		t.Fatalf("replay: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: base + "/stream?after=x", cookie: cookie}); rec.Code != 400 {
		t.Fatalf("bad after: %d", rec.Code)
	}
	if rec := e.do(req{method: "POST", path: base + "/stop", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 204 {
		t.Fatalf("stop: %d", rec.Code)
	}
	rec = e.do(req{method: "GET", path: "/api/agent/sessions", cookie: cookie})
	if !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("list: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: base, cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := e.do(req{method: "GET", path: base, cookie: cookie}); rec.Code != 404 {
		t.Fatalf("after delete: %d", rec.Code)
	}
	// Signed out: nothing.
	if rec := e.do(req{method: "GET", path: "/api/agent/sessions"}); rec.Code != 401 {
		t.Fatalf("signed out: %d", rec.Code)
	}
}
