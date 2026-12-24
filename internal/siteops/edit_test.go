package siteops

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestEditFile(t *testing.T) {
	l, pub, ids, _ := setup(t)
	ctx := context.Background()
	agent := Principal{Kind: KindAgent, ID: "sess-a", SiteIDs: []string{ids[0]}}
	d, err := l.CreateDraft(ctx, agent, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	draft := Target{SiteID: ids[0], DraftID: d.ID}
	// A large page: the edit changes one place and leaves every other byte as it was.
	big := strings.Repeat("<p>filler line</p>\n", 20000) + "<footer>© 1987 Example</footer>\n" + strings.Repeat("<p>more</p>\n", 5000)
	if _, err := l.Write(ctx, agent, draft, "/big.html", []byte(big)); err != nil {
		t.Fatal(err)
	}
	run := func(input string) (map[string]any, error) {
		b, err := l.RunAgentTool(ctx, agent, d.ID, "edit_file", json.RawMessage(input))
		if err != nil {
			return nil, err
		}
		var out map[string]any
		json.Unmarshal(b, &out)
		return out, nil
	}
	out, err := run(`{"path":"/big.html","old_text":"© 1987 Example","new_text":"© 1988 Example"}`)
	if err != nil || out["replacements"] != float64(1) {
		t.Fatalf("edit: %v %v", out, err)
	}
	text, _, _ := pub.ReadTextIn(ctx, draft.pub(), "/big.html")
	if text != strings.Replace(big, "1987", "1988", 1) {
		t.Fatal("the edit changed more than the one place")
	}
	if _, err := run(`{"path":"/big.html","old_text":"filler line","new_text":"x"}`); codeOf(err) != "edit.ambiguous" {
		t.Errorf("ambiguous: %v", err)
	}
	if _, err := run(`{"path":"/big.html","old_text":"not there","new_text":"x"}`); codeOf(err) != "edit.not_found" {
		t.Errorf("not found: %v", err)
	}
	if out, err := run(`{"path":"/big.html","old_text":"<p>more</p>","new_text":"<p>less</p>","replace_all":true}`); err != nil || out["replacements"] != float64(5000) {
		t.Errorf("replace all: %v %v", out, err)
	}
	// Windows line ends in the file match plain ones in the request, and stay Windows ones.
	if _, err := l.Write(ctx, agent, draft, "/crlf.html", []byte("<h1>Old</h1>\r\n<p>Hours: 9-17</p>\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := run(`{"path":"/crlf.html","old_text":"<h1>Old</h1>\n<p>Hours: 9-17</p>","new_text":"<h1>New</h1>\n<p>Hours: 9-18</p>"}`); err != nil {
		t.Fatal(err)
	}
	if text, _, _ := pub.ReadTextIn(ctx, draft.pub(), "/crlf.html"); text != "<h1>New</h1>\r\n<p>Hours: 9-18</p>\r\n" {
		t.Fatalf("crlf: %q", text)
	}
	// Live is never edited by the agent.
	if _, _, err := l.Edit(ctx, agent, Target{SiteID: ids[0]}, "/index.html", "<h1>", "<h2>", false); codeOf(err) != "access.denied" {
		t.Errorf("live edit: %v", err)
	}
}
