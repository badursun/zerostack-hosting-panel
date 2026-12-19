package control

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

const (
	formsTurnstileAssignmentsKey = "forms.turnstile_assignments"
	turnstileFreeWidgetLimit     = 20
	turnstileWidgetDomainLimit   = 10
)

var zeroStackWidgetNameRe = regexp.MustCompile(`^ZeroStack ([1-9][0-9]*)$`)

// formsTurnstileAssignment records which shared ZeroStack widget a site uses. It never holds
// a secret: secrets live encrypted in the secrets table under forms.TurnstileSecretName.
type formsTurnstileAssignment struct {
	AccountID           string `json:"account_id"`            // connected Cloudflare account row id
	CloudflareAccountID string `json:"cloudflare_account_id"` // account id in the Cloudflare API
	Sitekey             string `json:"sitekey"`
	WidgetName          string `json:"widget_name"`
}

type formsTurnstileCloudflareStatus struct {
	Configured         bool     `json:"configured"`
	Ready              bool     `json:"ready"`
	AccountID          string   `json:"account_id,omitempty"`
	AccountLabel       string   `json:"account_label,omitempty"`
	Reason             string   `json:"reason,omitempty"`
	MissingPermissions []string `json:"missing_permissions"`
}

type formsTurnstileAssignmentView struct {
	AccountID    string `json:"account_id"`
	AccountLabel string `json:"account_label,omitempty"`
	WidgetName   string `json:"widget_name"`
	Sitekey      string `json:"sitekey"`
	Managed      bool   `json:"managed"`
}

type formsTurnstileStatus struct {
	Domains    []string                       `json:"domains"`
	Enabled    bool                           `json:"enabled"`
	SiteKey    string                         `json:"site_key"`
	SecretSet  bool                           `json:"secret_set"`
	Problem    string                         `json:"problem"`
	Assignment *formsTurnstileAssignmentView  `json:"assignment,omitempty"`
	Cloudflare formsTurnstileCloudflareStatus `json:"cloudflare"`
}

type formsTurnstilePlan struct {
	Confirm        string   `json:"confirm"`
	AccountID      string   `json:"account_id"`
	AccountLabel   string   `json:"account_label"`
	Action         string   `json:"action"` // create_widget | update_widget | unchanged
	WidgetName     string   `json:"widget_name"`
	WidgetSitekey  string   `json:"widget_sitekey,omitempty"`
	NewWidget      bool     `json:"new_widget"`
	OldDomains     []string `json:"old_domains"`
	NewDomains     []string `json:"new_domains"`
	AddedDomains   []string `json:"added_domains"`
	RemovedDomains []string `json:"removed_domains"`
}

func (s *Server) formsTurnstileRoutes() []route {
	return []route{
		{http.MethodGet, "/api/sites/{id}/forms/turnstile", true, s.getSiteFormsTurnstile},
		{http.MethodPost, "/api/sites/{id}/forms/turnstile/preview", true, s.previewSiteFormsTurnstile},
		{http.MethodPost, "/api/sites/{id}/forms/turnstile/apply", true, s.applySiteFormsTurnstile},
		{http.MethodPost, "/api/sites/{id}/forms/turnstile/test", true, s.testSiteFormsTurnstile},
	}
}

func (s *Server) writeTurnstileError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *forms.Error
	if errors.As(err, &fe) {
		s.writeFormsError(w, r, err)
		return
	}
	s.writeCloudflareError(w, r, err)
}

func (s *Server) loadTurnstileAssignments(ctx context.Context) (map[string]formsTurnstileAssignment, error) {
	out := map[string]formsTurnstileAssignment{}
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, formsTurnstileAssignmentsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]formsTurnstileAssignment{}
		}
	}
	return out, nil
}

func (s *Server) saveTurnstileAssignments(ctx context.Context, m map[string]formsTurnstileAssignment) error {
	if m == nil {
		m = map[string]formsTurnstileAssignment{}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		formsTurnstileAssignmentsKey, string(raw), time.Now().UnixMilli())
	return err
}

