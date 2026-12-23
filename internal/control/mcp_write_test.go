package control

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
)

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

func releaseSources(t *testing.T, e *env, cookie *http.Cookie, site string) []string {
	t.Helper()
	rec := e.do(req{method: "GET", path: "/api/sites/" + site + "/releases", cookie: cookie})
	var out struct {
		Releases []struct {
			Reason string `json:"reason"`
			Source string `json:"source"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, r := range out.Releases {
		list = append(list, r.Reason+" "+r.Source)
	}
	return list
}

func TestMCPTokensListOnlyTheirTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	editor := createMCPToken(t, e, cookie, csrf, `{"name":"Editor","scopes":["content"]}`)
	operator := createMCPToken(t, e, cookie, csrf, `{"name":"Operator","scopes":["read","content","publish","lifecycle"]}`)
	names := toolNames(t, mcpClient(t, e.h, editor.Secret))
	for _, want := range []string{"write_file", "replace_site_zip", "redirects_set", "holding_set", "deploy_git", "read_file"} {
		if !slices.Contains(names, want) {
			t.Errorf("editor misses %s", want)
		}
	}
	for _, other := range []string{"rollback", "purge_cache", "analyze", "optimize", "set_site_state"} {
		if slices.Contains(names, other) {
			t.Errorf("editor lists %s", other)
		}
	}
	all := toolNames(t, mcpClient(t, e.h, operator.Secret))
	for _, forbidden := range []string{"delete_site", "site_delete", "extend", "settings", "forms", "messages", "backup", "mail"} {
		for _, name := range all {
			if strings.Contains(name, forbidden) {
				t.Errorf("tool %s is out of the MCP scope", name)
			}
		}
	}
	if len(all) != 25 {
		t.Fatalf("operator tools %d: %v", len(all), all)
	}
}

func TestMCPWriteToolsPublishReleases(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Shop", "shop.example.com", map[string]string{"index.html": "<p>old</p>"})
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Laptop","scopes":["content","publish","lifecycle"],"sites":["`+site+`"]}`)
	session := mcpClient(t, e.h, tok.Secret)

	file, _ := callTool(t, session, "read_file", map[string]any{"site": site, "path": "/index.html"})
	etag := file["file"].(map[string]any)["etag"].(string)

	// A dry run publishes nothing.
	dry, code := callTool(t, session, "write_file", map[string]any{"site": site, "path": "/index.html", "content": "<p>new</p>", "etag": etag, "dry_run": true})
	if code != "" || dry["action"] != "replace" || dry["bytes"] != float64(10) {
		t.Fatalf("dry run: %v %s", dry, code)
	}
	if _, code := callTool(t, session, "write_file", map[string]any{"site": site, "path": "/index.html", "content": "x", "dry_run": true}); code != "files.exists" {
		t.Fatalf("dry run without etag: %s", code)
	}
	if n := len(releaseSources(t, e, cookie, site)); n != 1 {
		t.Fatalf("dry run published: %d releases", n)
	}

	if _, code := callTool(t, session, "write_file", map[string]any{"site": site, "path": "/index.html", "content": "<p>new</p>", "etag": etag}); code != "" {
		t.Fatalf("write: %s", code)
	}
	if _, code := callTool(t, session, "write_file", map[string]any{"site": site, "path": "/index.html", "content": "<p>stale</p>", "etag": etag}); code != "files.conflict" {
		t.Fatalf("stale etag: %s", code)
	}
	if _, code := callTool(t, session, "write_file", map[string]any{"site": site, "path": "/about.html", "content": "<p>about</p>"}); code != "" {
		t.Fatalf("create: %s", code)
	}
	if _, code := callTool(t, session, "make_dir", map[string]any{"site": site, "path": "/blog"}); code != "" {
		t.Fatalf("mkdir: %s", code)
	}
	if _, code := callTool(t, session, "rename_file", map[string]any{"site": site, "from": "/about.html", "to": "/blog/about.html"}); code != "" {
		t.Fatalf("rename: %s", code)
	}
	if _, code := callTool(t, session, "delete_file", map[string]any{"site": site, "path": "/blog/about.html"}); code != "" {
		t.Fatalf("delete: %s", code)
	}
	text, _ := callTool(t, session, "read_file", map[string]any{"site": site, "path": "/index.html"})
	if text["content"] != "<p>new</p>" {
		t.Fatalf("content %v", text["content"])
	}

	redirects, _ := callTool(t, session, "redirects_get", map[string]any{"site": site})
	if _, code := callTool(t, session, "redirects_set", map[string]any{"site": site, "version": redirects["version"],
		"redirects": []map[string]any{{"from": "/old.html", "to": "/", "code": 301}}}); code != "" {
		t.Fatalf("redirects: %s", code)
	}
	if _, code := callTool(t, session, "redirects_set", map[string]any{"site": site, "version": redirects["version"], "redirects": []map[string]any{}}); code == "" {
		t.Fatal("stale redirects version accepted")
	}
	held, _ := callTool(t, session, "holding_get", map[string]any{"site": site})
	version := held["holding"].(map[string]any)["version"]
	if _, code := callTool(t, session, "holding_set", map[string]any{"site": site, "version": version,
		"page": map[string]any{"template": "plain", "title": "Back soon", "text": "We are moving."}}); code != "" {
		t.Fatalf("holding: %s", code)
	}

	zip := base64.StdEncoding.EncodeToString(zipBytes(t, map[string]string{"index.html": "<p>zip</p>", "app.php": "<?php"}))
	out, code := callTool(t, session, "replace_site_zip", map[string]any{"site": site, "zip_base64": zip, "file_name": "v2.zip"})
	if code != "" || out["report"] == nil {
		t.Fatalf("zip: %v %s", out, code)
	}
	if _, code := callTool(t, session, "replace_site_zip", map[string]any{"site": site, "zip_base64": "not base64!"}); code != "mcp.zip_invalid" {
		t.Fatalf("bad zip: %s", code)
	}

	sources := releaseSources(t, e, cookie, site)
	for _, want := range []string{"edit mcp:Laptop · /index.html", "replace mcp:Laptop · v2.zip", "redirects mcp:Laptop"} {
		if !slices.ContainsFunc(sources, func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Errorf("release %q missing in %v", want, sources)
		}
	}
	// Roll back to the first release: a new release again.
	if _, code := callTool(t, session, "rollback", map[string]any{"site": site, "release": 1}); code != "" {
		t.Fatalf("rollback: %s", code)
	}
	text, _ = callTool(t, session, "read_file", map[string]any{"site": site, "path": "/index.html"})
	if text["content"] != "<p>old</p>" {
		t.Fatalf("after rollback %v", text["content"])
	}
	for _, tool := range []string{"analyze", "optimize"} {
		if out, code := callTool(t, session, tool, map[string]any{"site": site}); code != "" || out["status"] != "queued" {
			t.Fatalf("%s: %v %s", tool, out, code)
		}
	}

	if _, code := callTool(t, session, "set_site_state", map[string]any{"site": site, "state": "suspended"}); code != "" {
		t.Fatalf("suspend: %s", code)
	}
	status, _ := callTool(t, session, "site_status", map[string]any{"site": site})
	if status["site"].(map[string]any)["state"] != "suspended" {
		t.Fatalf("state %v", status["site"])
	}
	if _, code := callTool(t, session, "set_site_state", map[string]any{"site": site, "state": "active"}); code != "" {
		t.Fatalf("resume: %s", code)
	}

	// Handlers' own audit entries carry the token as actor.
	rows := auditRows(t, e, "file.write")
	if len(rows) == 0 || rows[0].actor != "mcp:Laptop" || !strings.Contains(rows[0].details, `"via":"mcp"`) {
		t.Fatalf("handler audit %+v", rows)
	}
	if rows := auditRows(t, e, "site.state"); len(rows) != 2 || rows[0].actor != "mcp:Laptop" {
		t.Fatalf("state audit %+v", rows)
	}
}

func TestMCPConfirmBeforePublish(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Careful", "careful.example.com", map[string]string{"index.html": "<p>v1</p>"})
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Careful","scopes":["content","lifecycle"],"confirm_publish":true}`)
	session := mcpClient(t, e.h, tok.Secret)
	file, _ := callTool(t, session, "read_file", map[string]any{"site": site, "path": "/index.html"})
	etag := file["file"].(map[string]any)["etag"].(string)

	waiting, code := callTool(t, session, "write_file", map[string]any{"site": site, "path": "/index.html", "content": "<p>v2</p>", "etag": etag})
	id, _ := waiting["confirmation"].(string)
	if code != "" || waiting["status"] != "waiting_for_confirmation" || id == "" {
		t.Fatalf("write: %v %s", waiting, code)
	}
	if n := len(releaseSources(t, e, cookie, site)); n != 1 {
		t.Fatal("published before confirmation")
	}
	// Lifecycle calls are not publishing: they run at once.
	if _, code := callTool(t, session, "set_site_state", map[string]any{"site": site, "state": "active"}); code != "" {
		t.Fatalf("state: %s", code)
	}
	st, _ := callTool(t, session, "confirmation_status", map[string]any{"confirmation": id})
	if st["confirmation"].(map[string]any)["state"] != "waiting" {
		t.Fatalf("status %v", st)
	}

	rec := e.do(req{method: "GET", path: "/api/mcp/confirmations", cookie: cookie})
	var list struct {
		Confirmations []mcpConfirmationView `json:"confirmations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Confirmations) != 1 {
		t.Fatalf("list: %s", rec.Body.String())
	}
	c := list.Confirmations[0]
	if c.Tool != "write_file" || c.Site != site || c.TokenName != "Careful" || c.Summary["path"] != "/index.html" || c.Summary["content"] != "<p>v2</p>" {
		t.Fatalf("view %+v", c)
	}

	rec = e.do(req{method: "POST", path: "/api/mcp/confirmations/" + id + "/confirm", cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/mcp/confirmations/" + id + "/confirm", cookie: cookie, csrf: csrf, origin: origin}); errCode(t, rec) != "mcp.confirmation.decided" {
		t.Fatalf("second confirm: %d %s", rec.Code, rec.Body.String())
	}
	text, _ := callTool(t, session, "read_file", map[string]any{"site": site, "path": "/index.html"})
	if text["content"] != "<p>v2</p>" {
		t.Fatalf("after confirm %v", text["content"])
	}
	if s := releaseSources(t, e, cookie, site); !strings.HasPrefix(s[0], "edit mcp:Careful") {
		t.Fatalf("release %v", s)
	}
	st, _ = callTool(t, session, "confirmation_status", map[string]any{"confirmation": id})
	if st["confirmation"].(map[string]any)["state"] != "done" {
		t.Fatalf("status after confirm %v", st)
	}

	// Rejected: nothing runs.
	waiting, _ = callTool(t, session, "make_dir", map[string]any{"site": site, "path": "/never"})
	rejected := waiting["confirmation"].(string)
	if rec := e.do(req{method: "POST", path: "/api/mcp/confirmations/" + rejected + "/reject", cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 200 {
		t.Fatalf("reject: %d", rec.Code)
	}
	files, _ := callTool(t, session, "list_files", map[string]any{"site": site})
	if dirs, _ := files["dirs"].([]any); slices.Contains(dirs, any("/never")) {
		t.Fatal("rejected call ran")
	}

	// A token revoked while its call waits: the confirmation fails, nothing runs.
	waiting, _ = callTool(t, session, "make_dir", map[string]any{"site": site, "path": "/orphan"})
	orphan := waiting["confirmation"].(string)
	e.do(req{method: "DELETE", path: "/api/mcp/tokens/" + tok.Token.ID, cookie: cookie, csrf: csrf, origin: origin})
	rec = e.do(req{method: "POST", path: "/api/mcp/confirmations/" + orphan + "/confirm", cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"failed"`) || !strings.Contains(rec.Body.String(), "mcp.token_gone") {
		t.Fatalf("orphan confirm: %d %s", rec.Code, rec.Body.String())
	}

	// The confirmed call is audited as the token's call, confirmed in the panel.
	var confirmedCall bool
	for _, r := range auditRows(t, e, "mcp:write_file") {
		if r.result == audit.OK && strings.Contains(r.details, `"confirmed":true`) && r.actor == "mcp:Careful" {
			confirmedCall = true
		}
	}
	decisions := 0
	for _, r := range auditRows(t, e, "mcp.confirmation") {
		if r.actor == "admin" && r.result == audit.OK {
			decisions++
		}
	}
	if !confirmedCall || decisions != 3 { // confirm, reject, confirm of the orphan
		t.Fatalf("audit: confirmed=%v decisions=%+v", confirmedCall, decisions)
	}
	// Another token cannot read someone else's confirmation.
	other := createMCPToken(t, e, cookie, csrf, `{"name":"Other","scopes":["read"]}`)
	if _, code := callTool(t, mcpClient(t, e.h, other.Secret), "confirmation_status", map[string]any{"confirmation": id}); code != "mcp.confirmation.not_found" {
		t.Fatalf("foreign confirmation: %s", code)
	}
}
