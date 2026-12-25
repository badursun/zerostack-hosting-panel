package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// P11.3 Cloudflare DNS record preview and explicit-confirmation apply.

type cfDNSZoneView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	AccountID    string `json:"account_id"`
	AccountLabel string `json:"account_label"`
}

type cfDNSChange struct {
	Op       string                `json:"op"` // create, update, delete
	RecordID string                `json:"record_id,omitempty"`
	Type     string                `json:"type"`
	Name     string                `json:"name"`
	Old      *cloudflare.DNSRecord `json:"old,omitempty"`
	New      *cloudflare.DNSRecord `json:"new,omitempty"`
}

type cfDNSPreview struct {
	Domain     string                 `json:"domain"`
	Zone       cfDNSZoneView          `json:"zone"`
	Current    []cloudflare.DNSRecord `json:"current"`
	Desired    []cloudflare.DNSRecord `json:"desired"`
	Changes    []cfDNSChange          `json:"changes"`
	HasChanges bool                   `json:"has_changes"`
	Confirm    string                 `json:"confirm"`
}

type cfDNSApplyResult struct {
	Domain  string        `json:"domain"`
	Zone    cfDNSZoneView `json:"zone"`
	Changed bool          `json:"changed"`
	Applied []cfDNSChange `json:"applied"`
}

func cfDNSZone(z cfZoneRef) cfDNSZoneView {
	return cfDNSZoneView{ID: z.ID, Name: z.Name, AccountID: z.AccountID, AccountLabel: z.AccountLabel}
}

// cfOwnedDomain returns the site's stored domain name when raw names one of the site's own
// domains (case and trailing dot are ignored). Nothing else is ever accepted.
func cfOwnedDomain(site publish.Site, raw string) (string, error) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if d == "" {
		return "", &cloudflare.Error{Code: cloudflare.CodeDomainNotFound}
	}
	for _, dm := range site.Domains {
		if strings.EqualFold(dm.Name, d) {
			return dm.Name, nil
		}
	}
	return "", &cloudflare.Error{Code: cloudflare.CodeDomainNotFound}
}

func canonicalCFContent(typ, content string) string {
	c := strings.TrimSpace(content)
	switch typ {
	case "A", "AAAA":
		if a, err := netip.ParseAddr(c); err == nil {
			return a.Unmap().String()
		}
		return c
	case "CNAME":
		return strings.ToLower(strings.TrimSuffix(c, "."))
	default:
		return c
	}
}

func canonicalCFRecord(r cloudflare.DNSRecord) cloudflare.DNSRecord {
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	r.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Name), "."))
	r.Content = canonicalCFContent(r.Type, r.Content)
	return r
}

func sortCFRecords(records []cloudflare.DNSRecord, byContent bool) {
	sort.SliceStable(records, func(i, j int) bool {
		a, b := records[i], records[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Content != b.Content {
			return a.Content < b.Content
		}
		if byContent {
			return false
		}
		return a.ID < b.ID
	})
}

func cfContentEqual(typ, a, b string) bool {
	return canonicalCFContent(typ, a) == canonicalCFContent(typ, b)
}

// cfPublicDNSRecords returns the base A/AAAA records the domain should have, derived from
// ZEROSTACK_PUBLIC_IPS (automatic TTL 1). Proxied is decided later from the existing records
// or the optional preview/apply parameter.
func (s *Server) cfPublicDNSRecords(domain string) ([]cloudflare.DNSRecord, error) {
	ips, err := proxy.ParseIPs(s.cfg.PublicIPs)
	if err != nil {
		return nil, &cloudflare.Error{Code: cloudflare.CodeNoPublicIPs, Detail: err.Error()}
	}
	seen := map[string]bool{}
	out := []cloudflare.DNSRecord{}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsValid() {
			continue
		}
		typ := "AAAA"
		if ip.Is4() {
			typ = "A"
		}
		content := ip.String()
		key := typ + "|" + content
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, cloudflare.DNSRecord{Type: typ, Name: domain, Content: content, TTL: 1, Proxied: false})
	}
	if len(out) == 0 {
		return nil, &cloudflare.Error{Code: cloudflare.CodeNoPublicIPs}
	}
	sortCFRecords(out, true)
	return out, nil
}

