package siteops

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/preview"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

type entry struct{ actor, action, target string }

func setup(t *testing.T) (*Layer, *publish.Publisher, []string, *[]entry) {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(context.Background(), filepath.Join(dir, "control", "zerostack.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	pub, err := publish.New(d, dir, "panel.example.org", time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, domain := range []string{"alpha.example.com", "beta.example.com"} {
		zp := filepath.Join(t.TempDir(), "site.zip")
		out, _ := os.Create(zp)
		w := zip.NewWriter(out)
		fw, _ := w.Create("index.html")
		fw.Write([]byte("<h1>" + domain + "</h1>"))
		fw, _ = w.Create("about.html")
		fw.Write([]byte(strings.Repeat("é line\n", 50000)))
		w.Close()
		out.Close()
		s, _, err := pub.Create(context.Background(), publish.CreateInput{Name: domain, Domain: domain, ExpiresOn: "2030-01-01", ZipPath: zp})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}
	var log []entry
	l := New(pub, func(_ context.Context, actor, action, target string, _ error, _ map[string]any) {
		log = append(log, entry{actor, action, target})
	})
	return l, pub, ids, &log
}

func denied(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrDenied) {
		t.Errorf("%s: %v, want access.denied", what, err)
	}
}

func TestPolicy(t *testing.T) {
	l, pub, ids, log := setup(t)
	ctx := context.Background()
	alpha, beta := ids[0], ids[1]
	agent := Principal{Kind: KindAgent, ID: "sess-a", SiteIDs: []string{alpha}}
	other := Principal{Kind: KindAgent, ID: "sess-b", SiteIDs: []string{alpha}}
	admin := Principal{Kind: KindAdmin}
	reader := Principal{Kind: KindMCP, ID: "tok1", Name: "Laptop", Scopes: []string{ScopeRead}, SiteIDs: []string{alpha}}
	writer := Principal{Kind: KindMCP, ID: "tok2", Name: "CI", Scopes: []string{ScopeRead, ScopeContent}}
	live := Target{SiteID: alpha}

	d, err := l.CreateDraft(ctx, agent, alpha)
	if err != nil {
		t.Fatal(err)
	}
	draft := Target{SiteID: alpha, DraftID: d.ID}
	if _, err := l.CreateDraft(ctx, agent, beta); !errors.Is(err, ErrDenied) {
		t.Errorf("agent draft of another site: %v", err)
	}
	if _, err := l.CreateDraft(ctx, writer, alpha); !errors.Is(err, ErrDenied) {
		t.Errorf("MCP draft: %v", err)
	}

	// The agent: reads live and its own draft, writes only its draft, never another site.
	if _, err := l.Read(ctx, agent, live, "/index.html", nil); err != nil {
		t.Errorf("agent read live: %v", err)
	}
	_, err = l.Write(ctx, agent, live, "/x.html", []byte("x"))
	denied(t, "agent write live", err)
	_, err = l.Read(ctx, agent, Target{SiteID: beta}, "/index.html", nil)
	denied(t, "agent read other site", err)
	_, err = l.Read(ctx, agent, Target{SiteID: beta, DraftID: d.ID}, "/index.html", nil)
	denied(t, "agent draft under other site", err)
	if c, err := l.Write(ctx, agent, draft, "/index.html", []byte("<h1>new</h1>")); err != nil || c.Kind != "changed" {
		t.Errorf("agent write draft: %+v %v", c, err)
	}
	if c, err := l.Write(ctx, agent, draft, "/gallery/a.html", []byte("a")); err != nil || c.Kind != "created" {
		t.Errorf("agent create in draft: %+v %v", c, err)
	}
	if _, err := l.Move(ctx, agent, draft, "/gallery/a.html", "/gallery/b.html"); err != nil {
		t.Errorf("agent move in draft: %v", err)
	}
	if _, err := l.Write(ctx, agent, draft, "/../etc/passwd", []byte("x")); err == nil {
		t.Error("path outside the site accepted")
	}

	// Another session of the same site cannot touch this draft.
	_, err = l.Read(ctx, other, draft, "/index.html", nil)
	denied(t, "other session read", err)
	_, err = l.Write(ctx, other, draft, "/y.html", []byte("y"))
	denied(t, "other session write", err)
	_, err = l.Changes(ctx, other, d.ID)
	denied(t, "other session changes", err)
	denied(t, "other session discard", l.DiscardDraft(ctx, other, d.ID))

	// MCP: never a draft; read needs read, write needs content, and the token's site list holds.
	_, err = l.Read(ctx, reader, draft, "/index.html", nil)
	denied(t, "mcp read draft", err)
	_, err = l.Write(ctx, writer, draft, "/z.html", []byte("z"))
	denied(t, "mcp write draft", err)
	_, err = l.Changes(ctx, writer, d.ID)
	denied(t, "mcp changes", err)
	_, err = l.Write(ctx, reader, live, "/z.html", []byte("z"))
	denied(t, "mcp write without content", err)
	_, err = l.Read(ctx, reader, Target{SiteID: beta}, "/index.html", nil)
	denied(t, "mcp outside its site list", err)
	if _, err := l.Write(ctx, writer, Target{SiteID: beta}, "/z.html", []byte("z")); err != nil {
		t.Errorf("mcp content write live: %v", err)
	}

	// Nobody but the administrator publishes.
	_, err = l.Publish(ctx, agent, d.ID)
	denied(t, "agent publish", err)
	_, err = l.Publish(ctx, writer, d.ID)
	denied(t, "mcp publish", err)

	changes, err := l.Changes(ctx, agent, d.ID)
	if err != nil || len(changes) != 2 {
		t.Fatalf("changes: %+v %v", changes, err)
	}
	rel, err := l.Publish(ctx, admin, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := pub.Get(ctx, alpha); s.Generation != rel.Generation {
		t.Fatalf("live generation %d, published %d", s.Generation, rel.Generation)
	}
	actors := map[string]bool{}
	for _, e := range *log {
		actors[e.actor+" "+e.action] = true
	}
	for _, want := range []string{"agent:sess-a draft.create", "agent:sess-a file.write", "mcp:CI file.write", "admin draft.publish"} {
		if !actors[want] {
			t.Errorf("audit misses %q: %v", want, *log)
		}
	}
}

func TestReadAndListLimits(t *testing.T) {
	l, _, ids, _ := setup(t)
	ctx := context.Background()
	admin := Principal{Kind: KindAdmin}
	live := Target{SiteID: ids[0]}
	f, err := l.Read(ctx, admin, live, "/about.html", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Text) > MaxReadText || f.Next == 0 || f.Size <= MaxReadText {
		t.Fatalf("first part: %d bytes, next %d, size %d", len(f.Text), f.Next, f.Size)
	}
	rest, err := l.Read(ctx, admin, live, "/about.html", &Range{Offset: f.Next})
	if err != nil {
		t.Fatal(err)
	}
	if f.Text+rest.Text != strings.Repeat("é line\n", 50000) || rest.Next != 0 {
		t.Fatal("the parts do not make the whole text")
	}
	page, err := l.List(ctx, admin, live, "", Page{Limit: 1})
	if err != nil || len(page.Files) != 1 || page.Total != 2 || page.Next != 1 {
		t.Fatalf("page: %+v %v", page, err)
	}
}

func TestDraftPreviewLink(t *testing.T) {
	l, pub, ids, _ := setup(t)
	ctx := context.Background()
	agent := Principal{Kind: KindAgent, ID: "sess-a", SiteIDs: []string{ids[0]}}
	d, err := l.CreateDraft(ctx, agent, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.PreviewLink(ctx, agent, d.ID); err == nil {
		t.Fatal("preview without a preview host")
	}
	l.SetPreviewURL("https://p.panel.example.org")
	link, exp, err := l.PreviewLink(ctx, agent, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	token, ok := strings.CutPrefix(link, "https://p.panel.example.org"+preview.OpenPath)
	key, _ := pub.PreviewKey(ctx)
	site, draft, _, valid := preview.VerifyDraft(key, token, preview.PurposeDraft, time.Now())
	if !ok || !valid || site != ids[0] || draft != d.ID || time.Until(exp) > preview.LinkTTL {
		t.Fatalf("link %q", link)
	}
	_, _, err = l.PreviewLink(ctx, Principal{Kind: KindMCP, Scopes: []string{ScopeRead}}, d.ID)
	denied(t, "mcp preview", err)
	_, _, err = l.PreviewLink(ctx, Principal{Kind: KindAgent, ID: "sess-b", SiteIDs: []string{ids[0]}}, d.ID)
	denied(t, "other session preview", err)
}