func siteDomainNames(site publish.Site) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, d := range site.Domains {
		n, ok := cloudflare.NormalizeHost(d.Name)
		if ok && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// selectTurnstileZone finds the connected Cloudflare zone that owns one of the site's
// domains (the primary first).
func selectTurnstileZone(site publish.Site, zones []cfZoneRef) (cfZoneRef, bool) {
	ordered := append([]publish.Domain(nil), site.Domains...)
	slices.SortStableFunc(ordered, func(a, b publish.Domain) int {
		if a.Primary == b.Primary {
			return 0
		}
		if a.Primary {
			return -1
		}
		return 1
	})
	for _, d := range ordered {
		if z, ok := matchCFZone(d.Name, zones); ok {
			return z, true
		}
	}
	return cfZoneRef{}, false
}

func cloudflareAccountByID(accounts []cfAccount, id string) (cfAccount, bool) {
	for _, a := range accounts {
		if a.ID == id {
			return a, true
		}
	}
	return cfAccount{}, false
}

// turnstileAccountStatus reports whether a connected Cloudflare account can set up Turnstile
// for the site. It never fails the panel on Cloudflare errors; it names the reason instead.
func (s *Server) turnstileAccountStatus(ctx context.Context, site publish.Site) (formsTurnstileCloudflareStatus, []cfAccount, error) {
	st := formsTurnstileCloudflareStatus{MissingPermissions: []string{}}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return st, nil, err
	}
	if len(accounts) == 0 {
		st.Reason = cloudflare.CodeNotConfigured
		return st, accounts, nil
	}
	st.Configured = true
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	if len(missing) > 0 {
		st.MissingPermissions = missing
		st.Reason = cloudflare.CodeMissingPermission
		return st, accounts, nil
	}
	z, ok := selectTurnstileZone(site, zones)
	if !ok {
		if len(problems) > 0 {
			st.Reason = problems[0].Error
		} else {
			st.Reason = cloudflare.CodeNoZone
		}
		return st, accounts, nil
	}
	acct, ok := cloudflareAccountByID(accounts, z.AccountID)
	if !ok || acct.Token == "" {
		st.Reason = cloudflare.CodeTokenInvalid
		return st, accounts, nil
	}
	st.Ready = true
	st.AccountID = acct.ID
	st.AccountLabel = acct.Label
	return st, accounts, nil
}

func (s *Server) turnstileStatusView(ctx context.Context, site publish.Site) (formsTurnstileStatus, error) {
	info, err := s.forms.SiteByID(ctx, site.ID)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	problem, err := s.forms.TurnstileProblem(ctx, site.ID)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	secretSet := s.forms.TurnstileSecretSet(ctx, site.ID)
	if info.Settings.TurnstileSiteKey == "" {
		problem = ""
	} else if !secretSet && problem == "" {
		problem = forms.TurnstileProblemMissingSecret
	}
	cfStatus, accounts, err := s.turnstileAccountStatus(ctx, site)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	view := formsTurnstileStatus{
		Domains: siteDomainNames(site), Enabled: info.Settings.TurnstileSiteKey != "",
		SiteKey: info.Settings.TurnstileSiteKey, SecretSet: secretSet,
		Problem: problem, Cloudflare: cfStatus,
	}
	if a, ok := assignments[site.ID]; ok && a.Sitekey != "" {
		label := ""
		if acct, found := cloudflareAccountByID(accounts, a.AccountID); found {
			label = acct.Label
		}
		view.Assignment = &formsTurnstileAssignmentView{
			AccountID: a.AccountID, AccountLabel: label, WidgetName: a.WidgetName, Sitekey: a.Sitekey,
			Managed: zeroStackWidgetNameRe.MatchString(a.WidgetName),
		}
	}
	return view, nil
}

