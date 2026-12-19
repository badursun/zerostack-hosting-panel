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

type fakeBackend struct {
	mu         sync.Mutex
	routes     []map[string]any
	certs      []map[string]any
	deletes    []string
	reorder    bool
	failDelete string
	badCert    bool
}

func (f *fakeBackend) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == routesPathFor("srv0"):
			if f.reorder {
				f.reorder = false
				// Deletion by @id must not depend on the route's array position.
				for i, j := 0, len(f.routes)-1; i < j; i, j = i+1, j-1 {
					f.routes[i], f.routes[j] = f.routes[j], f.routes[i]
				}
			}
			_ = json.NewEncoder(w).Encode(f.routes)
		case r.Method == http.MethodGet && r.URL.Path == pemPath:
			if f.badCert {
				_, _ = w.Write([]byte(`{"certificate":"secret-key-material"`))
				return
			}
			_ = json.NewEncoder(w).Encode(f.certs)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/id/"):
			id := strings.TrimPrefix(r.URL.Path, "/id/")
			f.deletes = append(f.deletes, id)
			if id == f.failDelete {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			found := false
			out := f.routes[:0]
			for _, rt := range f.routes {
				if rt["@id"] == id {
					found = true
					continue
				}
				out = append(out, rt)
			}
			f.routes = out
			outCerts := f.certs[:0]
			for _, c := range f.certs {
				if c["@id"] == id {
					found = true
					continue
				}
				outCerts = append(outCerts, c)
			}
			f.certs = outCerts
			if !found {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	})
}

func routesPathFor(server string) string {
	return "/config/apps/http/servers/" + server + "/routes"
}

func TestPlanAndRemoveCleanupUsesOnlyZeroStackIDs(t *testing.T) {
	f := &fakeBackend{
		routes: []map[string]any{
			{"@id": "other-route", "match": []any{map[string]any{"host": []string{"other.example.com"}}}},
			{"@id": "zerostack-site-s_a"},
			{"@id": proxy.PanelRouteID},
			{"@id": "zerostack-site-s_preview"},
		},
		certs: []map[string]any{
			{"@id": "zerostack-cert-s_a", "certificate": "secret-cert", "key": "secret-key"},
			{"@id": "someone-else-cert", "certificate": "keep", "key": "keep"},
		},
		reorder: true,
	}
	admin := httptest.NewServer(f.handler())
	defer admin.Close()
	p, err := New(admin.URL, "srv0", "http://zerostack-origin:8081")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	items, err := p.PlanCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 {
		t.Fatalf("plan: %+v", items)
	}
	want := map[string]bool{"zerostack-site-s_a": true, "zero-panel": true, "zerostack-site-s_preview": true, "zerostack-cert-s_a": true}
	for _, it := range items {
		if !it.Removable || !want[it.ID] {
			t.Fatalf("unexpected item %+v", it)
		}
		if it.Panel != (it.ID == proxy.PanelRouteID) {
			t.Fatalf("wrong Panel flag: %+v", it)
		}
	}
	removed, err := p.RemoveCleanup(ctx, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 4 {
		t.Fatalf("removed %v", removed)
	}
	f.mu.Lock()
	if len(f.routes) != 1 || f.routes[0]["@id"] != "other-route" {
		t.Fatalf("routes left: %+v", f.routes)
	}
	if len(f.certs) != 1 || f.certs[0]["@id"] != "someone-else-cert" {
		t.Fatalf("certs left: %+v", f.certs)
	}
	f.mu.Unlock()
	// Second run tolerates already-missing ids (404).
	removed, err = p.RemoveCleanup(ctx, items)
	if err != nil || len(removed) != 0 {
		t.Fatalf("second removal: removed=%v err=%v", removed, err)
	}
}

func TestRemoveCleanupRefusesForeignIDsAndBadCertJSONDoesNotLeak(t *testing.T) {
	f := &fakeBackend{badCert: true}
	admin := httptest.NewServer(f.handler())
	defer admin.Close()
	p, err := New(admin.URL, "srv0", "http://zerostack-origin:8081")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, err = p.PlanCleanup(ctx)
	if err == nil || strings.Contains(err.Error(), "secret-key-material") {
		t.Fatalf("bad certificate JSON error: %v", err)
	}
	_, err = p.RemoveCleanup(ctx, []proxy.CleanupItem{{ID: "other-route", Kind: "route", Removable: true}})
	if err == nil {
		t.Fatal("foreign route id accepted")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.deletes) != 0 {
		t.Fatalf("foreign delete was sent: %v", f.deletes)
	}
}
