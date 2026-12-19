package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
)

func valid() *Manifest {
	return &Manifest{
		Version: Version, Serial: 1,
		Sites: map[string]Site{"s_a": {State: StateActive, Index: 1}},
		Hosts: map[string]Host{"a.example.com": {Site: "s_a"}, "www.a.example.com": {Site: "s_a", RedirectTo: "a.example.com"}},
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	if err := Write(p, valid()); err != nil {
		t.Fatal(err)
	}
	m, err := Read(p)
	if err != nil || m.Hosts["a.example.com"].Site != "s_a" {
		t.Fatalf("round trip: %v %+v", err, m)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(m *Manifest){
		"version":      func(m *Manifest) { m.Version = 99 },
		"site id":      func(m *Manifest) { m.Sites["../x"] = Site{State: StateActive, Index: 1} },
		"state":        func(m *Manifest) { m.Sites["s_a"] = Site{State: "gone", Index: 1} },
		"generation":   func(m *Manifest) { m.Sites["s_a"] = Site{State: StateActive} },
		"upper host":   func(m *Manifest) { m.Hosts["A.example.com"] = Host{Site: "s_a"} },
		"port host":    func(m *Manifest) { m.Hosts["a.example.com:80"] = Host{Site: "s_a"} },
		"trailing dot": func(m *Manifest) { m.Hosts["a.example.com."] = Host{Site: "s_a"} },
		"no dot":       func(m *Manifest) { m.Hosts["localhost"] = Host{Site: "s_a"} },
		"unknown site": func(m *Manifest) { m.Hosts["b.example.com"] = Host{Site: "s_b"} },
		"bad redirect": func(m *Manifest) { m.Hosts["b.example.com"] = Host{Site: "s_a", RedirectTo: "evil.com/x"} },
	}
	for name, mutate := range cases {
		m := valid()
		mutate(m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, b := range []string{"", "{", `{"version":1,"sites":{"s_a":{"state":"active","index":1}},"hosts":{"x.example.com":{"site":"s_missing"}}}`} {
		if _, err := Parse([]byte(b)); err == nil {
			t.Errorf("accepted %q", b)
		}
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing")); !os.IsNotExist(err) {
		t.Errorf("missing file: %v", err)
	}
}

func TestHoldingAndMaintenanceStayOldOriginCompatible(t *testing.T) {
	until := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	m := valid()
	m.Holding = &Holding{Page: holding.Page{Template: holding.TemplateContact, Title: "Soon"}, Contact: holding.Contact{Email: "hello@example.com"}}
	s := m.Sites["s_a"]
	s.Maintenance = &Maintenance{Until: &until}
	s.State = StateSuspended
	m.Sites["s_a"] = s
	p := filepath.Join(t.TempDir(), FileName)
	if err := Write(p, m); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// What an origin from before these fields reads: version 1, only active/suspended states
	// and the host map. Unknown fields are ignored by encoding/json, so it keeps serving
	// (503 for the maintenance site) instead of rejecting the manifest.
	var old struct {
		Version int `json:"version"`
		Sites   map[string]struct {
			State string `json:"state"`
			Index int64  `json:"index"`
		} `json:"sites"`
		Hosts map[string]Host `json:"hosts"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if old.Version != 1 || len(old.Sites) != 1 || old.Sites["s_a"].State != StateSuspended || old.Sites["s_a"].Index != 1 || old.Hosts["a.example.com"].Site != "s_a" {
		t.Fatalf("old origin view: %s", raw)
	}
	// The new origin reads the maintenance fields back.
	if got, err := Parse(raw); err != nil || got.Sites["s_a"].Maintenance == nil || !got.Sites["s_a"].Maintenance.Until.Equal(until) || got.Holding == nil || got.Holding.Contact.Email != "hello@example.com" {
		t.Fatalf("new parse: %+v %v", got, err)
	}
	bad := valid()
	bad.Sites["s_a"] = Site{State: StateActive, Index: 1, Maintenance: &Maintenance{}}
	if err := bad.Validate(); err == nil {
		t.Fatal("maintenance with active state accepted")
	}
	bad = valid()
	bad.Holding = &Holding{Page: holding.Page{Template: "other"}}
	if err := bad.Validate(); err != nil {
		t.Fatal("a holding page from a newer release stops the manifest")
	}
}
