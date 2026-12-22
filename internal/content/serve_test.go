package content

import (
	"encoding/json"
	"strings"
	"testing"
)

// The serve field is optional and lives inside the unchanged index version: an origin built
// before it ignores the unknown field and keeps serving the source object.
func TestServeIsOptionalAndOldOriginKeepsSource(t *testing.T) {
	ix := &Index{
		Version: 1, Site: "s_a", Generation: 2,
		Files: map[string]*Entry{
			"/app.js": {
				SHA256: "1111111111111111111111111111111111111111111111111111111111111111",
				Size:   100, Type: "text/javascript; charset=utf-8", Cache: "revalidate",
				Enc:   map[string]int64{EncBrotli: 40},
				Serve: &Serve{SHA256: "2222222222222222222222222222222222222222222222222222222222222222", Size: 60, Enc: map[string]int64{EncBrotli: 30}},
			},
			"/plain.html": {
				SHA256: "3333333333333333333333333333333333333333333333333333333333333333",
				Size:   10, Type: "text/html; charset=utf-8", Cache: "revalidate",
			},
		},
	}
	raw, err := json.Marshal(ix)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseIndex(raw, "s_a", 2); err != nil {
		t.Fatalf("new origin: %v", err)
	}
	if IndexVersion != 1 {
		t.Fatalf("index version changed: %d", IndexVersion)
	}
	// What an origin from before serve reads: only the old fields, source hash and size.
	var old struct {
		Version int `json:"version"`
		Files   map[string]struct {
			SHA256 string           `json:"sha256"`
			Size   int64            `json:"size"`
			Enc    map[string]int64 `json:"enc"`
		} `json:"files"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if old.Version != 1 || old.Files["/app.js"].SHA256 != ix.Files["/app.js"].SHA256 || old.Files["/app.js"].Size != 100 || old.Files["/app.js"].Enc[EncBrotli] != 40 {
		t.Fatalf("old origin would not read the source: %+v", old.Files["/app.js"])
	}
	// An entry without serve does not gain the field in JSON.
	if b, _ := json.Marshal(ix.Files["/plain.html"]); strings.Contains(string(b), `"serve"`) {
		t.Fatalf("plain entry JSON: %s", b)
	}
	// Broken serve metadata is refused at parse time.
	ix.Files["/app.js"].Serve.SHA256 = "not-a-hash"
	if _, err := ParseIndex(mustJSON(t, ix), "s_a", 2); err == nil {
		t.Fatal("invalid serve hash accepted")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
