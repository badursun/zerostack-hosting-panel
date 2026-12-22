package publish

import (
	"context"
	"testing"
)

// Migration 0004: a site has exactly one primary domain.
func TestOnePrimaryDomainPerSite(t *testing.T) {
	f := newFx(t)
	a := f.create("Alpha", "alpha.example.com")
	b := f.create("Beta", "beta.example.com")
	if _, err := f.d.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('www.alpha.example.com', ?, 1)`, a.ID); err == nil {
		t.Fatal("second primary domain accepted")
	}
	if _, err := f.d.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('www.alpha.example.com', ?, 0)`, a.ID); err != nil {
		t.Fatalf("alias domain refused: %v", err)
	}
	// Each site keeps its own primary: the index is per site, not global.
	var n int
	f.d.R.QueryRow(`SELECT count(*) FROM site_domains WHERE is_primary = 1 AND site_id IN (?, ?)`, a.ID, b.ID).Scan(&n)
	if n != 2 {
		t.Fatalf("primaries: %d", n)
	}
	// Changing the primary through the API still works (rows are replaced in one transaction).
	domains := []DomainInput{{Name: "alpha.example.com"}, {Name: "www.alpha.example.com", Primary: true}}
	if _, err := f.p.UpdateDetails(context.Background(), a.ID, DetailsInput{Domains: &domains}); err != nil {
		t.Fatalf("switch primary: %v", err)
	}
}
