package caddy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// A crafted domain never reaches a Caddy Admin API request: Route.Validate refuses it before
// any write is made, and route payloads are JSON, so host names cannot break out of the config.
func TestInjectionRefused(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.URL.Path == pemPath {
				http.Error(w, "invalid traversal path", http.StatusBadRequest)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/config/apps/http/servers/") {
				_, _ = w.Write([]byte("[]"))
				return
			}
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		writes = append(writes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer admin.Close()

	p, err := New(admin.URL, "srv0", "http://origin:8081")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, d := range []string{
		"a.com`) || PathPrefix(`/",
		"a.com\n",
		"A.COM",
		"a com",
		"a.com;x",
		"a.com\"; x",
		"a.com/path",
		"",
	} {
		if err := p.Apply(ctx, []proxy.Route{{Site: "s_a", Domains: []string{d}}}); err == nil {
			t.Errorf("domain %q accepted", d)
		}
	}
	// A crafted site id is refused before any write as well.
	if err := p.Apply(ctx, []proxy.Route{{Site: "../s_a", Domains: []string{"a.example.com"}}}); err == nil {
		t.Error("invalid site id accepted")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 0 {
		t.Fatalf("crafted routes reached the Caddy admin API: %v", writes)
	}
	// The build path itself produces JSON, never string concatenation from the domain.
	raw, err := json.Marshal(p.build(proxy.Route{Site: "s_a", Domains: []string{"a.example.com"}}))
	if err != nil {
		t.Fatal(err)
	}
	var decoded route
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	hosts := hostsOf(decoded)
	if len(hosts) != 1 || hosts[0] != "a.example.com" {
		t.Fatalf("hosts: %v", hosts)
	}
}

func TestFormsRouteOnlyUnderFormsPathAndNotPreview(t *testing.T) {
	p, err := New("http://caddy:2019", "srv0", "http://origin:8081")
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = "http://zerostack-control:8082"
	r := proxy.Route{Site: "s_a", Domains: []string{"a.example.com"}}
	built := p.build(r)
	if raw, _ := json.Marshal(built); !strings.Contains(string(raw), `"handler":"subroute"`) {
		t.Fatalf("site route: %s", raw)
	}
	raw, _ := json.Marshal(built)
	for _, want := range []string{"/_zerostack/*", "zerostack-control:8082", "origin:8081"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("site route lacks %q: %s", want, raw)
		}
	}
	if !p.matches(built, built) {
		t.Fatal("route does not match itself")
	}
	// Turning forms off produces the direct origin route, which does not match the old one.
	p.FormsUpstream = ""
	direct := p.build(r)
	if raw, _ := json.Marshal(direct); strings.Contains(string(raw), `"subroute"`) || strings.Contains(string(raw), "zerostack-control") {
		t.Fatalf("direct route still has forms: %s", raw)
	}
	if p.matches(built, direct) {
		t.Fatal("old forms route considered equal to the direct route")
	}
	if p.matches(direct, built) {
		t.Fatal("forms route considered equal to the direct route")
	}
	// Preview host never gets the forms path route.
	p.FormsUpstream = "http://zerostack-control:8082"
	noForms := p.build(proxy.Route{Site: "s_off", Domains: []string{"off.example.com"}, NoForms: true})
	if raw, _ := json.Marshal(noForms); strings.Contains(string(raw), "subroute") || strings.Contains(string(raw), "zerostack-control") {
		t.Fatalf("forms-off route has forms path: %s", raw)
	}
	preview := p.build(proxy.Route{Site: proxy.PreviewSite, Domains: []string{"p.example.com"}})
	if raw, _ := json.Marshal(preview); strings.Contains(string(raw), "subroute") || strings.Contains(string(raw), "zerostack-control") {
		t.Fatalf("preview route has forms path: %s", raw)
	}
	// Extra fields Caddy adds (e.g. default matching fields) do not break matching.
	var have route
	_ = json.Unmarshal(raw, &have)
	_ = json.Unmarshal([]byte(`{"@id":"zerostack-site-s_a","match":[{"host":["p.example.com"]}],"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"origin:8081","extra":1}]}],"terminal":true,"other":true}`), &have)
	if !p.matches(have, preview) {
		t.Fatal("extra fields broke matching")
	}
}

func TestInvalidFormsUpstreamRefused(t *testing.T) {
	p, _ := New("http://caddy:2019", "srv0", "http://origin:8081")
	p.FormsUpstream = "not-a-dial"
	if err := p.Apply(context.Background(), nil); err == nil {
		t.Fatal("invalid forms upstream accepted")
	}
	if _, err := p.Inspect(context.Background(), proxy.Route{Site: "s_a", Domains: []string{"a.example.com"}}); err == nil {
		t.Fatal("invalid forms upstream accepted by Inspect")
	}
}