// parseCFProxied reads the optional proxied parameter of preview/apply ("" -> false).
func parseCFProxied(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, &cloudflare.Error{Code: cloudflare.CodeDNSInvalidProxied}
	}
}

// cfDNSPlanInputs reads the live Cloudflare state needed for a domain, which the caller has
// checked to be a site's own or free for a new site, and for its www twin when twin is not
// empty: the matched zone, the exact-name A/AAAA/CNAME records (nothing else) and the desired
// records. A twin in another zone is left out. New records inherit proxied from any existing
// managed record at their name (so replacing a proxied CNAME keeps Cloudflare in front); when
// a name has no managed records at all, the optional requestedProxied parameter decides
// (default false).
func (s *Server) cfDNSPlanInputs(ctx context.Context, domain, twin string, requestedProxied bool) (cfZoneRef, []cloudflare.DNSRecord, []cloudflare.DNSRecord, error) {
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return cfZoneRef{}, nil, nil, err
	}
	if len(accounts) == 0 {
		return cfZoneRef{}, nil, nil, &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
	}
	if _, err := s.cfPublicDNSRecords(domain); err != nil {
		return cfZoneRef{}, nil, nil, err
	}
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	z, ok := matchCFZone(domain, zones)
	if !ok {
		if len(missing) > 0 {
			return cfZoneRef{}, nil, nil, &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": missing[0]}}
		}
		if len(problems) > 0 {
			code := problems[0].Error
			if code == cloudflare.CodeMissingPermission {
				return cfZoneRef{}, nil, nil, &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": "zone_read"}}
			}
			return cfZoneRef{}, nil, nil, &cloudflare.Error{Code: code}
		}
		return cfZoneRef{}, nil, nil, &cloudflare.Error{Code: cloudflare.CodeNoZone, Params: map[string]any{"unmatched": []string{domain}}}
	}
	names := []string{domain}
	if tz, ok := matchCFZone(twin, zones); twin != "" && ok && tz.ID == z.ID {
		names = append(names, twin)
	}
	existing, desired := []cloudflare.DNSRecord{}, []cloudflare.DNSRecord{}
	for _, name := range names {
		e, d, err := s.cfNameRecords(ctx, z, name, requestedProxied)
		if err != nil {
			return cfZoneRef{}, nil, nil, err
		}
		existing, desired = append(existing, e...), append(desired, d...)
	}
	return z, existing, desired, nil
}

// cfNameRecords returns the managed records at one exact name and the ones it should have.
func (s *Server) cfNameRecords(ctx context.Context, z cfZoneRef, name string, requestedProxied bool) ([]cloudflare.DNSRecord, []cloudflare.DNSRecord, error) {
	desired, err := s.cfPublicDNSRecords(name)
	if err != nil {
		return nil, nil, err
	}
	recs, err := s.cf.ListDNSRecords(ctx, z.Token, z.ID, name)
	if err != nil {
		return nil, nil, err
	}
	existing := []cloudflare.DNSRecord{}
	for _, r := range recs {
		r = canonicalCFRecord(r)
		if r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME" {
			continue // other record types at this name are never touched
		}
		if !strings.EqualFold(r.Name, name) {
			continue
		}
		existing = append(existing, r)
	}
	sortCFRecords(existing, false)
	desiredProxied := requestedProxied
	if len(existing) > 0 {
		desiredProxied = false
		for _, r := range existing {
			if r.Proxied {
				desiredProxied = true
				break
			}
		}
	}
	for i := range desired {
		desired[i].Proxied = desiredProxied
	}
	return existing, desired, nil
}

// cfSiteTwin returns the site's own www twin of domain (www.<apex> or the apex), or "".
func cfSiteTwin(site publish.Site, domain string) string {
	twin, err := cfOwnedDomain(site, sites.WWWTwin(domain))
	if err != nil {
		return ""
	}
	return twin
}

