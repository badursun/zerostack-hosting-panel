package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestListDNSRecordsPaginationAndExactName(t *testing.T) {
	f := &fakeCF{t: t}
	f.handler = func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		if r.Method != http.MethodGet || r.URL.Path != "/zones/z1/dns_records" {
			writeCF(w, 404, false, []map[string]any{{"code": 7003, "message": "no route"}}, nil)
			return
		}
		if r.URL.Query().Get("name") != "a.example.com" || r.URL.Query().Get("per_page") != "100" {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		page := r.URL.Query().Get("page")
		if page == "1" {
			_ = writeJSONRaw(w, true, []map[string]any{
				{"id": "r1", "type": "A", "name": "a.example.com", "content": "192.0.2.10", "ttl": 1, "proxied": false},
				{"id": "r2", "type": "A", "name": "other.example.com", "content": "192.0.2.11", "ttl": 1, "proxied": false},
			}, 1, 2)
			return
		}
		_ = writeJSONRaw(w, true, []map[string]any{
			{"id": "r3", "type": "TXT", "name": "A.example.com.", "content": "v=spf1", "ttl": 1, "proxied": false},
		}, 2, 2)
	}
	c, _ := newClientFor(t, f)
	recs, err := c.ListDNSRecords(context.Background(), "tok", "z1", "a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0].ID != "r1" || recs[1].ID != "r3" || recs[1].Type != "TXT" {
		t.Fatalf("records: %+v", recs)
	}
	// Missing DNS:Read is reported with the permission key, and the token is not echoed.
	srvErr := &fakeCF{t: t}
	srvErr.handler = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		writeCF(w, 403, false, []map[string]any{{"code": 10000, "message": "Authentication error: missing DNS Read"}}, nil)
	}
	c2, _ := newClientFor(t, srvErr)
	_, err = c2.ListDNSRecords(context.Background(), "secret-token-abc", "z1", "a.example.com")
	var ce *Error
	if CodeOf(err) != CodeMissingPermission || !asError(err, &ce) || ce.Params["permission"] != "dns_read" {
		t.Fatalf("missing permission: %v", err)
	}
	if strings.Contains(err.Error(), "secret-token-abc") {
		t.Fatalf("token leaked: %v", err)
	}
}

func writeJSONRaw(w http.ResponseWriter, success bool, result any, page, total int) error {
	w.WriteHeader(http.StatusOK)
	return jsonEncode(w, map[string]any{"success": success, "errors": []any{}, "result": result,
		"result_info": map[string]any{"page": page, "total_pages": total}})
}

func jsonEncode(w http.ResponseWriter, v any) error {
	return json.NewEncoder(w).Encode(v)
}

func TestCreateUpdateDeleteDNSRecords(t *testing.T) {
	seq := 0
	f := &fakeCF{t: t}
	f.handler = func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		seq++
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/dns_records":
			if body["type"] != "A" || body["name"] != "a.example.com" || body["content"] != "192.0.2.10" ||
				body["ttl"] != float64(1) || body["proxied"] != false {
				t.Errorf("create body: %+v", body)
			}
			writeCF(w, 200, true, nil, map[string]any{"id": "rec-new", "type": "A", "name": "a.example.com",
				"content": "192.0.2.10", "ttl": 1, "proxied": false})
		case r.Method == http.MethodPatch && r.URL.Path == "/zones/z1/dns_records/rec-1":
			if len(body) != 1 || body["content"] != "192.0.2.20" {
				t.Errorf("patch body must contain only content: %+v", body)
			}
			writeCF(w, 200, true, nil, map[string]any{"id": "rec-1", "type": "A", "name": "a.example.com",
				"content": "192.0.2.20", "ttl": 300, "proxied": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/zones/z1/dns_records/rec-2":
			writeCF(w, 200, true, nil, map[string]any{"id": "rec-2"})
		default:
			writeCF(w, 404, false, []map[string]any{{"code": 7003, "message": "no route"}}, nil)
		}
	}
	c, _ := newClientFor(t, f)
	ctx := context.Background()
	created, err := c.CreateDNSRecord(ctx, "tok", "z1", DNSRecordInput{Type: "A", Name: "a.example.com", Content: "192.0.2.10", TTL: 1})
	if err != nil || created.ID != "rec-new" {
		t.Fatalf("create: %+v %v", created, err)
	}
	updated, err := c.UpdateDNSRecordContent(ctx, "tok", "z1", "rec-1", "192.0.2.20")
	if err != nil || updated.Content != "192.0.2.20" || !updated.Proxied || updated.TTL != 300 {
		t.Fatalf("update: %+v %v", updated, err)
	}
	if err := c.DeleteDNSRecord(ctx, "tok", "z1", "rec-2"); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 3 || reqs[0].Method != "POST" || reqs[1].Method != "PATCH" || reqs[2].Method != "DELETE" {
		t.Fatalf("requests: %+v", reqs)
	}
	// Invalid ids and hosts never reach the network.
	before := len(f.requests())
	if _, err := c.UpdateDNSRecordContent(ctx, "tok", "z1", "../rec-1", "192.0.2.20"); CodeOf(err) == "" {
		t.Fatalf("invalid record id accepted: %v", err)
	}
	if _, err := c.CreateDNSRecord(ctx, "tok", "z1", DNSRecordInput{Type: "A", Name: "bad host", Content: "192.0.2.1"}); CodeOf(err) != CodeInvalidHost {
		t.Fatalf("invalid host accepted: %v", err)
	}
	if len(f.requests()) != before {
		t.Fatal("invalid input reached the API")
	}
}

func TestDNSWritePermissionAndMissingRecord(t *testing.T) {
	cases := []struct {
		status int
		code   string
		perm   string
	}{
		{403, CodeMissingPermission, "dns_write"},
		{404, CodeDNSRecordMissing, ""},
		{429, CodeRateLimited, ""},
		{502, CodeAPI, ""},
	}
	for _, tc := range cases {
		srvErr := &fakeCF{t: t}
		srvErr.handler = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			writeCF(w, tc.status, false, []map[string]any{{"code": 10000, "message": "simulated"}}, nil)
		}
		c, _ := newClientFor(t, srvErr)
		err := c.DeleteDNSRecord(context.Background(), "secret-token-xyz", "z1", "rec-1")
		var ce *Error
		if CodeOf(err) != tc.code {
			t.Fatalf("status %d: got %v want %s", tc.status, err, tc.code)
		}
		if tc.perm != "" && (!asError(err, &ce) || ce.Params["permission"] != tc.perm) {
			t.Fatalf("permission param: %v", err)
		}
		if strings.Contains(err.Error(), "secret-token-xyz") {
			t.Fatalf("token leaked: %v", err)
		}
	}
}
