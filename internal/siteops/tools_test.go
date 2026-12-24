package siteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func jpegPhoto(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func codeOf(err error) string {
	var pe *publish.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestUploadsAndAgentTools(t *testing.T) {
	l, pub, ids, _ := setup(t)
	ctx := context.Background()
	alpha, beta := ids[0], ids[1]
	admin := Principal{Kind: KindAdmin}
	agent := Principal{Kind: KindAgent, ID: "sess-a", SiteIDs: []string{alpha}}
	other := Principal{Kind: KindAgent, ID: "sess-b", SiteIDs: []string{alpha}}
	d, err := l.CreateDraft(ctx, agent, alpha)
	if err != nil {
		t.Fatal(err)
	}

	// Uploads: judged by content, private to the session.
	photo := jpegPhoto(t, 1200, 800)
	u, err := l.AddUpload(ctx, admin, alpha, "sess-a", "../IMG_0001.JPG", bytes.NewReader(photo))
	if err != nil || u.Name != "IMG_0001.JPG" || u.MediaType != "image/jpeg" || u.Size != int64(len(photo)) {
		t.Fatalf("upload: %+v %v", u, err)
	}
	if _, err := l.AddUpload(ctx, admin, alpha, "sess-a", "notes.txt", strings.NewReader("hello")); err != nil {
		t.Errorf("text upload: %v", err)
	}
	if _, err := l.AddUpload(ctx, admin, alpha, "sess-a", "run.exe", bytes.NewReader([]byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xff\xff"))); codeOf(err) != "upload.type_not_allowed" {
		t.Errorf("binary upload: %v", err)
	}
	if _, err := l.AddUpload(ctx, admin, alpha, "sess-a", "fake.jpg", strings.NewReader("<script>x</script>")); codeOf(err) != "upload.type_not_allowed" {
		t.Errorf("text named .jpg: %v", err)
	}
	if _, err := l.AddUpload(ctx, other, alpha, "sess-a", "x.txt", strings.NewReader("x")); !errors.Is(err, ErrDenied) {
		t.Errorf("upload into another session: %v", err)
	}
	if _, err := l.PlaceUpload(ctx, other, Target{SiteID: alpha, DraftID: d.ID}, u.ID, "/x.jpg"); !errors.Is(err, ErrDenied) {
		t.Errorf("place from another session: %v", err)
	}
	bu, err := l.AddUpload(ctx, admin, beta, "sess-a", "b.txt", strings.NewReader("b"))
	if err != nil {
		t.Fatal(err)
	}

	run := func(name, input string) (map[string]any, error) {
		t.Helper()
		b, err := l.RunAgentTool(ctx, agent, d.ID, name, json.RawMessage(input))
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("%s: %s", name, b)
		}
		return out, nil
	}
	out, err := run("list_uploads", `{}`)
	if err != nil || len(out["uploads"].([]any)) != 2 {
		t.Fatalf("list_uploads: %v %v", out, err)
	}
	if _, err := run("place_upload", `{"upload_id":"`+u.ID+`","path":"/gallery/photo-1.jpg"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := run("place_upload", `{"upload_id":"`+bu.ID+`","path":"/b.txt"}`); codeOf(err) != "upload.not_found" {
		t.Errorf("upload of another site placed: %v", err)
	}
	out, err = run("resize_images", `{"paths":["/gallery/photo-1.jpg"],"max_side":600,"webp":true}`)
	if err != nil {
		t.Fatal(err)
	}
	img := out["images"].([]any)[0].(map[string]any)
	if img["to"] != "/gallery/photo-1.webp" || img["skip"] != nil || img["after"].(float64) >= img["before"].(float64) ||
		img["width"] != float64(600) || img["height"] != float64(400) {
		t.Fatalf("resize: %v", img)
	}
	if _, err := run("write_file", `{"path":"/gallery/index.html","content":"<img src=\"photo-1.webp\">"}`); err != nil {
		t.Fatal(err)
	}
	out, err = run("list_changes", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, c := range out["changes"].([]any) {
		paths = append(paths, c.(map[string]any)["path"].(string))
	}
	if strings.Join(paths, " ") != "/gallery/index.html /gallery/photo-1.jpg /gallery/photo-1.webp" {
		t.Fatalf("changes: %v", paths)
	}
	// Live is untouched.
	if l, _ := pub.ListFiles(ctx, alpha); len(l.Files) != 2 {
		t.Fatalf("live changed: %+v", l.Files)
	}

	// Bad calls are refused with a code the model can act on.
	if _, err := run("write_file", `{"path":"/a.html","content":"x","extra":1}`); codeOf(err) != "tool.invalid_input" {
		t.Errorf("unknown field: %v", err)
	}
	if _, err := run("publish", `{}`); codeOf(err) != "tool.unknown" {
		t.Errorf("publish tool: %v", err)
	}
	if _, err := l.RunAgentTool(ctx, other, d.ID, "list_files", nil); !errors.Is(err, ErrDenied) {
		t.Errorf("tool on another session's draft: %v", err)
	}
	if _, err := l.RunAgentTool(ctx, Principal{Kind: KindMCP, Scopes: []string{ScopeContent}}, d.ID, "list_files", nil); !errors.Is(err, ErrDenied) {
		t.Errorf("tool for an MCP token: %v", err)
	}

	// Every tool's schema is valid JSON and the list is stable.
	names := map[string]bool{}
	for _, tool := range l.AgentTools() {
		if !json.Valid(tool.Schema) || names[tool.Name] {
			t.Errorf("tool %s schema or name", tool.Name)
		}
		names[tool.Name] = true
	}
	a, _ := json.Marshal(l.AgentTools())
	b, _ := json.Marshal(l.AgentTools())
	if !bytes.Equal(a, b) {
		t.Error("tool list is not byte-stable")
	}

	// Deleting the session removes its draft and its files.
	if err := l.DeleteSessionData(ctx, "sess-a"); err != nil {
		t.Fatal(err)
	}
	if list, _ := l.Uploads(ctx, admin, "sess-a"); len(list) != 0 {
		t.Errorf("uploads left: %d", len(list))
	}
	if _, err := l.GetDraft(ctx, admin, d.ID); codeOf(err) != "draft.not_found" {
		t.Errorf("draft left: %v", err)
	}
}
