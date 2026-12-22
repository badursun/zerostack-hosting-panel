package proxy

import "testing"

func TestZoneAndOneLevelRule(t *testing.T) {
	cases := []struct {
		host, zone string
		deep       bool
	}{
		{"example.com", "example.com", false},
		{"www.example.com", "example.com", false},
		{"p.www.example.com", "example.com", true},
		{"zerostack.example.com.tr", "example.com.tr", false},
		{"p.zerostack.example.com.tr", "example.com.tr", true},
	}
	for _, c := range cases {
		if got := Zone(c.host); got != c.zone {
			t.Errorf("Zone(%s) = %q, want %q", c.host, got, c.zone)
		}
		if got := BeyondOneLevel(c.host); got != c.deep {
			t.Errorf("BeyondOneLevel(%s) = %v, want %v", c.host, got, c.deep)
		}
		if got := BeyondZoneOneLevel(c.host, c.zone); got != c.deep {
			t.Errorf("BeyondZoneOneLevel(%s, %s) = %v, want %v", c.host, c.zone, got, c.deep)
		}
	}
	// A zone more specific than the static suffix table (for example a connected Cloudflare
	// sub-zone) is what the edge check uses when present.
	if BeyondZoneOneLevel("a.team.example.com", "team.example.com") {
		t.Error("one level below team.example.com should not be deep")
	}
	if !BeyondZoneOneLevel("p.a.team.example.com", "team.example.com") {
		t.Error("two levels below team.example.com should be deep")
	}
	if BeyondZoneOneLevel("team.example.com", "team.example.com") {
		t.Error("custom zone apex should not be deep")
	}
}
