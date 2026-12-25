package publish

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// Domain is a host name of a site.
type Domain struct {
	Name     string `json:"name"`    // ASCII (punycode)
	Display  string `json:"display"` // Unicode for display
	Primary  bool   `json:"primary"`
	Redirect bool   `json:"redirect"` // answers with 301 to the primary domain
	// Apex marks a registrable name (example.com): the panel offers www.<apex> next to it.
	Apex  bool   `json:"apex,omitempty"`
	Proxy string `json:"proxy_state"`
	TLS   string `json:"tls_state"`
	DNS   string `json:"dns_state"`
	// DNSDetail lists the addresses the domain resolves to.
	DNSDetail string `json:"dns_detail,omitempty"`
	// DNSPropagatingSince is when the active Cloudflare-correct record was first seen when
	// Cloudflare did not report a modified time (Unix milliseconds).
	DNSPropagatingSince *int64 `json:"dns_propagating_since,omitempty"`
	// TLSExpires (Unix milliseconds) and TLSIssuer describe the certificate last seen.
	TLSExpires *int64 `json:"tls_expires_at,omitempty"`
	TLSIssuer  string `json:"tls_issuer,omitempty"`
	// Behind Cloudflare's proxy: the edge certificate a visitor sees, why it failed, whether
	// the name is more than one level below its zone, and the origin certificate state.
	TLSEdge      string `json:"tls_edge_state,omitempty"`
	TLSEdgeError string `json:"tls_edge_error,omitempty"`
	TLSEdgeDeep  bool   `json:"tls_edge_deep,omitempty"`
	TLSEdgeZone  string `json:"tls_edge_zone,omitempty"`
	TLSOrigin    string `json:"tls_origin_state,omitempty"`
	CheckedAt    *int64 `json:"checked_at,omitempty"`
	Error        string `json:"last_error,omitempty"`
}

// Site is a site as the API shows it.
type Site struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	State            string   `json:"state"`
	MaintenanceUntil string   `json:"maintenance_until,omitempty"`
	OpensOn          string   `json:"opens_on"`
	ExpiresOn        string   `json:"expires_on"`
	Renewal          string   `json:"renewal"`
	DaysLeft         int      `json:"days_left"`
	Generation       int64    `json:"generation"`
	Fingerprint      string   `json:"fingerprint"`
	Domains          []Domain `json:"domains"`
	OwnerEmail       string   `json:"owner_email"`
	OwnerNotice      bool     `json:"owner_notice"`
	CreatedAt        int64    `json:"created_at"`
	UpdatedAt        int64    `json:"updated_at"`
	// DetailsVersion identifies the editable details (name, dates, owner and domains) for
	// optimistic concurrency. Observations such as health, certificates or a publication do
	// not change it.
	DetailsVersion string `json:"details_version"`
}

// DetailsVersionOf returns the version of the editable details of a site. Domain order and
// observed DNS/TLS fields are left out, so two equal details always hash equally.
func DetailsVersionOf(s Site) string {
	type domain struct {
		Name     string `json:"name"`
		Primary  bool   `json:"primary"`
		Redirect bool   `json:"redirect"`
	}
	type details struct {
		Name        string   `json:"name"`
		OpensOn     string   `json:"opens_on"`
		ExpiresOn   string   `json:"expires_on"`
		OwnerEmail  string   `json:"owner_email"`
		OwnerNotice bool     `json:"owner_notice"`
		Domains     []domain `json:"domains"`
	}
	ds := make([]domain, 0, len(s.Domains))
	for _, d := range s.Domains {
		ds = append(ds, domain{Name: d.Name, Primary: d.Primary, Redirect: d.Redirect})
	}
	slices.SortFunc(ds, func(a, b domain) int { return strings.Compare(a.Name, b.Name) })
	return revision.Of(details{Name: s.Name, OpensOn: s.OpensOn, ExpiresOn: s.ExpiresOn,
		OwnerEmail: s.OwnerEmail, OwnerNotice: s.OwnerNotice, Domains: ds})
}

// normalizeOwnerEmail trims and checks a single bare address; empty clears it.
func normalizeOwnerEmail(raw string) (string, error) {
	owner := strings.TrimSpace(raw)
	if owner == "" {
		return "", nil
	}
	if !validOwnerEmail(owner) {
		return "", refuse("site.invalid_owner_email", nil)
	}
	return owner, nil
}

