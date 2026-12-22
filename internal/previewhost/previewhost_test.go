package previewhost

import (
	"context"
	"errors"
	"net"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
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
	nsZones := map[string]bool{"example.com.tr": true}
	soaZones := map[string]bool{"example.com": true}
	hasNS := func(_ context.Context, name string) (bool, error) {
		if nsZones[name] {
			return true, nil
		}
		return false, errors.New("not a zone apex")
	}
	hasSOA := func(_ context.Context, name string) (bool, error) {
		if soaZones[name] {
			return true, nil
		}
		return false, errors.New("not a zone apex")
	}
	for _, tc := range []struct{ host, want string }{
		{"panel.example.com.tr", "example.com.tr"},
		{"example.com.tr", "example.com.tr"},
		{"panel.example.com", "example.com"},
	} {
		got, err := ZoneWith(context.Background(), tc.host, hasNS, hasSOA)
		if err != nil || got != tc.want {
			t.Errorf("ZoneWith(%q) = %q,%v want %q", tc.host, got, err, tc.want)
		}
	}
	if got, err := ZoneWith(context.Background(), "panel.unknown.invalid", hasNS, hasSOA); err == nil || got != "" {
		t.Errorf("missing zone found: %q %v", got, err)
	}
	if got, err := ZoneWith(context.Background(), "com", hasNS, hasSOA); err == nil || got != "" {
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

func fakeSOAServer(t *testing.T, rcode dnsmessage.RCode, answer bool) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var query dnsmessage.Message
			if err := query.Unpack(buf[:n]); err != nil || len(query.Questions) == 0 {
				continue
			}
			qname := query.Questions[0].Name
			resp := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: query.Header.ID, Response: true, RCode: rcode},
				Questions: query.Questions,
			}
			if answer {
				resp.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: qname, Type: dnsmessage.TypeSOA, Class: dnsmessage.ClassINET, TTL: 60},
					Body: &dnsmessage.SOAResource{
						NS:      dnsmessage.MustNewName("ns.example.com."),
						MBox:    dnsmessage.MustNewName("hostmaster.example.com."),
						Serial:  1,
						Refresh: 3600,
						Retry:   600,
						Expire:  86400,
						MinTTL:  300,
					},
				}}
			}
			data, err := resp.Pack()
			if err != nil {
				continue
			}
			_, _ = pc.WriteTo(data, addr)
		}
	}()
	return pc.LocalAddr().String()
}

func TestLookupZoneRecordSOAOverUDP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rcode  dnsmessage.RCode
		answer bool
		want   bool
	}{
		{"SOA answer", dnsmessage.RCodeSuccess, true, true},
		{"success without SOA", dnsmessage.RCodeSuccess, false, false},
		{"NXDOMAIN", dnsmessage.RCodeNameError, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := fakeSOAServer(t, tc.rcode, tc.answer)
			got, err := lookupZoneRecord(context.Background(), "example.com", dnsmessage.TypeSOA, []string{server})
			if err != nil || got != tc.want {
				t.Fatalf("lookupZoneRecord = %v,%v want %v", got, err, tc.want)
			}
		})
	}
}
