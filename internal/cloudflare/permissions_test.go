package cloudflare

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// permissionServer answers as Cloudflare does: forbidden without the permission, invalid for an
// incomplete write. A write it could carry out fails the test.
func permissionServer(t *testing.T, answer func(name string) (int, string)) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		names := map[string]string{"/zones/z1/settings/ssl": "ssl_read", "/zones/z1/dns_records": "dns_write", "/zones/z1/purge_cache": "cache_purge",
			"/certificates": "ssl_edit", "/zones/z1/rulesets": "config_edit", "/zones/z1/bot_management": "bot_edit"}
		name := names[r.URL.Path]
		if name == "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Method != http.MethodGet {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			delete(body, "hostnames") // not enough for a certificate without a signing request
			if r.Method != http.MethodPost || len(body) != 0 || name == "bot_edit" || name == "ssl_read" {
				t.Errorf("a probe that could change something: %s %s %s", r.Method, r.URL.Path, raw)
			}
		}
		status, msg := answer(name)
		if status == 0 {
			status, msg = 200, ""
			if r.Method != http.MethodGet {
				status, msg = 400, `{"code":9005,"message":"missing field"}`
			}
		}
		w.WriteHeader(status)
		if status == 200 {
			_, _ = io.WriteString(w, `{"success":true,"errors":[],"result":null}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":false,"errors":[`+msg+`]}`)
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

func statuses(list []PermissionCheck) string {
	var out []string
	for _, p := range list {
		s := p.Name + "=" + p.Status
		if p.Error != "" {
			s += "(" + p.Error + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestCheckPermissions(t *testing.T) {
	const denied = `{"code":10000,"message":"Authentication error"}`
	for name, c := range map[string]struct {
		answer func(string) (int, string)
		want   string
	}{
		"all there": {func(string) (int, string) { return 0, "" },
			"ssl_read=ok dns_write=ok cache_purge=ok ssl_edit=ok config_edit=ok bot_edit=readable"},
		"none there": {func(string) (int, string) { return 403, denied },
			"ssl_read=missing dns_write=missing cache_purge=missing ssl_edit=missing config_edit=missing bot_edit=missing"},
		"refused with other words": {func(n string) (int, string) {
			switch n {
			case "dns_write":
				return 403, `{"code":9109,"message":"Unauthorized to access requested resource"}`
			case "cache_purge":
				return 400, denied
			case "config_edit":
				return 401, denied
			}
			return 0, ""
		}, "ssl_read=ok dns_write=missing cache_purge=missing ssl_edit=ok config_edit=missing bot_edit=readable"},
		"no answer is not a yes": {func(n string) (int, string) {
			switch n {
			case "dns_write":
				return 500, `{"code":1,"message":"broken"}`
			case "cache_purge":
				return 429, `{"code":1,"message":"slow down"}`
			case "config_edit":
				return 200, ""
			case "bot_edit":
				return 404, `{"code":1,"message":"not found"}`
			}
			return 0, ""
		}, "ssl_read=ok dns_write=unknown(cloudflare.api) cache_purge=unknown(cloudflare.rate_limited) ssl_edit=ok config_edit=unknown bot_edit=unknown(" + CodeZoneMissing + ")"},
	} {
		client := permissionServer(t, c.answer)
		var list []PermissionCheck
		for _, p := range permissionProbes {
			check, ok := client.CheckPermission(context.Background(), "tok", Zone{ID: "z1", Name: "example.com"}, p.name)
			if !ok {
				t.Fatalf("%s is not known", p.name)
			}
			list = append(list, check)
		}
		got := statuses(list)
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}
