package control

import (
	"net/http"
	"slices"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

type cfTokenCheck struct {
	ZoneID    string                     `json:"zone_id"` // the one permissions are tried on; empty without one
	Zone      string                     `json:"zone"`
	AccountID string                     `json:"account_id"` // account of the zone, for account-level permissions
	Zones     int                        `json:"zones"`      // how many the token sees
	ZoneRead  cloudflare.PermissionCheck `json:"zone_read"`
}

// checkCloudflareAccount is the start of a check: which domains the token sees, and on which one its
// other permissions are tried.
func (s *Server) checkCloudflareAccount(w http.ResponseWriter, r *http.Request) {
	token, ok := s.cfTokenFor(w, r)
	if !ok {
		return
	}
	zones, err := s.cf.ListZones(r.Context(), token)
	out := cfTokenCheck{Zones: len(zones), ZoneRead: cloudflare.PermissionCheck{Name: "zone_read", Status: cloudflare.PermissionOK}}
	switch {
	case cloudflare.CodeOf(err) == cloudflare.CodeMissingPermission:
		out.ZoneRead.Status = cloudflare.PermissionMissing
	case err != nil:
		s.writeCloudflareError(w, r, err)
		return
	}
	if len(zones) > 0 {
		i := max(0, slices.IndexFunc(zones, func(z cloudflare.Zone) bool { return z.Status == "active" }))
		out.ZoneID, out.Zone = zones[i].ID, zones[i].Name
		out.AccountID = zones[i].Account.ID
		if out.AccountID == "" {
			for _, z := range zones {
				if z.Account.ID != "" {
					out.AccountID = z.Account.ID
					break
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// checkCloudflarePermission tries one permission. Each has its own request, so that the panel can show
// them one by one. Nothing is changed at Cloudflare.
func (s *Server) checkCloudflarePermission(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ZoneID    string `json:"zone_id"`
		Zone      string `json:"zone"`
		AccountID string `json:"account_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	host, valid := cloudflare.NormalizeHost(in.Zone)
	if in.ZoneID == "" || len(in.ZoneID) > 64 || !valid {
		writeError(w, http.StatusUnprocessableEntity, "cloudflare.settings_invalid", nil)
		return
	}
	token, ok := s.cfTokenFor(w, r)
	if !ok {
		return
	}
	permission := r.PathValue("permission")
	if permission == "turnstile_edit" {
		if len(in.AccountID) > 64 || strings.ContainsAny(in.AccountID, "/?#\r\n\t ") {
			writeError(w, http.StatusUnprocessableEntity, "cloudflare.settings_invalid", nil)
			return
		}
		writeJSON(w, http.StatusOK, s.cf.CheckTurnstilePermission(r.Context(), token, in.AccountID))
		return
	}
	check, known := s.cf.CheckPermission(r.Context(), token, cloudflare.Zone{ID: in.ZoneID, Name: host}, permission)
	if !known {
		writeError(w, http.StatusNotFound, "request.not_found", nil)
		return
	}
	writeJSON(w, http.StatusOK, check)
}

// cfTokenFor is the token of the account in the path; without one it has answered already.
func (s *Server) cfTokenFor(w http.ResponseWriter, r *http.Request) (string, bool) {
	accounts, err := s.cloudflareAccounts(r.Context())
	if err != nil {
		s.writeDomainError(w, r, err)
		return "", false
	}
	for _, a := range accounts {
		if a.ID != r.PathValue("account") {
			continue
		}
		if a.Token == "" {
			s.writeCloudflareError(w, r, &cloudflare.Error{Code: cloudflare.CodeTokenInvalid})
			return "", false
		}
		return a.Token, true
	}
	s.writeCloudflareError(w, r, &cloudflare.Error{Code: codeCFAccountNotFound})
	return "", false
}