func (s *Server) getSiteFormsTurnstile(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	view, err := s.turnstileStatusView(r.Context(), site)
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// turnstileWidgetDesiredDomains is the union of the site's domains (when given) and all
// non-deleted sites whose settings currently use widgetSitekey.
func (s *Server) turnstileWidgetDesiredDomains(ctx context.Context, widgetSitekey, excludeSite string, siteDomains []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	add := func(list ...string) {
		for _, h := range list {
			if n, ok := cloudflare.NormalizeHost(h); ok && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	if widgetSitekey != "" {
		rows, err := s.db.R.QueryContext(ctx, `SELECT id, forms_settings FROM sites WHERE deleted_at IS NULL`)
		if err != nil {
			return nil, err
		}
		type use struct{ id, sitekey string }
		var uses []use
		for rows.Next() {
			var id string
			var raw sql.NullString
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return nil, err
			}
			if id == excludeSite || !raw.Valid {
				continue
			}
			var st struct {
				TurnstileSiteKey string `json:"turnstile_site_key"`
			}
			if json.Unmarshal([]byte(raw.String), &st) == nil && st.TurnstileSiteKey == widgetSitekey {
				uses = append(uses, use{id, st.TurnstileSiteKey})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, u := range uses {
			drows, err := s.db.R.QueryContext(ctx, `SELECT domain FROM site_domains WHERE site_id = ?`, u.id)
			if err != nil {
				return nil, err
			}
			for drows.Next() {
				var d string
				if err := drows.Scan(&d); err != nil {
					drows.Close()
					return nil, err
				}
				add(d)
			}
			drows.Close()
			if err := drows.Err(); err != nil {
				return nil, err
			}
		}
	}
	add(siteDomains...)
	sort.Strings(out)
	return out, nil
}

func sortedDomains(list []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, h := range list {
		if n, ok := cloudflare.NormalizeHost(h); ok && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func domainDifference(a, b []string) (added, removed []string) {
	added, removed = []string{}, []string{}
	inA, inB := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		inA[x] = true
	}
	for _, x := range b {
		inB[x] = true
		if !inA[x] {
			added = append(added, x)
		}
	}
	for _, x := range a {
		if !inB[x] {
			removed = append(removed, x)
		}
	}
	return added, removed
}

func widgetsByName(widgets []cloudflare.TurnstileWidget) []cloudflare.TurnstileWidget {
	managed := []cloudflare.TurnstileWidget{}
	for _, w := range widgets {
		if zeroStackWidgetNameRe.MatchString(w.Name) {
			managed = append(managed, w)
		}
	}
	sort.SliceStable(managed, func(i, j int) bool {
		ni, _ := strconv.Atoi(zeroStackWidgetNameRe.FindStringSubmatch(managed[i].Name)[1])
		nj, _ := strconv.Atoi(zeroStackWidgetNameRe.FindStringSubmatch(managed[j].Name)[1])
		if ni == nj {
			return managed[i].Sitekey < managed[j].Sitekey
		}
		return ni < nj
	})
	return managed
}

// buildTurnstilePlan chooses the shared ZeroStack widget for a site and lists exactly what
// would change at Cloudflare. It never chooses a widget whose name is not ZeroStack N.
func (s *Server) buildTurnstilePlan(ctx context.Context, site publish.Site) (formsTurnstilePlan, cfAccount, string, error) {
	var plan formsTurnstilePlan
	domains := siteDomainNames(site)
	if len(domains) > turnstileWidgetDomainLimit {
		return plan, cfAccount{}, "", &forms.Error{Code: "forms.turnstile_too_many_domains", Params: map[string]any{"max": turnstileWidgetDomainLimit}}
	}
	cfStatus, accounts, err := s.turnstileAccountStatus(ctx, site)
	if err != nil {
		return plan, cfAccount{}, "", err
	}
	if !cfStatus.Configured {
		return plan, cfAccount{}, "", &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
	}
	if !cfStatus.Ready {
		switch cfStatus.Reason {
		case cloudflare.CodeMissingPermission:
			permission := "zone_read"
			if len(cfStatus.MissingPermissions) > 0 {
				permission = cfStatus.MissingPermissions[0]
			}
			return plan, cfAccount{}, "", &cloudflare.Error{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": permission}}
		case cloudflare.CodeTokenInvalid, cloudflare.CodeNoZone, cloudflare.CodeAPI, cloudflare.CodeTimeout:
			return plan, cfAccount{}, "", &cloudflare.Error{Code: cfStatus.Reason}
		default:
			if cfStatus.Reason != "" {
				return plan, cfAccount{}, "", &cloudflare.Error{Code: cfStatus.Reason}
			}
			return plan, cfAccount{}, "", &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
		}
	}
	acct, ok := cloudflareAccountByID(accounts, cfStatus.AccountID)
	if !ok || acct.Token == "" {
		return plan, cfAccount{}, "", &cloudflare.Error{Code: cloudflare.CodeTokenInvalid}
	}
	// Find the Cloudflare account id from the matching zone (fallback to the local row id for
	// test doubles whose zones omit account).
	zones, _, _ := s.collectCFZones(ctx, accounts)
	cfAccountID := acct.ID
	if z, ok := selectTurnstileZone(site, zones); ok && z.Zone.Account.ID != "" {
		cfAccountID = z.Zone.Account.ID
	}
	widgets, err := s.cf.ListTurnstileWidgets(ctx, acct.Token, cfAccountID)
	if err != nil {
		return plan, cfAccount{}, "", err
	}
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		return plan, cfAccount{}, "", err
	}
	managed := widgetsByName(widgets)
	bySitekey := map[string]cloudflare.TurnstileWidget{}
	for _, w := range managed {
		bySitekey[w.Sitekey] = w
	}
	candidates := []cloudflare.TurnstileWidget{}
	if a, ok := assignments[site.ID]; ok {
		if w, exists := bySitekey[a.Sitekey]; exists {
			candidates = append(candidates, w)
		}
	}
	for _, w := range managed {
		if len(candidates) == 0 || candidates[0].Sitekey != w.Sitekey {
			skip := false
			for _, c := range candidates {
				if c.Sitekey == w.Sitekey {
					skip = true
					break
				}
			}
			if !skip {
				candidates = append(candidates, w)
			}
		}
	}
	chosen := false
	var oldDomains, newDomains []string
	for _, w := range candidates {
		desired, derr := s.turnstileWidgetDesiredDomains(ctx, w.Sitekey, site.ID, domains)
		if derr != nil {
			return plan, cfAccount{}, "", derr
		}
		if len(desired) > turnstileWidgetDomainLimit {
			continue
		}
		chosen = true
		oldDomains = sortedDomains(w.Domains)
		newDomains = desired
		plan.WidgetSitekey = w.Sitekey
		plan.WidgetName = w.Name
		if slices.Equal(oldDomains, newDomains) {
			plan.Action = "unchanged"
		} else {
			plan.Action = "update_widget"
		}
		break
	}
	if !chosen {
		if len(widgets) >= turnstileFreeWidgetLimit {
			return plan, cfAccount{}, "", &forms.Error{Code: "forms.turnstile_no_space", Params: map[string]any{"max": turnstileFreeWidgetLimit}}
		}
		used := map[int]bool{}
		for _, w := range managed {
			n, _ := strconv.Atoi(zeroStackWidgetNameRe.FindStringSubmatch(w.Name)[1])
			used[n] = true
		}
		next := 1
		for used[next] {
			next++
		}
		plan.Action = "create_widget"
		plan.NewWidget = true
		plan.WidgetName = fmt.Sprintf("ZeroStack %d", next)
		plan.WidgetSitekey = ""
		oldDomains = []string{}
		newDomains = domains
	}
	added, removed := domainDifference(oldDomains, newDomains)
	plan.AccountID = acct.ID
	plan.AccountLabel = acct.Label
	plan.OldDomains = oldDomains
	plan.NewDomains = newDomains
	plan.AddedDomains = added
	plan.RemovedDomains = removed
	h := sha256.Sum256([]byte(strings.Join([]string{
		site.ID, plan.AccountID, plan.Action, plan.WidgetName, plan.WidgetSitekey,
		strconv.FormatBool(plan.NewWidget), strings.Join(plan.NewDomains, ","),
	}, "|")))
	plan.Confirm = hex.EncodeToString(h[:8])
	return plan, acct, cfAccountID, nil
}

func (s *Server) previewSiteFormsTurnstile(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	plan, _, _, err := s.buildTurnstilePlan(r.Context(), site)
	if err != nil {
		s.writeTurnstileError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) applySiteFormsTurnstile(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	extendDeadlines(w)
	var in struct {
		Confirm string `json:"confirm"`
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
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	plan, acct, cfAccountID, err := s.buildTurnstilePlan(ctx, site)
	if err != nil {
		s.writeTurnstileError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Confirm) == "" || strings.TrimSpace(in.Confirm) != plan.Confirm {
		cerr := &forms.Error{Code: "forms.turnstile_changed"}
		s.audited(r, "forms.turnstile_setup", site.ID, cerr, map[string]any{"account_id": plan.AccountID})
		s.writeFormsError(w, r, cerr)
		return
	}
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	oldAssignment, hadOld := assignments[site.ID]
	var widget cloudflare.TurnstileWidget
	switch plan.Action {
	case "create_widget":
		widget, err = s.cf.CreateTurnstileWidget(ctx, acct.Token, cfAccountID, plan.WidgetName, plan.NewDomains)
	case "update_widget":
		widget, err = s.cf.UpdateTurnstileWidget(ctx, acct.Token, cfAccountID, plan.WidgetSitekey, plan.WidgetName, plan.NewDomains)
	default:
		widget, err = s.cf.GetTurnstileWidget(ctx, acct.Token, cfAccountID, plan.WidgetSitekey)
	}
	details := map[string]any{
		"account_id": acct.ID, "action": plan.Action, "new_widget": plan.NewWidget,
		"widget_name": plan.WidgetName, "domains": len(plan.NewDomains),
		"added": len(plan.AddedDomains), "removed": len(plan.RemovedDomains),
	}
	if err == nil && widget.Secret == "" && widget.Sitekey != "" {
		got, gerr := s.cf.GetTurnstileWidget(ctx, acct.Token, cfAccountID, widget.Sitekey)
		if gerr == nil {
			widget = got
		}
	}
	if err == nil && (widget.Sitekey == "" || widget.Secret == "") {
		err = &cloudflare.Error{Code: cloudflare.CodeAPI, Detail: "turnstile widget response is incomplete"}
	}
	if err != nil {
		s.audited(r, "forms.turnstile_setup", site.ID, err, details)
		s.writeTurnstileError(w, r, err)
		return
	}
	cur, err := s.forms.SiteByID(ctx, site.ID)
	if err != nil {
		s.audited(r, "forms.turnstile_setup", site.ID, err, details)
		s.writeFormsError(w, r, err)
		return
	}
	settings := cur.Settings
	settings.TurnstileSiteKey = widget.Sitekey
	secret := widget.Secret
	if _, err := s.forms.UpdateSiteForms(ctx, site.ID, nil, &settings, &secret); err != nil {
		s.audited(r, "forms.turnstile_setup", site.ID, err, details)
		s.writeFormsError(w, r, err)
		return
	}
	assignments[site.ID] = formsTurnstileAssignment{
		AccountID: acct.ID, CloudflareAccountID: cfAccountID,
		Sitekey: widget.Sitekey, WidgetName: plan.WidgetName,
	}
	if err := s.saveTurnstileAssignments(ctx, assignments); err != nil {
		s.audited(r, "forms.turnstile_setup", site.ID, err, details)
		s.writeDomainError(w, r, err)
		return
	}
	if hadOld && oldAssignment.Sitekey != "" && oldAssignment.Sitekey != widget.Sitekey {
		if uerr := s.updateTurnstileWidgetDomains(ctx, oldAssignment); uerr != nil {
			s.log.Warn("could not update the previous Turnstile widget", "site", site.ID, "error", uerr)
		}
	}
	s.audited(r, "forms.turnstile_setup", site.ID, nil, details)
	view, err := s.turnstileStatusView(ctx, site)
	if err != nil {
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// updateTurnstileWidgetDomains keeps a shared widget's domain list in step with the sites
// that currently use it. It only ever updates a ZeroStack-owned widget.
func (s *Server) updateTurnstileWidgetDomains(ctx context.Context, a formsTurnstileAssignment) error {
	if a.Sitekey == "" || !zeroStackWidgetNameRe.MatchString(a.WidgetName) {
		return nil
	}
	domains, err := s.turnstileWidgetDesiredDomains(ctx, a.Sitekey, "", nil)
	if err != nil {
		return err
	}
	if len(domains) > turnstileWidgetDomainLimit {
		return &forms.Error{Code: "forms.turnstile_too_many_domains", Params: map[string]any{"max": turnstileWidgetDomainLimit}}
	}
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return err
	}
	acct, ok := cloudflareAccountByID(accounts, a.AccountID)
	if !ok || acct.Token == "" {
		return &cloudflare.Error{Code: cloudflare.CodeTokenInvalid}
	}
	cfAccountID := a.CloudflareAccountID
	if cfAccountID == "" {
		cfAccountID = acct.ID
	}
	_, err = s.cf.UpdateTurnstileWidget(ctx, acct.Token, cfAccountID, a.Sitekey, a.WidgetName, domains)
	return err
}

// syncTurnstileAfterFormsChange updates the shared widget after Turnstile was switched on,
// off or to a manual key. Best effort: the settings change itself must not fail on Cloudflare.
func (s *Server) syncTurnstileAfterFormsChange(ctx context.Context, siteID, oldKey, newKey string) {
	if oldKey == newKey {
		return
	}
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		s.log.Warn("could not load Turnstile assignments", "site", siteID, "error", err)
		return
	}
	a, ok := assignments[siteID]
	if !ok {
		return
	}
	if err := s.updateTurnstileWidgetDomains(ctx, a); err != nil {
		s.log.Warn("could not update Turnstile widget domains", "site", siteID, "error", err)
	}
	if newKey != "" && newKey != a.Sitekey {
		// The site moved to a manual key: forget the shared widget assignment. Turning the
		// site off (newKey empty) keeps the assignment so the keys stay known.
		delete(assignments, siteID)
		if err := s.saveTurnstileAssignments(ctx, assignments); err != nil {
			s.log.Warn("could not save Turnstile assignments", "site", siteID, "error", err)
		}
	}
}

// syncTurnstileSiteDomains updates the shared widget when a site's domains change.
func (s *Server) syncTurnstileSiteDomains(ctx context.Context, siteID string) {
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		s.log.Warn("could not load Turnstile assignments", "site", siteID, "error", err)
		return
	}
	a, ok := assignments[siteID]
	if !ok {
		return
	}
	if err := s.updateTurnstileWidgetDomains(ctx, a); err != nil {
		s.log.Warn("could not update Turnstile widget domains", "site", siteID, "error", err)
	}
}

// turnstileAfterSiteDeleted removes a deleted site's domains from its shared widget and
// forgets its assignment.
func (s *Server) turnstileAfterSiteDeleted(ctx context.Context, siteID string) {
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		s.log.Warn("could not load Turnstile assignments", "site", siteID, "error", err)
		return
	}
	a, ok := assignments[siteID]
	if !ok {
		return
	}
	if err := s.updateTurnstileWidgetDomains(ctx, a); err != nil {
		s.log.Warn("could not update Turnstile widget domains", "site", siteID, "error", err)
	}
	delete(assignments, siteID)
	if err := s.saveTurnstileAssignments(ctx, assignments); err != nil {
		s.log.Warn("could not save Turnstile assignments", "site", siteID, "error", err)
	}
}

func (s *Server) testSiteFormsTurnstile(w http.ResponseWriter, r *http.Request) {
	if s.formsUnavailable(w, r) {
		return
	}
	var in struct {
		SiteKey string `json:"site_key"`
		Secret  string `json:"secret"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	siteID := r.PathValue("id")
	if _, err := s.pub.Get(ctx, siteID); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	secret := strings.TrimSpace(in.Secret)
	usedStored := false
	if secret == "" {
		if s.secrets != nil {
			if stored, err := s.secrets.Get(ctx, forms.TurnstileSecretName(siteID)); err == nil {
				secret = strings.TrimSpace(stored)
				usedStored = true
			}
		}
	}
	details := map[string]any{"stored_secret": usedStored}
	if secret == "" {
		cerr := &forms.Error{Code: "forms.turnstile_secret_invalid"}
		s.audited(r, "forms.turnstile_test", siteID, cerr, details)
		s.writeFormsError(w, r, cerr)
		return
	}
	err := s.forms.VerifyTurnstileSecret(ctx, secret)
	if err == nil && usedStored {
		s.forms.ClearTurnstileProblem(ctx, siteID)
	}
	var code string
	if errors.Is(err, forms.ErrTurnstileSecretInvalid) {
		err = &forms.Error{Code: "forms.turnstile_secret_invalid"}
		code = "forms.turnstile_secret_invalid"
	} else if errors.Is(err, forms.ErrTurnstileUnreachable) {
		err = &forms.Error{Code: "forms.turnstile_unreachable"}
		code = "forms.turnstile_unreachable"
	}
	if code != "" {
		details["error"] = code
	}
	s.audited(r, "forms.turnstile_test", siteID, err, details)
	if err != nil {
		if code != "" {
			status := http.StatusUnprocessableEntity
			if code == "forms.turnstile_unreachable" {
				status = http.StatusBadGateway
			}
			writeError(w, status, code, nil)
			return
		}
		s.writeFormsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