func validOwnerEmail(s string) bool {
	if s == "" || len(s) > 254 || s != strings.TrimSpace(s) || strings.ContainsAny(s, "\r\n\t ") {
		return false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return false
	}
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || domain == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	return true
}

// PrimaryDomain returns the primary domain name.
func (s Site) PrimaryDomain() string {
	for _, d := range s.Domains {
		if d.Primary {
			return d.Name
		}
	}
	return ""
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 200 || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", refuse("site.invalid_name", nil)
	}
	return name, nil
}

func (p *Publisher) normalizeDomain(raw string) (string, error) {
	d, err := sites.NormalizeDomain(raw, p.panelHost, p.PreviewHost)
	if err != nil {
		var de *sites.DomainError
		if errors.As(err, &de) {
			params := map[string]any{}
			if de.Suggestion != "" {
				params["suggestion"] = de.Suggestion
			}
			return "", refuse(de.Code, params)
		}
		return "", err
	}
	return d, nil
}

// FreeDomain returns the stored form of a domain a new site could have, or why it cannot.
func (p *Publisher) FreeDomain(ctx context.Context, raw string) (string, error) {
	d, err := p.normalizeDomain(raw)
	if err != nil {
		return "", err
	}
	if taken, err := p.domainTaken(ctx, d, ""); err != nil {
		return "", err
	} else if taken {
		return "", refuse("domain.taken", nil)
	}
	return d, nil
}

// FreeTwin returns the stored form of a name's www twin (www.<apex> for an apex, the apex for
// www.<apex>), or "" when it has none or the twin already has a site.
func (p *Publisher) FreeTwin(ctx context.Context, name string) (string, error) {
	tw := sites.WWWTwin(name)
	if tw == "" {
		return "", nil
	}
	n, err := p.normalizeDomain(tw)
	if err != nil {
		return "", nil // a reserved name (the panel's own) is simply not added
	}
	if taken, err := p.domainTaken(ctx, n, ""); err != nil || taken {
		return "", err
	}
	return n, nil
}

func (p *Publisher) domainTaken(ctx context.Context, domain, exceptSite string) (bool, error) {
	var site string
	err := p.db.R.QueryRowContext(ctx, `SELECT site_id FROM site_domains WHERE domain = ?`, domain).Scan(&site)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && site != exceptSite, err
}

func parseDates(opens, expires string) (sites.Date, sites.Date, error) {
	o, err := sites.ParseDate(opens)
	if err != nil {
		return o, o, refuse("site.invalid_date", map[string]any{"field": "opens_on"})
	}
	e, err := sites.ParseDate(expires)
	if err != nil {
		return o, e, refuse("site.invalid_date", map[string]any{"field": "expires_on"})
	}
	if e.Before(o) {
		return o, e, refuse("site.expiry_before_opening", nil)
	}
	return o, e, nil
}

// CreateInput is what the new-site flow submits.
type CreateInput struct {
	Name        string
	Domain      string
	OpensOn     string // empty: today
	ExpiresOn   string
	ZipPath     string
	Source      string // the uploaded file's name, shown in the release list
	OwnerEmail  string
	OwnerNotice bool
	OnProgress  Progress
	// Redirects are the site's first redirect rules, checked before anything is uploaded and
	// published with its content (the bulk import brings them from the export's site.json).
	Redirects              []content.Redirect
	AllowExternalRedirects bool
	// WWW also adds the other spelling of a registrable name (www.<apex> for an apex, the apex
	// for www.<apex>) as an address that forwards to the main one, when no site has it.
	WWW bool
}

