package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

type cfLastPurge struct {
	At     int64  `json:"at"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type cfDomainStatus struct {
	Domain          string   `json:"domain"`
	ZoneFound       bool     `json:"zone_found"`
	ZoneID          string   `json:"zone_id,omitempty"`
	ZoneName        string   `json:"zone_name,omitempty"`
	AccountID       string   `json:"account_id,omitempty"`
	AccountLabel    string   `json:"account_label,omitempty"`
	Proxied         *bool    `json:"proxied"`
	RecordUpdatedAt *int64   `json:"record_updated_at,omitempty"`
	SSLMode         string   `json:"ssl_mode"`
	Warnings        []string `json:"warnings"`
}

type cfSiteStatus struct {
	Configured         bool               `json:"configured"`
	AutoPurge          bool               `json:"auto_purge"`
	Domains            []cfDomainStatus   `json:"domains"`
	MissingPermissions []string           `json:"missing_permissions"`
	AccountProblems    []cfAccountProblem `json:"account_problems"`
	LastPurge          *cfLastPurge       `json:"last_purge,omitempty"`
	// CertificateAvailable: the proxy integration can serve an origin certificate.
	CertificateAvailable bool            `json:"certificate_available"`
	Certificate          *originCertView `json:"certificate,omitempty"`
}

type cfPurgeZoneResult struct {
	ZoneID    string   `json:"zone_id"`
	ZoneName  string   `json:"zone_name"`
	AccountID string   `json:"account_id,omitempty"`
	Hosts     []string `json:"hosts"`
	Accepted  bool     `json:"accepted"`
	Error     string   `json:"error,omitempty"`
}

type cfPurgeResult struct {
	Zones           []cfPurgeZoneResult `json:"zones"`
	Unmatched       []string            `json:"unmatched"`
	AccountProblems []cfAccountProblem  `json:"account_problems"`
	Error           string              `json:"error,omitempty"`
}

type cfPurgePayload struct {
	SiteID string `json:"site_id"`
}

func domainNames(site publish.Site) []string {
	out := make([]string, 0, len(site.Domains))
	for _, d := range site.Domains {
		out = append(out, d.Name)
	}
	return out
}

func addWarn(list []string, w string) []string {
	for _, x := range list {
		if x == w {
			return list
		}
	}
	return append(list, w)
}

func addMissing(list []string, p string) []string {
	if p == "" {
		return list
	}
	for _, x := range list {
		if x == p {
			return list
		}
	}
	return append(list, p)
}

// cloudflareSiteStatus builds the read-only Cloudflare view of one site: zone match per domain,
// proxy status, SSL mode, warnings and missing token permissions. Only GET API calls are made.
// A failing account or zone is reported in account_problems/warnings instead of failing the
// whole response.
func (s *Server) cloudflareSiteStatus(ctx context.Context, site publish.Site) (cfSiteStatus, error) {
	view := cfSiteStatus{Domains: []cfDomainStatus{}, MissingPermissions: []string{}, AccountProblems: []cfAccountProblem{}}
	row, err := s.loadCFSite(ctx, site.ID)
	if err != nil {
		return view, err
	}
	view.AutoPurge = row.AutoPurge
	cert, err := s.originCertOf(ctx, site.ID)
	if err != nil {
		return view, err
	}
	view.CertificateAvailable = s.provider.Name() != "none"
	if cert != nil {
		view.Certificate = cert.view(site)
	}
	if row.LastPurgeAt != nil {
		view.LastPurge = &cfLastPurge{At: *row.LastPurgeAt, Status: row.LastPurgeStatus, Error: row.LastPurgeError}
	}
	for _, d := range site.Domains {
		view.Domains = append(view.Domains, cfDomainStatus{Domain: d.Name, SSLMode: "unknown", Warnings: []string{}})
	}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return view, err
	}
	view.Configured = len(accounts) > 0
	if len(accounts) == 0 {
		return view, nil
	}
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	view.MissingPermissions = missing
	view.AccountProblems = problems
	for _, p := range missing {
		if p == "zone_read" {
			for i := range view.Domains {
				view.Domains[i].Warnings = addWarn(view.Domains[i].Warnings, "missing_permission:zone_read")
			}
		}
	}
	type sslInfo struct {
		mode    string
		missing bool
		gone    bool
		warn    string
	}
	sslCache := map[string]sslInfo{}
	for i := range view.Domains {
		ds := &view.Domains[i]
		z, ok := matchCFZone(ds.Domain, zones)
		if !ok {
			continue
		}
		ds.ZoneFound = true
		ds.ZoneID, ds.ZoneName = z.ID, z.Name
		ds.AccountID, ds.AccountLabel = z.AccountID, z.AccountLabel

		info, cached := sslCache[z.ID]
		if !cached {
			mode, serr := s.cf.ZoneSSLMode(ctx, z.Token, z.ID)
			switch {
			case serr == nil:
				info.mode = mode
			case cloudflare.CodeOf(serr) == cloudflare.CodeMissingPermission:
				info.missing = true
			case cloudflare.CodeOf(serr) == cloudflare.CodeZoneMissing:
				info.gone = true
			default:
				code := cloudflare.CodeOf(serr)
				if code == "" {
					code = cloudflare.CodeAPI
				}
				info.warn = code
				s.log.Warn("cloudflare zone ssl status failed", "zone", z.Name, "error", serr.Error())
			}
			sslCache[z.ID] = info
		}
		switch {
		case info.gone:
			ds.ZoneFound = false
			ds.ZoneID, ds.ZoneName, ds.AccountID, ds.AccountLabel = "", "", "", ""
			ds.Warnings = addWarn(ds.Warnings, "zone_missing")
		case info.missing:
			view.MissingPermissions = addMissing(view.MissingPermissions, "ssl_read")
			ds.Warnings = addWarn(ds.Warnings, "missing_permission:ssl_read")
		case info.warn != "":
			ds.Warnings = addWarn(ds.Warnings, "zone_error:"+info.warn)
		default:
			ds.SSLMode = info.mode
			if info.mode == "flexible" {
				ds.Warnings = addWarn(ds.Warnings, "ssl_flexible")
			}
		}
		if info.gone {
			continue
		}
		records, derr := s.cf.ListDNSRecords(ctx, z.Token, z.ID, ds.Domain)
		switch {
		case derr == nil:
			found, proxied, updated := false, false, int64(0)
			for _, rec := range records {
				if !strings.EqualFold(strings.TrimSuffix(rec.Name, "."), ds.Domain) {
					continue
				}
				switch strings.ToUpper(rec.Type) {
				case "A", "AAAA", "CNAME":
					found = true
					if rec.Proxied {
						proxied = true
					}
					if rec.ModifiedOn != "" {
						if t, err := time.Parse(time.RFC3339Nano, rec.ModifiedOn); err == nil && t.UnixMilli() > updated {
							updated = t.UnixMilli()
						}
					}
				}
			}
			if found {
				ds.Proxied = &proxied
			} else {
				f := false
				ds.Proxied = &f
				ds.Warnings = addWarn(ds.Warnings, "dns_record_missing")
			}
			if updated > 0 {
				ds.RecordUpdatedAt = &updated
			}
			if !proxied && cert != nil && slices.Contains(cert.Hosts, ds.Domain) {
				// Visitors now reach this server directly, where only Cloudflare trusts the certificate.
				ds.Warnings = addWarn(ds.Warnings, "origin_cert_unproxied")
			}
		case cloudflare.CodeOf(derr) == cloudflare.CodeMissingPermission:
			view.MissingPermissions = addMissing(view.MissingPermissions, "dns_read")
			ds.Warnings = addWarn(ds.Warnings, "missing_permission:dns_read")
		case cloudflare.CodeOf(derr) == cloudflare.CodeZoneMissing:
			ds.Warnings = addWarn(ds.Warnings, "zone_missing")
		default:
			code := cloudflare.CodeOf(derr)
			if code == "" {
				code = cloudflare.CodeAPI
			}
			ds.Warnings = addWarn(ds.Warnings, "dns_error:"+code)
			s.log.Warn("cloudflare dns status failed", "zone", z.Name, "domain", ds.Domain, "error", derr.Error())
		}
	}
	sort.Strings(view.MissingPermissions)
	return view, nil
}

// purgeCFHosts purges exactly the given hostnames, grouped by the matched zone of the
// connected accounts. It never sends purge_everything or any host that is not in hosts. A
// failing account is reported in account_problems and the others continue.
func (s *Server) purgeCFHosts(ctx context.Context, hosts []string) (cfPurgeResult, error) {
	res := cfPurgeResult{Zones: []cfPurgeZoneResult{}, Unmatched: []string{}, AccountProblems: []cfAccountProblem{}}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return res, err
	}
	if len(accounts) == 0 {
		return res, &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
	}
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	res.AccountProblems = problems
	if len(zones) == 0 {
		if len(missing) > 0 {
			return res, &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": missing[0]}}
		}
		if len(problems) > 0 {
			code := problems[0].Error
			if code == cloudflare.CodeMissingPermission {
				return res, &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": "zone_read"}}
			}
			return res, &cloudflare.Error{Code: code}
		}
	}
	type key struct{ account, zone string }
	groupHosts := map[key][]string{}
	zoneOf := map[key]cfZoneRef{}
	var order []key
	for _, h := range uniqueHosts(hosts) {
		z, ok := matchCFZone(h, zones)
		if !ok {
			res.Unmatched = append(res.Unmatched, h)
			continue
		}
		k := key{z.AccountID, z.ID}
		if _, seen := zoneOf[k]; !seen {
			zoneOf[k] = z
			order = append(order, k)
		}
		groupHosts[k] = append(groupHosts[k], h)
	}
	if len(order) == 0 {
		return res, &cloudflare.Error{Code: cloudflare.CodeNoZone, Params: map[string]any{"unmatched": res.Unmatched}}
	}
	var firstErr error
	for _, k := range order {
		z := zoneOf[k]
		zr := cfPurgeZoneResult{ZoneID: z.ID, ZoneName: z.Name, AccountID: z.AccountID, Hosts: groupHosts[k]}
		if perr := s.cf.PurgeHosts(ctx, z.Token, z.ID, zr.Hosts); perr != nil {
			code := cloudflare.CodeOf(perr)
			if code == "" {
				code = cloudflare.CodeAPI
			}
			s.log.Warn("cloudflare purge failed", "zone", z.Name, "error", perr.Error())
			zr.Accepted, zr.Error = false, code
			if firstErr == nil {
				firstErr = perr
			}
		} else {
			zr.Accepted = true
		}
		res.Zones = append(res.Zones, zr)
	}
	if firstErr == nil && len(res.Unmatched) > 0 && len(res.AccountProblems) > 0 {
		// Some hosts could not be matched to any zone while an account failed: they may
		// belong to that account's zones, so the attempt is not a success.
		code := res.AccountProblems[0].Error
		if code == cloudflare.CodeMissingPermission {
			perm := "zone_read"
			if len(missing) > 0 {
				perm = missing[0]
			}
			firstErr = &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": perm}}
		} else {
			firstErr = &cloudflare.Error{Code: code}
		}
	}
	if firstErr != nil {
		if ce, ok := firstErr.(*cloudflare.Error); ok {
			res.Error = ce.Code
		} else {
			res.Error = cloudflare.CodeAPI
		}
	}
	return res, firstErr
}

func (s *Server) cfPurgeDelay() time.Duration {
	reload := s.cfg.OriginReload
	if reload <= 0 {
		reload = time.Second
	}
	return reload + time.Second
}

// cfPurgeDebounceMax is how long after its creation a queued purge job may still be postponed by
// further publications; later ones get a job of their own.
const cfPurgeDebounceMax = 30 * time.Second

// requestCloudflarePurge is called from the publisher's OnChange hook after a manifest
// change. With auto_purge enabled it records the work as one job per site: a queued job is
// debounced (bounded to 30 s from its creation) to run after origin had time to reload the
// latest manifest; a running job is not touched and a new job is queued, which runs after the
// running one because the job kind's concurrency is 1. It never blocks the publication and
// never resolves site domains.
func (s *Server) requestCloudflarePurge(siteID string) {
	if siteID == "" || s.jobs == nil {
		return
	}
	s.cfPurgeMu.Lock()
	defer s.cfPurgeMu.Unlock()
	ctx := context.Background()
	row, err := s.loadCFSite(ctx, siteID)
	if err != nil {
		s.log.Error("cannot read cloudflare site settings", "site", siteID, "error", err)
		return
	}
	if !row.AutoPurge {
		return
	}
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM cloudflare_accounts`).Scan(&n); err != nil || n == 0 {
		return
	}
	now := time.Now()
	runAfter := now.Add(s.cfPurgeDelay())
	id, createdAt, found, err := s.cfQueuedPurgeJob(ctx, siteID)
	if err != nil {
		s.log.Error("cannot check cloudflare purge job", "site", siteID, "error", err)
		return
	}
	// A job that already waited long enough keeps its time; this change then gets a job of its
	// own, because a purge before origin has the new files would let the old ones be cached again.
	if found && !runAfter.After(time.UnixMilli(createdAt).Add(cfPurgeDebounceMax)) {
		res, err := s.db.W.ExecContext(ctx, `UPDATE jobs SET run_after = ? WHERE id = ? AND state = 'queued'`, runAfter.UnixMilli(), id)
		if err != nil {
			s.log.Error("cannot debounce cloudflare purge", "site", siteID, "error", err)
		} else if n, _ := res.RowsAffected(); n == 1 {
			return
		}
		// It started in the meantime: queue another one behind it.
	}
	key := fmt.Sprintf("cloudflare.purge:%s:%d", siteID, time.Now().UnixNano())
	if _, err := s.jobs.Enqueue(ctx, CFJobPurge, key, cfPurgePayload{SiteID: siteID}, runAfter); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.log.Error("cannot queue cloudflare purge", "site", siteID, "error", err)
	}
}

