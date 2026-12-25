package publish

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

func domainsOf(s Site) map[string]Domain {
	out := map[string]Domain{}
	for _, d := range s.Domains {
		out[d.Name] = d
	}
	return out
}

func (f *fx) createWWW(name, domain string, www bool) Site {
	f.t.Helper()
	s, _, err := f.p.Create(context.Background(), CreateInput{Name: name, Domain: domain, ExpiresOn: "2027-12-17", WWW: www,
		ZipPath: f.zip(map[string]string{"index.html": "<h1>" + name + "</h1>"})})
	if err != nil {
		f.t.Fatalf("create %s: %v", name, err)
	}
	return s
}

func TestNewSiteAlsoAnswersWWW(t *testing.T) {
	f := newFx(t)

	// With the switch on, an apex brings www.<apex>, forwarding to it with a 301.
	a := f.createWWW("Apex", "example.com", true)
	ds := domainsOf(a)
	if len(ds) != 2 || !ds["example.com"].Primary || !ds["example.com"].Apex || !ds["www.example.com"].Redirect || ds["www.example.com"].Primary {
		t.Fatalf("apex site domains: %+v", a.Domains)
	}
	m, err := manifest.Read(filepath.Join(f.dir, "content", manifest.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if h := m.Hosts["www.example.com"]; h.Site != a.ID || h.RedirectTo != "example.com" {
		t.Fatalf("www host: %+v", h)
	}
	if rec := f.get("www.example.com", "/about?x=1"); rec.Code != 301 || rec.Header().Get("Location") != "https://example.com/about?x=1" {
		t.Fatalf("www answer: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// www.<apex> as the main address brings the apex.
	w := f.createWWW("WWW", "www.example.org", true)
	if ds := domainsOf(w); len(ds) != 2 || !ds["www.example.org"].Primary || !ds["example.org"].Redirect {
		t.Fatalf("www-main site domains: %+v", w.Domains)
	}

	// Switch off: only the address that was entered.
	if off := f.createWWW("Off", "example.info", false); len(off.Domains) != 1 {
		t.Fatalf("switch off: %+v", off.Domains)
	}

	// A subdomain has no twin, even with the switch on.
	if s := f.createWWW("Sub", "zs-test.example.net", true); len(s.Domains) != 1 {
		t.Fatalf("subdomain site domains: %+v", s.Domains)
	}

	// A twin that already belongs to another site is left out, without an error.
	if o := f.createWWW("Owner", "www.example.co.uk", false); len(o.Domains) != 1 {
		t.Fatalf("owner: %+v", o.Domains)
	}
	if other := f.createWWW("Other", "example.co.uk", true); len(other.Domains) != 1 {
		t.Fatalf("twin of another site was added: %+v", other.Domains)
	}
	if twin, err := f.p.FreeTwin(context.Background(), "example.co.uk"); err != nil || twin != "" {
		t.Fatalf("FreeTwin of a taken twin: %q %v", twin, err)
	}
	if twin, err := f.p.FreeTwin(context.Background(), "example.biz"); err != nil || twin != "www.example.biz" {
		t.Fatalf("FreeTwin: %q %v", twin, err)
	}
}
