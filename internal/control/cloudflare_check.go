package control

import (
	"net/http"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

type cfTokenCheck struct {
	Zone        string                       `json:"zone"`  // the one the permissions were tried on; empty without one
	Zones       int                          `json:"zones"` // how many the token sees
	Permissions []cloudflare.PermissionCheck `json:"permissions"`
}

// checkCloudflareAccount tries what a connected token may do. Nothing is changed at Cloudflare.
func (s *Server) checkCloudflareAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	token, found := "", false
	for _, a := range accounts {
		if a.ID == r.PathValue("account") {
			token, found = a.Token, true
		}
	}
	if !found {
		s.writeCloudflareError(w, r, &cloudflare.Error{Code: codeCFAccountNotFound})
		return
	}
	if token == "" {
		s.writeCloudflareError(w, r, &cloudflare.Error{Code: cloudflare.CodeTokenInvalid})
		return
	}
	zones, err := s.cf.ListZones(ctx, token)
	zoneRead := cloudflare.PermissionCheck{Name: "zone_read", Status: cloudflare.PermissionOK}
	switch {
	case cloudflare.CodeOf(err) == cloudflare.CodeMissingPermission:
		zoneRead.Status = cloudflare.PermissionMissing
	case err != nil:
		s.writeCloudflareError(w, r, err)
		return
	}
	out := cfTokenCheck{Zones: len(zones)}
	rest := cloudflare.UncheckedPermissions()
	if len(zones) > 0 {
		zone := zones[0]
		for _, z := range zones {
			if z.Status == "active" {
				zone = z
				break
			}
		}
		out.Zone = zone.Name
		rest = s.cf.CheckPermissions(ctx, token, zone)
	}
	out.Permissions = append([]cloudflare.PermissionCheck{zoneRead}, rest...)
	writeJSON(w, http.StatusOK, out)
}
