package control

import (
	"net/http"
	"slices"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

type cfFreeZone struct {
	Name         string `json:"name"`
	Status       string `json:"status"` // active, pending, ... as Cloudflare names it
	AccountLabel string `json:"account_label"`
}

// listFreeCloudflareZones lists the domains of the connected accounts that no site uses yet, for
// choosing one instead of typing it. An account that fails is reported beside the others.
func (s *Server) listFreeCloudflareZones(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	used := map[string]bool{}
	rows, err := s.db.R.QueryContext(ctx, `SELECT d.domain FROM site_domains d JOIN sites s ON s.id = d.site_id WHERE s.deleted_at IS NULL`)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
		used[d] = true
	}
	if err := rows.Err(); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	zones, _, problems := s.collectCFZones(ctx, accounts)
	out := []cfFreeZone{}
	seen := map[string]bool{}
	names := []string{} // all of them: a new subdomain of a used domain is in the account too
	inUse := 0
	for _, z := range zones {
		name, err := sites.NormalizeDomain(z.Name)
		if err != nil || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		if used[name] || used["www."+name] {
			inUse++
			continue
		}
		out = append(out, cfFreeZone{Name: name, Status: z.Status, AccountLabel: z.AccountLabel})
	}
	slices.SortFunc(out, func(a, b cfFreeZone) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"zones": out, "names": names, "in_use": inUse, "account_problems": problems})
}