// Create publishes a new site from a ZIP. Nothing is visible until everything succeeded;
// on failure the domain stays free and partial objects are garbage-collected.
func (p *Publisher) Create(ctx context.Context, in CreateInput) (Site, Report, error) {
	name, err := validName(in.Name)
	if err != nil {
		return Site{}, Report{}, err
	}
	domain, err := p.normalizeDomain(in.Domain)
	if err != nil {
		return Site{}, Report{}, err
	}
	ownerEmail, err := normalizeOwnerEmail(in.OwnerEmail)
	if err != nil {
		return Site{}, Report{}, err
	}
	if in.OwnerNotice && ownerEmail == "" {
		return Site{}, Report{}, refuse("site.owner_email_required", nil)
	}
	if in.OpensOn == "" {
		in.OpensOn = p.today().String()
	}
	opens, expires, err := parseDates(in.OpensOn, in.ExpiresOn)
	if err != nil {
		return Site{}, Report{}, err
	}
	redirects := slices.Clone(in.Redirects)
	if redirects == nil {
		redirects = []content.Redirect{}
	}
	if err := checkRedirects(redirects, in.AllowExternalRedirects); err != nil {
		return Site{}, Report{}, err
	}
	if taken, err := p.domainTaken(ctx, domain, ""); err != nil {
		return Site{}, Report{}, err
	} else if taken {
		return Site{}, Report{}, refuse("domain.taken", nil)
	}
	twin := ""
	if in.WWW {
		if twin, err = p.FreeTwin(ctx, domain); err != nil {
			return Site{}, Report{}, err
		}
	}

	id := newSiteID()
	unlock := p.lock(id)
	defer unlock()
	discard := func() {
		// The site row does not exist: its objects, branches and index are unreachable.
		_ = os.RemoveAll(filepath.Join(p.contentDir, "sites", id))
	}
	files, rep, err := p.ingest(ctx, id, in.ZipPath, in.OnProgress)
	if err != nil {
		discard()
		return Site{}, rep, err
	}
	if err := ctx.Err(); err != nil {
		// Cancelled before the commit point: nothing becomes visible and the partial content goes.
		discard()
		return Site{}, rep, err
	}
	// Once the commit starts it is not cancelled: a request that ends now may still find the
	// site published, and the client checks for it before saying it was not created.
	commitCtx := context.WithoutCancel(ctx)
	now := p.now().UnixMilli()
	ownerNotice := 0
	if in.OwnerNotice {
		ownerNotice = 1
	}
	_, err = p.commit(commitCtx, id, 0, change{files: files, redirects: &redirects, reason: "create", source: in.Source, tx: func(t *sql.Tx) error {
		if _, err := t.ExecContext(commitCtx, `INSERT INTO sites (id, name, state, opens_on, expires_on, created_at, updated_at, owner_email, owner_notice)
			VALUES (?, ?, 'active', ?, ?, ?, ?, ?, ?)`, id, name, opens.String(), expires.String(), now, now, ownerEmail, ownerNotice); err != nil {
			return err
		}
		if _, err := t.ExecContext(commitCtx, `INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 1)`, domain, id); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return refuse("domain.taken", nil)
			}
			return err
		}
		if twin != "" {
			// Taken meanwhile by another site: the new site simply goes without it.
			if _, err := t.ExecContext(commitCtx, `INSERT OR IGNORE INTO site_domains (domain, site_id, is_primary, redirect) VALUES (?, ?, 0, 1)`, twin, id); err != nil {
				return err
			}
		}
		return insertRedirects(commitCtx, t, id, redirects)
	}})
	if err != nil {
		var n int
		if qerr := p.db.R.QueryRowContext(context.Background(), `SELECT count(*) FROM sites WHERE id = ?`, id).Scan(&n); qerr == nil && n == 0 {
			discard()
		}
		return Site{}, rep, err
	}
	s, err := p.Get(commitCtx, id)
	return s, rep, err
}

// ReplaceContent replaces every file of a site with the archive's content.
func (p *Publisher) ReplaceContent(ctx context.Context, id, zipPath, source string) (Report, error) {
	return p.DeployContent(ctx, id, zipPath, "replace", source)
}

// ReplaceContentProgress is ReplaceContent with a per-file progress callback.
func (p *Publisher) ReplaceContentProgress(ctx context.Context, id, zipPath, source string, onProgress Progress) (Report, error) {
	return p.DeployContentProgress(ctx, id, zipPath, "replace", source, onProgress)
}

// DeployContent replaces every file of a site with an archive's content, recording why
// (replace, url, git) and from where in the release catalog.
func (p *Publisher) DeployContent(ctx context.Context, id, zipPath, reason, source string) (Report, error) {
	return p.DeployContentProgress(ctx, id, zipPath, reason, source, nil)
}

