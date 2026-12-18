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