// cfDNSPlanChanges builds the plan name by name (a domain and its www twin): each name's
// records are compared only with what that name should have.
func cfDNSPlanChanges(existing, desired []cloudflare.DNSRecord) []cfDNSChange {
	changes := []cfDNSChange{}
	var names []string
	for _, d := range desired {
		if !slices.Contains(names, d.Name) {
			names = append(names, d.Name)
		}
	}
	at := func(records []cloudflare.DNSRecord, name string) []cloudflare.DNSRecord {
		out := []cloudflare.DNSRecord{}
		for _, r := range records {
			if strings.EqualFold(r.Name, name) {
				out = append(out, r)
			}
		}
		return out
	}
	for _, name := range names {
		changes = append(changes, cfDNSChanges(at(existing, name), at(desired, name))...)
	}
	return changes
}

// cfDNSChanges builds the plan from the exact-name managed records and the desired records.
// Identical records are kept untouched. Wrong-content records of the same type are updated
// in place (content only); missing desired records are created; stale address records and
// CNAMEs at this exact name are removed. Everything else is left alone.
func cfDNSChanges(existing, desired []cloudflare.DNSRecord) []cfDNSChange {
	changes := []cfDNSChange{}
	used := make([]bool, len(existing))
	matchedDesired := make([]bool, len(desired))
	for di, d := range desired {
		for ei, e := range existing {
			if used[ei] || e.Type != d.Type {
				continue
			}
			if cfContentEqual(d.Type, e.Content, d.Content) {
				used[ei] = true
				matchedDesired[di] = true
				break
			}
		}
	}
	for di, d := range desired {
		if matchedDesired[di] {
			continue
		}
		paired := -1
		for ei, e := range existing {
			if !used[ei] && e.Type == d.Type {
				paired = ei
				break
			}
		}
		if paired >= 0 {
			oldRec := existing[paired]
			newRec := oldRec
			newRec.Content = d.Content
			oldCopy, newCopy := oldRec, newRec
			changes = append(changes, cfDNSChange{Op: "update", RecordID: oldRec.ID, Type: oldRec.Type, Name: oldRec.Name, Old: &oldCopy, New: &newCopy})
			used[paired] = true
			continue
		}
		newCopy := d
		newCopy.ID = ""
		changes = append(changes, cfDNSChange{Op: "create", Type: d.Type, Name: d.Name, New: &newCopy})
	}
	for ei, e := range existing {
		if used[ei] {
			continue
		}
		oldCopy := e
		changes = append(changes, cfDNSChange{Op: "delete", RecordID: e.ID, Type: e.Type, Name: e.Name, Old: &oldCopy})
	}
	return changes
}

// cfDNSConfirmToken fingerprints the zone and the exact old and desired records. Apply
// recomputes it from live Cloudflare data; a mismatch means something changed after preview. It
// does not name a site, so that a change approved for a new site is valid once the site exists.
func cfDNSConfirmToken(domain string, z cfZoneRef, existing, desired []cloudflare.DNSRecord) string {
	state := struct {
		Domain    string                 `json:"domain"`
		ZoneID    string                 `json:"zone_id"`
		ZoneName  string                 `json:"zone_name"`
		AccountID string                 `json:"account_id"`
		Existing  []cloudflare.DNSRecord `json:"existing"`
		Desired   []cloudflare.DNSRecord `json:"desired"`
	}{domain, z.ID, z.Name, z.AccountID, existing, desired}
	b, _ := json.Marshal(state)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Server) previewSiteCloudflareDNS(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	site, err := s.pub.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	requestedProxied, err := parseCFProxied(r.URL.Query().Get("proxied"))
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	domain, err := cfOwnedDomain(site, r.URL.Query().Get("domain"))
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	s.writeCFDNSPreview(w, r, domain, cfSiteTwin(site, domain), requestedProxied)
}