// cfPurgeJob purges the site's current and previously known hostnames after a publication.
// A Cloudflare failure only updates last_purge_* and known_hosts and makes the job retry; the
// publication itself has already succeeded.
func (s *Server) cfPurgeJob(ctx context.Context, payload json.RawMessage) error {
	var p cfPurgePayload
	if err := json.Unmarshal(payload, &p); err != nil || p.SiteID == "" {
		return nil
	}
	bg := context.WithoutCancel(ctx)
	row, err := s.loadCFSite(bg, p.SiteID)
	if err != nil {
		return err
	}
	if !row.AutoPurge {
		return nil
	}
	var current []string
	site, err := s.pub.Get(bg, p.SiteID)
	switch {
	case err == nil:
		current = domainNames(site)
	case errors.Is(err, publish.ErrNotFound):
		// Deleted site: still purge its last known hostnames once.
	default:
		return err
	}
	hosts := uniqueHosts(current, row.KnownHosts)
	var res cfPurgeResult
	var perr error
	if len(hosts) > 0 {
		res, perr = s.purgeCFHosts(bg, hosts)
	}
	now := time.Now().UnixMilli()
	if perr != nil {
		code := cloudflare.CodeOf(perr)
		if code == "" {
			code = cloudflare.CodeAPI
		}
		known := cfKnownAfterAttempt(current, row.KnownHosts, false)
		if uerr := s.updateCFPurgeOutcome(bg, p.SiteID, now, "failed", code, known); uerr != nil {
			s.log.Error("cannot store cloudflare purge result", "site", p.SiteID, "error", uerr)
		}
		if code == cloudflare.CodeNotConfigured || code == cloudflare.CodeNoZone {
			return nil
		}
		return perr
	}
	known := cfKnownAfterAttempt(current, row.KnownHosts, true)
	if err := s.updateCFPurgeOutcome(bg, p.SiteID, now, "accepted", "", known); err != nil {
		return err
	}
	s.log.Info("cloudflare purge done", "site", p.SiteID, "zones", len(res.Zones), "hosts", len(hosts), "unmatched", len(res.Unmatched))
	return nil
}
