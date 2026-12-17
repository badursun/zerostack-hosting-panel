package manifest

import (
	"os"
	"path/filepath"
	"testing"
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