// previewNewSiteDNS shows what a new site would change in DNS before the site exists. It only
// reads; the change itself needs the site (applySiteCloudflareDNS), so a failed creation never
// leaves a domain pointing to a server without its site.
func (s *Server) previewNewSiteDNS(w http.ResponseWriter, r *http.Request) {
	requestedProxied, err := parseCFProxied(r.URL.Query().Get("proxied"))
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	domain, err := s.pub.FreeDomain(r.Context(), r.URL.Query().Get("domain"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// With "Also answer www" the new site's twin (when free) is fixed in the same change.
	twin := ""
	if v := r.URL.Query().Get("www"); v == "1" || v == "true" {
		if twin, err = s.pub.FreeTwin(r.Context(), domain); err != nil {
			s.writeDomainError(w, r, err)
			return
		}
	}
	s.writeCFDNSPreview(w, r, domain, twin, requestedProxied)
}

func (s *Server) writeCFDNSPreview(w http.ResponseWriter, r *http.Request, domain, twin string, requestedProxied bool) {
	z, existing, desired, err := s.cfDNSPlanInputs(r.Context(), domain, twin, requestedProxied)
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	changes := cfDNSPlanChanges(existing, desired)
	writeJSON(w, http.StatusOK, cfDNSPreview{
		Domain: domain, Zone: cfDNSZone(z), Current: existing, Desired: desired,
		Changes: changes, HasChanges: len(changes) > 0,
		Confirm: cfDNSConfirmToken(domain, z, existing, desired),
	})
}

func (s *Server) applySiteCloudflareDNS(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	var in struct {
		Domain  string `json:"domain"`
		Confirm string `json:"confirm"`
		Proxied *bool  `json:"proxied"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	site, err := s.pub.Get(ctx, r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	confirm := strings.TrimSpace(in.Confirm)
	if confirm == "" {
		err = &cloudflare.Error{Code: cloudflare.CodeConfirmRequired}
		s.audited(r, "cloudflare.dns_apply", site.ID, err, map[string]any{"domain": strings.TrimSpace(in.Domain)})
		s.writeCloudflareError(w, r, err)
		return
	}
	requestedProxied := false
	if in.Proxied != nil {
		requestedProxied = *in.Proxied
	}
	s.cfDNSMu.Lock()
	defer s.cfDNSMu.Unlock()
	domain, err := cfOwnedDomain(site, in.Domain)
	var z cfZoneRef
	var existing, desired []cloudflare.DNSRecord
	if err == nil {
		z, existing, desired, err = s.cfDNSPlanInputs(ctx, domain, cfSiteTwin(site, domain), requestedProxied)
	}
	if err != nil {
		s.audited(r, "cloudflare.dns_apply", site.ID, err, map[string]any{"domain": strings.TrimSpace(in.Domain)})
		s.writeCloudflareError(w, r, err)
		return
	}
	changes := cfDNSPlanChanges(existing, desired)
	details := map[string]any{"domain": domain, "zone_id": z.ID, "zone_name": z.Name, "account_id": z.AccountID, "changes": changes}
	if confirm != cfDNSConfirmToken(domain, z, existing, desired) {
		err = &cloudflare.Error{Code: cloudflare.CodeDNSChanged}
		s.audited(r, "cloudflare.dns_apply", site.ID, err, details)
		s.writeCloudflareError(w, r, err)
		return
	}
	if len(changes) == 0 {
		writeJSON(w, http.StatusOK, cfDNSApplyResult{Domain: domain, Zone: cfDNSZone(z), Changed: false, Applied: []cfDNSChange{}})
		return
	}
	applied, aerr := s.applyCFDNSChanges(ctx, z, changes)
	details["completed"] = len(applied)
	s.audited(r, "cloudflare.dns_apply", site.ID, aerr, details)
	if aerr != nil {
		s.writeCloudflareError(w, r, aerr)
		return
	}
	s.requestReconcile()
	writeJSON(w, http.StatusOK, cfDNSApplyResult{Domain: domain, Zone: cfDNSZone(z), Changed: true, Applied: applied})
}

// cfDNSApplyTimeout bounds a confirmed apply once planning has finished, independent of the
// browser request: a closed tab must not leave a CNAME deleted without restoring it or
// skip the remaining records.
const cfDNSApplyTimeout = 2 * time.Minute

func cfDNSErrorCode(err error) string {
	if code := cloudflare.CodeOf(err); code != "" {
		return code
	}
	return cloudflare.CodeAPI
}

// applyCFDNSChanges applies a confirmed plan in a safe order: a CNAME at the exact name is
// deleted before any A/AAAA is created (Cloudflare forbids them side by side), stale address
// records are removed after the desired ones exist, and only record ids from the exact-name
// plan are passed to Cloudflare. If a CNAME was deleted and no new record could be created,
// the old CNAME is restored with its original content/TTL/proxy flag; a failed restore is
// reported as cloudflare.dns_restore_failed. Writes run on a context detached from the
// request with their own deadline.
func (s *Server) applyCFDNSChanges(ctx context.Context, z cfZoneRef, changes []cfDNSChange) ([]cfDNSChange, error) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfDNSApplyTimeout)
	defer cancel()
	applied := []cfDNSChange{}
	deletedCNAMEs := []cfDNSChange{}
	createsSucceeded := false
	restoreOnFailure := func(cause error) ([]cfDNSChange, error) {
		if createsSucceeded || len(deletedCNAMEs) == 0 {
			return applied, cause
		}
		for i := len(deletedCNAMEs) - 1; i >= 0; i-- {
			ch := deletedCNAMEs[i]
			if ch.Old == nil {
				continue
			}
			if _, err := s.cf.CreateDNSRecord(wctx, z.Token, z.ID, cloudflare.DNSRecordInput{
				Type: "CNAME", Name: ch.Old.Name, Content: ch.Old.Content, TTL: ch.Old.TTL, Proxied: ch.Old.Proxied,
			}); err != nil {
				return applied, &cloudflare.Error{Code: cloudflare.CodeDNSRestoreFailed,
					Params: map[string]any{"cause": cfDNSErrorCode(cause)}, Detail: err.Error()}
			}
		}
		kept := applied[:0]
		for _, ch := range applied {
			if ch.Op == "delete" && ch.Type == "CNAME" {
				continue
			}
			kept = append(kept, ch)
		}
		applied = kept
		return applied, cause
	}
	for _, ch := range changes {
		if ch.Op == "delete" && ch.Type == "CNAME" {
			if err := s.cf.DeleteDNSRecord(wctx, z.Token, z.ID, ch.RecordID); err != nil {
				return restoreOnFailure(err)
			}
			applied = append(applied, ch)
			deletedCNAMEs = append(deletedCNAMEs, ch)
		}
	}
	for _, ch := range changes {
		if ch.Op != "update" {
			continue
		}
		if ch.New == nil {
			return restoreOnFailure(&cloudflare.Error{Code: cloudflare.CodeAPI, Detail: "invalid update plan"})
		}
		if _, err := s.cf.UpdateDNSRecordContent(wctx, z.Token, z.ID, ch.RecordID, ch.New.Content); err != nil {
			return restoreOnFailure(err)
		}
		applied = append(applied, ch)
	}
	for _, ch := range changes {
		if ch.Op != "create" || ch.New == nil {
			continue
		}
		created, err := s.cf.CreateDNSRecord(wctx, z.Token, z.ID, cloudflare.DNSRecordInput{
			Type: ch.New.Type, Name: ch.New.Name, Content: ch.New.Content, TTL: ch.New.TTL, Proxied: ch.New.Proxied,
		})
		if err != nil {
			return restoreOnFailure(err)
		}
		createsSucceeded = true
		cp := ch
		if ch.New != nil {
			n := *ch.New
			if created.ID != "" {
				n.ID = created.ID
			}
			if created.Type != "" {
				n.Type = created.Type
			}
			if created.Content != "" {
				n.Content = canonicalCFContent(created.Type, created.Content)
			}
			if created.TTL > 0 {
				n.TTL = created.TTL
			}
			cp.New = &n
		}
		applied = append(applied, cp)
	}
	for _, ch := range changes {
		if ch.Op == "delete" && ch.Type != "CNAME" {
			if err := s.cf.DeleteDNSRecord(wctx, z.Token, z.ID, ch.RecordID); err != nil {
				return restoreOnFailure(err)
			}
			applied = append(applied, ch)
		}
	}
	return applied, nil
}