// DeployContentProgress is DeployContent with a per-file progress callback.
func (p *Publisher) DeployContentProgress(ctx context.Context, id, zipPath, reason, source string, onProgress Progress) (Report, error) {
	unlock := p.lock(id)
	defer unlock()
	_, gen, err := p.CurrentIndex(ctx, id)
	if err != nil {
		return Report{}, err
	}
	files, rep, err := p.ingest(ctx, id, zipPath, onProgress)
	if err != nil {
		return rep, err
	}
	if err := p.applyMinifyIfEnabled(ctx, id, files, allChanged(files)); err != nil {
		return rep, err
	}
	_, err = p.commit(ctx, id, gen, change{files: files, reason: reason, source: source})
	return rep, err
}

// List returns every site, newest first.
func (p *Publisher) List(ctx context.Context) ([]Site, error) {
	return p.query(ctx, `deleted_at IS NULL ORDER BY created_at DESC`)
}

// Get returns one site.
func (p *Publisher) Get(ctx context.Context, id string) (Site, error) {
	list, err := p.query(ctx, `deleted_at IS NULL AND id = ?`, id)
	if err != nil {
		return Site{}, err
	}
	if len(list) == 0 {
		return Site{}, ErrNotFound
	}
	return list[0], nil
}

func (p *Publisher) query(ctx context.Context, where string, args ...any) ([]Site, error) {
	rows, err := p.db.R.QueryContext(ctx, `SELECT id, name, state, opens_on, expires_on, current_generation, source_fingerprint, created_at, updated_at, owner_email, owner_notice, maintenance, maintenance_until
		FROM sites WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	out := []Site{}
	idx := map[string]int{}
	today := p.today()
	nowMs := p.now().UnixMilli()
	for rows.Next() {
		var s Site
		var ownerNotice, maintenance int
		var maintenanceUntil int64
		if err := rows.Scan(&s.ID, &s.Name, &s.State, &s.OpensOn, &s.ExpiresOn, &s.Generation, &s.Fingerprint, &s.CreatedAt, &s.UpdatedAt, &s.OwnerEmail, &ownerNotice, &maintenance, &maintenanceUntil); err != nil {
			rows.Close()
			return nil, err
		}
		s.OwnerNotice = ownerNotice != 0
		s.State = EffectiveState(s.State, maintenance, maintenanceUntil, nowMs)
		if s.State == "maintenance" && maintenanceUntil > 0 {
			s.MaintenanceUntil = maintenanceUntilString(maintenanceUntil)
		}
		if e, err := sites.ParseDate(s.ExpiresOn); err == nil {
			s.Renewal, s.DaysLeft = sites.Renewal(today, e)
		}
		s.Domains = []Domain{}
		idx[s.ID] = len(out)
		out = append(out, s)
	}
	rows.Close()
	if len(out) == 0 {
		return out, nil
	}
	drows, err := p.db.R.QueryContext(ctx, `SELECT domain, site_id, is_primary, redirect, proxy_state, tls_state, dns_state, dns_detail,
		dns_propagating_since, tls_expires_at, tls_issuer, tls_edge_state, tls_edge_error, tls_edge_deep, tls_edge_zone, tls_origin_state,
		checked_at, last_error FROM site_domains ORDER BY is_primary DESC, domain`)
	if err != nil {
		return nil, err
	}
	defer drows.Close()
	for drows.Next() {
		var d Domain
		var site string
		var edgeDeep int
		var propagatingSince int64
		if err := drows.Scan(&d.Name, &site, &d.Primary, &d.Redirect, &d.Proxy, &d.TLS, &d.DNS, &d.DNSDetail,
			&propagatingSince, &d.TLSExpires, &d.TLSIssuer, &d.TLSEdge, &d.TLSEdgeError, &edgeDeep, &d.TLSEdgeZone, &d.TLSOrigin,
			&d.CheckedAt, &d.Error); err != nil {
			return nil, err
		}
		d.TLSEdgeDeep = edgeDeep != 0
		if propagatingSince > 0 {
			d.DNSPropagatingSince = &propagatingSince
		}
		if i, ok := idx[site]; ok {
			d.Display = sites.DisplayDomain(d.Name)
			d.Apex = sites.IsApex(d.Name)
			out[i].Domains = append(out[i].Domains, d)
		}
	}
	if err := drows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].DetailsVersion = DetailsVersionOf(out[i])
	}
	return out, nil
}

// DomainInput is one domain in a details update.
type DomainInput struct {
	Name     string `json:"name"`
	Primary  bool   `json:"primary"`
	Redirect bool   `json:"redirect"`
}

// DetailsInput updates a site's details. Nil fields are left unchanged.
type DetailsInput struct {
	Name           *string        `json:"name"`
	OpensOn        *string        `json:"opens_on"`
	ExpiresOn      *string        `json:"expires_on"`
	Domains        *[]DomainInput `json:"domains"`
	OwnerEmail     *string        `json:"owner_email"`
	OwnerNotice    *bool          `json:"owner_notice"`
	DetailsVersion string         `json:"details_version"`
}

// UpdateDetails changes name, dates and domains for trusted internal callers.
func (p *Publisher) UpdateDetails(ctx context.Context, id string, in DetailsInput) (Site, error) {
	return p.updateDetails(ctx, id, in, false)
}

// UpdateDetailsVersion changes name, dates and domains only when the caller read the same
// details version. A missing or stale version gets a conflict carrying the current site.
func (p *Publisher) UpdateDetailsVersion(ctx context.Context, id string, in DetailsInput) (Site, error) {
	return p.updateDetails(ctx, id, in, true)
}

func (p *Publisher) updateDetails(ctx context.Context, id string, in DetailsInput, check bool) (Site, error) {
	unlock := p.lock(id)
	defer unlock()
	cur, err := p.Get(ctx, id)
	if err != nil {
		return Site{}, err
	}
	if check && (in.DetailsVersion == "" || in.DetailsVersion != cur.DetailsVersion) {
		return Site{}, revision.NewConflict(map[string]any{"site": cur})
	}
	name, opens, expires := cur.Name, cur.OpensOn, cur.ExpiresOn
	if in.Name != nil {
		if name, err = validName(*in.Name); err != nil {
			return Site{}, err
		}
	}
	if in.OpensOn != nil {
		opens = *in.OpensOn
	}
	if in.ExpiresOn != nil {
		expires = *in.ExpiresOn
	}
	ownerEmail, ownerNotice := cur.OwnerEmail, cur.OwnerNotice
	if in.OwnerEmail != nil {
		if ownerEmail, err = normalizeOwnerEmail(*in.OwnerEmail); err != nil {
			return Site{}, err
		}
	}
	if in.OwnerNotice != nil {
		ownerNotice = *in.OwnerNotice
	}
	if ownerNotice && ownerEmail == "" {
		return Site{}, refuse("site.owner_email_required", nil)
	}
	o, e, err := parseDates(opens, expires)
	if err != nil {
		return Site{}, err
	}
	var domains []DomainInput
	if in.Domains != nil {
		primaries := 0
		seen := map[string]bool{}
		for _, d := range *in.Domains {
			n, err := p.normalizeDomain(d.Name)
			if err != nil {
				return Site{}, err
			}
			if seen[n] {
				return Site{}, refuse("domain.duplicate", nil)
			}
			seen[n] = true
			if taken, err := p.domainTaken(ctx, n, id); err != nil {
				return Site{}, err
			} else if taken {
				return Site{}, refuse("domain.taken", map[string]any{"domain": n})
			}
			if d.Primary {
				primaries++
				d.Redirect = false
			}
			domains = append(domains, DomainInput{Name: n, Primary: d.Primary, Redirect: d.Redirect})
		}
		if primaries != 1 || len(domains) > maxDomains {
			return Site{}, refuse("domain.primary_required", nil)
		}
	}
	noticeInt := 0
	if ownerNotice {
		noticeInt = 1
	}
	err = p.db.Tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `UPDATE sites SET name = ?, opens_on = ?, expires_on = ?, owner_email = ?, owner_notice = ?, updated_at = ? WHERE id = ?`,
			name, o.String(), e.String(), ownerEmail, noticeInt, p.now().UnixMilli(), id); err != nil {
			return err
		}
		if domains == nil {
			return nil
		}
		// Domains that stay keep what was observed about them (DNS, certificate).
		keep := map[string]bool{}
		for _, d := range domains {
			keep[d.Name] = true
		}
		for _, d := range cur.Domains {
			if !keep[d.Name] {
				if _, err := t.ExecContext(ctx, `DELETE FROM site_domains WHERE domain = ? AND site_id = ?`, d.Name, id); err != nil {
					return err
				}
			}
		}
		// One primary per site is a unique index: clear it before setting the new one.
		if _, err := t.ExecContext(ctx, `UPDATE site_domains SET is_primary = 0 WHERE site_id = ?`, id); err != nil {
			return err
		}
		for _, d := range domains {
			res, err := t.ExecContext(ctx, `INSERT INTO site_domains (domain, site_id, is_primary, redirect) VALUES (?, ?, ?, ?)
				ON CONFLICT(domain) DO UPDATE SET is_primary = excluded.is_primary, redirect = excluded.redirect
				WHERE site_domains.site_id = excluded.site_id`, d.Name, id, d.Primary, d.Redirect)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return refuse("domain.taken", map[string]any{"domain": d.Name})
			}
		}
		return nil
	})
	if err != nil {
		return Site{}, err
	}
	if domains != nil {
		if err := p.WriteManifest(ctx, id); err != nil {
			return Site{}, err
		}
	}
	return p.Get(ctx, id)
}

// maxDomains is how many addresses one site may have.
const maxDomains = 20

// Extension describes the effect of "extend by one year".
type Extension struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ExtendOneYear adds one calendar year to the expiry date (dryRun only computes it).
func (p *Publisher) ExtendOneYear(ctx context.Context, id string, dryRun bool) (Extension, error) {
	unlock := p.lock(id)
	defer unlock()
	cur, err := p.Get(ctx, id)
	if err != nil {
		return Extension{}, err
	}
	from, err := sites.ParseDate(cur.ExpiresOn)
	if err != nil {
		return Extension{}, err
	}
	ext := Extension{From: from.String(), To: from.AddYear().String()}
	if dryRun {
		return ext, nil
	}
	_, err = p.db.W.ExecContext(ctx, `UPDATE sites SET expires_on = ?, updated_at = ? WHERE id = ? AND expires_on = ?`,
		ext.To, p.now().UnixMilli(), id, ext.From)
	return ext, err
}

// SetState suspends or resumes a site. Files, domains and backups are untouched. It also ends
// a maintenance period, if one was active.
func (p *Publisher) SetState(ctx context.Context, id, state string) error {
	if state != manifest.StateActive && state != manifest.StateSuspended {
		return refuse("site.invalid_state", nil)
	}
	unlock := p.lock(id)
	defer unlock()
	res, err := p.db.W.ExecContext(ctx, `UPDATE sites SET state = ?, maintenance = 0, maintenance_until = 0, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, state, p.now().UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return p.WriteManifest(ctx, id)
}

// SetMaintenance puts an active site (or one already in maintenance) behind the maintenance
// page, optionally until the given time. The base state stays active so origin returns to the
// site by itself when the time passes; a suspended site is resumed or maintained separately.
func (p *Publisher) SetMaintenance(ctx context.Context, id string, until *time.Time) error {
	unlock := p.lock(id)
	defer unlock()
	cur, err := p.Get(ctx, id)
	if err != nil {
		return err
	}
	if cur.State == manifest.StateSuspended {
		return refuse("site.invalid_state", nil)
	}
	var untilMs int64
	if until != nil {
		if !until.After(p.now()) {
			return refuse("site.invalid_maintenance_until", nil)
		}
		untilMs = until.UTC().UnixMilli()
	}
	res, err := p.db.W.ExecContext(ctx, `UPDATE sites SET maintenance = 1, maintenance_until = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, untilMs, p.now().UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return p.WriteManifest(ctx, id)
}

// checkRedirects validates a whole set of rules and fills in default codes.
func checkRedirects(rules []content.Redirect, allowExternal bool) error {
	if len(rules) > 1000 {
		return refuse("redirect.too_many", map[string]any{"max": 1000})
	}
	from := map[string]bool{}
	for i, r := range rules {
		if r.Code == 0 {
			rules[i].Code, r.Code = 301, 301
		}
		if err := r.Validate(); err != nil {
			return refuse("redirect.invalid", map[string]any{"index": i})
		}
		if strings.HasPrefix(r.To, "https://") && !allowExternal {
			return refuse("redirect.external_disabled", map[string]any{"index": i})
		}
		key := content.RedirectKey(r.From)
		if from[key] {
			return refuse("redirect.duplicate", map[string]any{"index": i})
		}
		from[key] = true
	}
	for i, r := range rules {
		target, _, _ := strings.Cut(r.To, "?")
		if target == r.From || from[target] {
			return refuse("redirect.loop", map[string]any{"index": i})
		}
	}
	return nil
}

// RedirectsVersion returns the version of a complete redirect rule list. The order of rules
// is part of it because the list is shown and saved as a whole.
func RedirectsVersion(rules []content.Redirect) string {
	type rule struct {
		From string `json:"from"`
		To   string `json:"to"`
		Code int    `json:"code"`
	}
	out := make([]rule, 0, len(rules))
	for _, r := range rules {
		code := r.Code
		if code == 0 {
			code = 301
		}
		out = append(out, rule{From: r.From, To: r.To, Code: code})
	}
	return revision.Of(out)
}

// SetRedirects replaces a site's redirect rules for trusted internal callers.
func (p *Publisher) SetRedirects(ctx context.Context, id string, rules []content.Redirect, allowExternal bool) error {
	return p.setRedirects(ctx, id, "", false, rules, allowExternal)
}

// SetRedirectsVersion replaces the complete redirect rule list only when the caller read the
// same version. A missing or stale version gets a conflict carrying the current rules.
func (p *Publisher) SetRedirectsVersion(ctx context.Context, id, version string, rules []content.Redirect, allowExternal bool) error {
	return p.setRedirects(ctx, id, version, true, rules, allowExternal)
}

func (p *Publisher) setRedirects(ctx context.Context, id, version string, check bool, rules []content.Redirect, allowExternal bool) error {
	if err := checkRedirects(rules, allowExternal); err != nil {
		return err
	}
	unlock := p.lock(id)
	defer unlock()
	ix, gen, err := p.CurrentIndex(ctx, id)
	if err != nil {
		return err
	}
	if ix == nil {
		return ErrNotFound
	}
	if check {
		cur, err := p.redirects(ctx, id)
		if err != nil {
			return err
		}
		if cur == nil {
			cur = []content.Redirect{}
		}
		curVer := RedirectsVersion(cur)
		if version == "" || version != curVer {
			return revision.NewConflict(map[string]any{"redirects": cur, "version": curVer})
		}
	}
	_, err = p.commit(ctx, id, gen, change{files: ix.Files, dirs: ix.Dirs, redirects: &rules, reason: "redirects", tx: func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `DELETE FROM site_redirects WHERE site_id = ?`, id); err != nil {
			return err
		}
		return insertRedirects(ctx, t, id, rules)
	}})
	return err
}

// insertRedirects stores a site's rules in their order.
func insertRedirects(ctx context.Context, t *sql.Tx, id string, rules []content.Redirect) error {
	for i, r := range rules {
		if _, err := t.ExecContext(ctx, `INSERT INTO site_redirects (site_id, from_path, to_target, code, position) VALUES (?, ?, ?, ?, ?)`,
			id, r.From, r.To, r.Code, i); err != nil {
			return err
		}
	}
	return nil
}

// Redirects returns a site's rules.
func (p *Publisher) Redirects(ctx context.Context, id string) ([]content.Redirect, error) {
	if _, err := p.Get(ctx, id); err != nil {
		return nil, err
	}
	r, err := p.redirects(ctx, id)
	if r == nil {
		r = []content.Redirect{}
	}
	return r, err
}

// Delete removes a suspended site after the caller typed its name or primary domain.
// Content is removed by garbage collection; backups follow their own retention.
func (p *Publisher) Delete(ctx context.Context, id, confirmation string) error {
	unlock := p.lock(id)
	defer unlock()
	s, err := p.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.State != manifest.StateSuspended {
		return refuse("site.delete_active", nil)
	}
	c := strings.TrimSpace(confirmation)
	primary := s.PrimaryDomain()
	if c == "" || (c != s.Name && !strings.EqualFold(c, primary) && !strings.EqualFold(c, sites.DisplayDomain(primary))) {
		return refuse("site.delete_confirmation", nil)
	}
	err = p.db.Tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `UPDATE sites SET deleted_at = ?, updated_at = ? WHERE id = ?`, p.now().UnixMilli(), p.now().UnixMilli(), id); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM site_domains WHERE site_id = ?`, id); err != nil {
			return err
		}
		_, err := t.ExecContext(ctx, `DELETE FROM site_redirects WHERE site_id = ?`, id)
		return err
	})
	if err != nil {
		return err
	}
	return p.WriteManifest(ctx, id)
}
