package previewhost

import (
	"context"
	"errors"
	"testing"
)

func TestPreviewFor(t *testing.T) {
	for _, tc := range []struct {
		name, panel, zone, want string
		ok                      bool
	}{
		{"two-level public suffix zone", "panel.example.com.tr", "example.com.tr", "panel-preview.example.com.tr", true},
		{"single-label below com zone", "panel.example.com", "example.com", "panel-preview.example.com", true},
		{"panel at zone apex", "example.com", "example.com", "p.example.com", true},
		{"panel two labels below zone", "a.b.example.com", "example.com", "", false},
		{"panel outside zone", "panel.other.com", "example.com", "", false},
		{"no zone", "panel.example.com", "", "", false},
		{"trailing dot and case", "Panel.Example.com.tr.", "EXAMPLE.COM.TR.", "panel-preview.example.com.tr", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := PreviewFor(tc.panel, tc.zone)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("PreviewFor(%q,%q) = %q,%v want %q,%v", tc.panel, tc.zone, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestZoneWalksSuffixesAndReportsMissingZone(t *testing.T) {
	zones := map[string]bool{"example.com.tr": true, "example.com": true}
	hasNS := func(_ context.Context, name string) (bool, error) {
		if zones[name] {
			return true, nil
		}
		return false, errors.New("not a zone apex")
	}
	for _, tc := range []struct{ host, want string }{
		{"panel.example.com.tr", "example.com.tr"},
		{"example.com.tr", "example.com.tr"},
		{"panel.example.com", "example.com"},
	} {
		got, err := ZoneWith(context.Background(), tc.host, hasNS)
		if err != nil || got != tc.want {
			t.Errorf("ZoneWith(%q) = %q,%v want %q", tc.host, got, err, tc.want)
		}
	}
	if got, err := ZoneWith(context.Background(), "panel.unknown.invalid", hasNS); err == nil || got != "" {
		t.Errorf("missing zone found: %q %v", got, err)
	}
	if got, err := ZoneWith(context.Background(), "com", hasNS); err == nil || got != "" {
		t.Errorf("bare TLD accepted as zone: %q %v", got, err)
	}
}

func TestDefaultPreviewFallbackWhenZoneUnknown(t *testing.T) {
	none := func(context.Context, string) (string, error) { return "", errors.New("no zone") }
	got, zone, ok := DefaultPreviewWith(context.Background(), "panel.zonecheck.invalid", none)
	if ok || zone != "" || got != "p.panel.zonecheck.invalid" {
		t.Fatalf("DefaultPreview fallback = %q zone=%q ok=%v", got, zone, ok)
	}
	found := func(context.Context, string) (string, error) { return "example.com.tr", nil }
	got, zone, ok = DefaultPreviewWith(context.Background(), "panel.example.com.tr", found)
	if !ok || zone != "example.com.tr" || got != "panel-preview.example.com.tr" {
		t.Fatalf("DefaultPreview zone = %q zone=%q ok=%v", got, zone, ok)
	}
}
