package mail

import (
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

type goldenCase struct {
	name string
	data func(lang string) any
}

func renewalData(lang, threshold string, days int) RenewalData {
	switch threshold {
	case "expired":
		return RenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"),
			DaysAgo: 1, PanelURL: "https://panel.example.com/"}
	case "1":
		return RenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"),
			DaysLeft: days, PanelURL: "https://panel.example.com/"}
	default:
		return RenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"),
			DaysLeft: days, PanelURL: "https://panel.example.com/"}
	}
}

func goldenCases() []goldenCase {
	return []goldenCase{
		{"renewal_30", func(lang string) any { return renewalData(lang, "30", 30) }},
		{"renewal_7", func(lang string) any { return renewalData(lang, "7", 5) }},
		{"renewal_1", func(lang string) any { return renewalData(lang, "1", 1) }},
		{"renewal_expired", func(lang string) any { return renewalData(lang, "expired", -1) }},
		{"renewal_digest", func(lang string) any {
			return DigestData{
				Count: 3, PanelURL: "https://panel.example.com/",
				Sites: []DigestItem{
					{Site: "Alpha", Domain: "alpha.example.com", Expires: formatDateLocalized(lang, "2027-01-01"), DaysLeft: 7},
					{Site: "Beta", Domain: "beta.example.com", Expires: formatDateLocalized(lang, "2026-12-25"), DaysLeft: 0},
					{Site: "Gamma", Domain: "gamma.example.com", Expires: formatDateLocalized(lang, "2026-12-01"), DaysAgo: 2, DaysLeft: -2},
				},
			}
		}},
		{"test", func(lang string) any {
			return TestData{Date: formatDateLocalized(lang, "2026-12-18"), Time: "09:00", PanelURL: "https://panel.example.com/"}
		}},
		{tplOwner30, func(lang string) any {
			return OwnerRenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"), DaysLeft: 30}
		}},
		{tplOwner7, func(lang string) any {
			return OwnerRenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"), DaysLeft: 7}
		}},
		{tplOwner1, func(lang string) any {
			return OwnerRenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"), DaysLeft: 1}
		}},
		{tplOwnerExpired, func(lang string) any {
			return OwnerRenewalData{Site: "Example Site", Domain: "example.com", Expires: formatDateLocalized(lang, "2027-01-01"), DaysAgo: 1}
		}},
		{TemplateQuarantineReport, func(lang string) any {
			line := strings.NewReplacer("{site}", "Example Bakery", "{count}", "20").Replace(i18n.Text(lang, "forms.report.site"))
			count := strings.ReplaceAll(i18n.Text(lang, "forms.report.count"), "{count}", "20")
			return QuarantineReportData{
				Sites: []QuarantineReportSite{{Site: "Example Bakery", CountText: count}},
				Lines: []string{line},
			}
		}},
		{TemplateHealthDaily, func(lang string) any {
			reason := i18n.Text(lang, "health.reason.broken_links")
			line := strings.NewReplacer("{site}", "Example Bakery", "{domain}", "bakery.example.com", "{reason}", reason).Replace(i18n.Text(lang, "health.mail.site"))
			return HealthDailyData{
				Sites: []HealthDailySite{{Site: "Example Bakery", Domain: "bakery.example.com", Reason: reason}},
				Lines: []string{line},
			}
		}},
		{TemplateForm, func(lang string) any {
			return FormData{
				Subject: strings.ReplaceAll(i18n.Text(lang, "forms.mail.subject"), "{site}", "Example Bakery"), Site: "Example Bakery",
				Messages: []FormMessage{{
					Page: "/contact", Received: i18n.FormatDate(lang, 2026, 12, 19) + " 15:04",
					Fields: []FormField{
						{Name: "name", Value: "Ada Lovelace"},
						{Name: "email", Value: "ada@example.com"},
						{Name: "message", Value: "Hello,\nCould I order a cake for Friday?\n\nThanks!"},
						{Name: "phone", Value: ""},
					},
				}},
			}
		}},
	}
}

func TestTemplatesRenderForEveryLanguageWithGoldenFiles(t *testing.T) {
	cats, err := i18n.Load()
	if err != nil {
		t.Fatal(err)
	}
	langs := cats.Languages()
	for _, tc := range goldenCases() {
		for _, lang := range langs {
			subject, text, html, err := RenderTemplate(lang, tc.name, tc.data(lang))
			if err != nil {
				t.Fatalf("%s/%s: %v", lang, tc.name, err)
			}
			if subject == "" || text == "" || html == "" {
				t.Fatalf("%s/%s rendered empty output", lang, tc.name)
			}
			for _, file := range []struct{ ext, got string }{
				{"subject", subject + "\n"}, {"text", text}, {"html", html},
			} {
				path := filepath.Join("testdata", "mail", lang, tc.name+"."+file.ext+".golden")
				if *updateGolden {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(file.got), 0o644); err != nil {
						t.Fatal(err)
					}
					continue
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("golden file missing for %s/%s %s (run with -update): %v", lang, tc.name, file.ext, err)
				}
				if string(want) != file.got {
					t.Errorf("%s/%s %s differs from golden:\ngot:\n%s\nwant:\n%s", lang, tc.name, file.ext, file.got, want)
				}
			}
		}
	}
}

func TestTemplatesUseTranslatableDateAndWording(t *testing.T) {
	en, _, _, err := RenderTemplate("en", "renewal_7", renewalData("en", "7", 5))
	if err != nil {
		t.Fatal(err)
	}
	tr, _, _, err := RenderTemplate("tr", "renewal_7", renewalData("tr", "7", 5))
	if err != nil {
		t.Fatal(err)
	}
	if en == tr || !strings.Contains(en, "5 days") || !strings.Contains(tr, "5 gün") {
		t.Fatalf("templates not localized: en=%q tr=%q", en, tr)
	}
	_, body, _, err := RenderTemplate("tr", "renewal_7", renewalData("tr", "7", 5))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "1 Ocak 2027") {
		t.Fatalf("Turkish date missing in body: %q", body)
	}
}

func TestTemplateNameMapping(t *testing.T) {
	for in, want := range map[string]string{
		"30": tplRenewal30, "7": tplRenewal7, "1": tplRenewal1,
		"expired": tplRenewalExpired, "digest": tplRenewalDigest, "nope": "",
	} {
		if got := TemplateName(in); got != want {
			t.Errorf("TemplateName(%q)=%q want %q", in, got, want)
		}
	}
}

func TestEveryMailTemplateHasAGoldenCase(t *testing.T) {
	have := map[string]bool{}
	for _, tc := range goldenCases() {
		have[tc.name] = true
	}
	entries, err := fs.ReadDir(i18n.MailFS(), i18n.Source)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() && !have[entry.Name()] {
			t.Errorf("mail template %q has no golden case (add it so it is kept on the shared layout)", entry.Name())
		}
	}
}
