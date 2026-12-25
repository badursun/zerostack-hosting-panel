package sites

import (
	"errors"
	"testing"
	"time"
)

func TestNormalizeDomain(t *testing.T) {
	ok := map[string]string{
		"example.com": "example.com", "  Example.COM. ": "example.com", "www.example.co.uk": "www.example.co.uk",
		"türkçe-örnek.com.tr": "xn--trke-rnek-s3a1oqc.com.tr", "xn--trke-rnek-s3a1oqc.com.tr": "xn--trke-rnek-s3a1oqc.com.tr",
	}
	for in, want := range ok {
		got, err := NormalizeDomain(in, "panel.example.org")
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	bad := map[string][2]string{
		"https://example.com/path": {"domain.not_bare", "example.com"},
		"example.com/about":        {"domain.not_bare", "example.com"},
		"example.com:8080":         {"domain.not_bare", "example.com"},
		"user@example.com":         {"domain.not_bare", "example.com"},
		"exa mple.com":             {"domain.whitespace", ""},
		"":                         {"domain.empty", ""},
		"203.0.113.5":              {"domain.ip_address", ""},
		"[2001:db8::1]":            {"domain.ip_address", ""},
		"localhost":                {"domain.invalid", ""},
		"intranet":                 {"domain.invalid", ""},
		"site.local":               {"domain.invalid", ""},
		"-bad-.com":                {"domain.invalid", ""},
		"a..com":                   {"domain.invalid", ""},
		"under_score.com":          {"domain.invalid", ""},
		"panel.example.org":        {"domain.reserved", ""},
		"PANEL.example.org.":       {"domain.reserved", ""},
	}
	for in, want := range bad {
		_, err := NormalizeDomain(in, "panel.example.org")
		var de *DomainError
		if !errors.As(err, &de) || de.Code != want[0] || de.Suggestion != want[1] {
			t.Errorf("%q: %v (suggestion %q), want %v", in, err, func() string {
				if de != nil {
					return de.Suggestion
				}
				return ""
			}(), want)
		}
	}
	if DisplayDomain("xn--trke-rnek-s3a1oqc.com.tr") != "türkçe-örnek.com.tr" {
		t.Fatal("display")
	}
}

func TestDates(t *testing.T) {
	cases := map[string]string{"2026-02-28": "2027-02-28", "2028-02-29": "2029-02-28", "2027-03-01": "2028-03-01", "2026-12-31": "2027-12-31"}
	for in, want := range cases {
		d, _ := ParseDate(in)
		if got := d.AddYear().String(); got != want {
			t.Errorf("%s + 1y = %s, want %s", in, got, want)
		}
	}
	if _, err := ParseDate("2026-02-30"); err == nil {
		t.Fatal("invalid date accepted")
	}
	ist, _ := time.LoadLocation("Europe/Istanbul")
	// 22:30 UTC on 31 Dec is already 1 Jan in Istanbul.
	if got := Today(time.Date(2026, 12, 31, 22, 30, 0, 0, time.UTC), ist).String(); got != "2027-01-01" {
		t.Fatalf("today in business tz: %s", got)
	}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 21, 23, 59, 59, 0, ist), "2026-12-21"},
		{time.Date(2026, 12, 22, 0, 0, 1, 0, ist), "2026-12-22"},
		{time.Date(2026, 12, 21, 20, 59, 59, 0, time.UTC), "2026-12-21"}, // 23:59:59 Istanbul
		{time.Date(2026, 12, 21, 21, 0, 1, 0, time.UTC), "2026-12-22"},   // 00:00:01 Istanbul
	} {
		if got := Today(tc.at, ist).String(); got != tc.want {
			t.Errorf("today at %s = %s, want %s", tc.at, got, tc.want)
		}
	}
	expires, _ := ParseDate("2026-12-22")
	if state, left := Renewal(Today(time.Date(2026, 12, 21, 20, 59, 59, 0, time.UTC), ist), expires); state != RenewalDueSoon || left != 1 {
		t.Errorf("renewal before midnight: %s %d", state, left)
	}
	if state, left := Renewal(Today(time.Date(2026, 12, 21, 21, 0, 1, 0, time.UTC), ist), expires); state != RenewalDueSoon || left != 0 {
		t.Errorf("renewal after midnight: %s %d", state, left)
	}
	today, _ := ParseDate("2026-12-17")
	for exp, want := range map[string]string{"2027-06-01": RenewalOK, "2027-01-16": RenewalDueSoon, "2026-12-17": RenewalDueSoon, "2026-12-16": RenewalExpired} {
		e, _ := ParseDate(exp)
		if got, _ := Renewal(today, e); got != want {
			t.Errorf("expires %s: %s, want %s", exp, got, want)
		}
	}
}

func TestWWWTwin(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":                  "www.example.com",
		"www.example.com":              "example.com",
		"example.co.uk":                "www.example.co.uk",
		"www.example.co.uk":            "example.co.uk",
		"xn--trke-rnek-s3a1oqc.com.tr": "www.xn--trke-rnek-s3a1oqc.com.tr",
		"shop.example.com":             "",
		"www.shop.example.com":         "",
		"co.uk":                        "",
		"www.co.uk":                    "",
		"com":                          "",
	} {
		if got := WWWTwin(in); got != want {
			t.Errorf("WWWTwin(%q) = %q, want %q", in, got, want)
		}
	}
}
