package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestTurnstileWidgetAPI(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	widgets := map[string]TurnstileWidget{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		ok := func(result any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result, "errors": []any{}})
		}
		base := "/accounts/acc-1/challenges/widgets"
		switch {
		case r.URL.Path == base && r.Method == http.MethodGet:
			list := []TurnstileWidget{}
			for _, wv := range widgets {
				wv.Secret = ""
				list = append(list, wv)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": list, "result_info": map[string]any{"page": 1, "total_pages": 1}})
		case r.URL.Path == base && r.Method == http.MethodPost:
			var in struct {
				Name    string   `json:"name"`
				Domains []string `json:"domains"`
				Mode    string   `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			wv := TurnstileWidget{Sitekey: "0xK1", Secret: "sec-1", Name: in.Name, Mode: in.Mode, Domains: in.Domains}
			widgets[wv.Sitekey] = wv
			ok(wv)
		case r.URL.Path == base+"/0xK1" && r.Method == http.MethodGet:
			ok(widgets["0xK1"])
		case r.URL.Path == base+"/0xK1" && r.Method == http.MethodPut:
			var in struct {
				Name    string   `json:"name"`
				Domains []string `json:"domains"`
				Mode    string   `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			wv := widgets["0xK1"]
			wv.Name, wv.Domains, wv.Mode = in.Name, in.Domains, in.Mode
			widgets["0xK1"] = wv
			ok(wv)
		case r.URL.Path == base+"/0xK1" && r.Method == http.MethodDelete:
			delete(widgets, "0xK1")
			ok(map[string]any{"sitekey": "0xK1"})
		case r.URL.Path == base+"/0xK1/rotate_secret" && r.Method == http.MethodPost:
			wv := widgets["0xK1"]
			wv.Secret = "sec-2"
			widgets["0xK1"] = wv
			ok(wv)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "not found", 404)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())
	ctx := context.Background()
	if list, err := c.ListTurnstileWidgets(ctx, "tok", "acc-1"); err != nil || len(list) != 0 {
		t.Fatalf("list empty: %v %v", list, err)
	}
	created, err := c.CreateTurnstileWidget(ctx, "tok", "acc-1", "ZeroStack 1", []string{"a.example.com"})
	if err != nil || created.Sitekey != "0xK1" || created.Secret != "sec-1" || created.Mode != "managed" {
		t.Fatalf("create: %+v %v", created, err)
	}
	got, err := c.GetTurnstileWidget(ctx, "tok", "acc-1", "0xK1")
	if err != nil || got.Secret != "sec-1" {
		t.Fatalf("get: %+v %v", got, err)
	}
	upd, err := c.UpdateTurnstileWidget(ctx, "tok", "acc-1", "0xK1", "ZeroStack 1", []string{"a.example.com", "b.example.com"})
	if err != nil || len(upd.Domains) != 2 || upd.Secret != "sec-1" {
		t.Fatalf("update: %+v %v", upd, err)
	}
	rot, err := c.RotateTurnstileSecret(ctx, "tok", "acc-1", "0xK1")
	if err != nil || rot.Secret != "sec-2" || rot.Sitekey != "0xK1" {
		t.Fatalf("rotate: %+v %v", rot, err)
	}
	if err := c.DeleteTurnstileWidget(ctx, "tok", "acc-1", "0xK1"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"POST " + "/accounts/acc-1/challenges/widgets", "PUT /accounts/acc-1/challenges/widgets/0xK1", "DELETE /accounts/acc-1/challenges/widgets/0xK1", "POST /accounts/acc-1/challenges/widgets/0xK1/rotate_secret"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing call %q in %s", want, joined)
		}
	}
}

func TestTurnstileMissingPermissionIsClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())
	_, err := c.ListTurnstileWidgets(context.Background(), "tok", "acc-1")
	var ce *Error
	if CodeOf(err) != CodeMissingPermission || !errorsAs(err, &ce) || ce.Params["permission"] != "turnstile_edit" {
		t.Fatalf("error: %v params=%+v", err, ce)
	}
}

func errorsAs(err error, target **Error) bool {
	ce, ok := err.(*Error)
	if ok {
		*target = ce
	}
	return ok
}

func TestCheckTurnstilePermission(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "missing-read":
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
		case "missing-write":
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true,"result":[],"result_info":{"page":1,"total_pages":1}}`))
				return
			}
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
		default:
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true,"result":[],"result_info":{"page":1,"total_pages":1}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9005,"message":"missing field"}]}`))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())
	ctx := context.Background()
	for name, want := range map[string]string{"ok": PermissionOK, "missing-read": PermissionMissing, "missing-write": PermissionMissing} {
		mode = name
		if got := c.CheckTurnstilePermission(ctx, "tok", "acc-1"); got.Name != "turnstile_edit" || got.Status != want {
			t.Errorf("%s: %+v want %s", name, got, want)
		}
	}
	if got := c.CheckTurnstilePermission(ctx, "tok", ""); got.Status != PermissionUnknown {
		t.Fatalf("no account: %+v", got)
	}
}
