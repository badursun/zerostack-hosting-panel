package control

import (
	"context"
	"crypto/rand"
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
	formsTurnstileWidgetsKey     = "forms.turnstile_widgets"
	formsTurnstileIntentsKey     = "forms.turnstile_intents"
	turnstileFreeWidgetLimit     = 20
	turnstileWidgetDomainLimit   = 10
	// turnstileIntentGrace keeps a pending intent for a short while after a lost answer, in case
	// Cloudflare's list is slow to show the widget. After that, a missing marked name means no
	// widget was created and the intent can be dropped.
	turnstileIntentGrace = 10 * time.Minute
)

// zeroStackWidgetNameRe matches legacy "ZeroStack N" widgets and new ones with an installation
// marker in the name, e.g. "ZeroStack 1 [zs:<marker>]". Cloudflare names are free text up to 254
// characters and need not be unique, so the marker is the only way to tell our own unfinished
// creation from another installation's widget (or from a widget made by hand).
var zeroStackWidgetNameRe = regexp.MustCompile(`^ZeroStack ([1-9][0-9]*)(?: \[zs:([^\]\s]+)\])?$`)

func widgetLogicalName(name string) string {
	if m := zeroStackWidgetNameRe.FindStringSubmatch(name); m != nil {
		return "ZeroStack " + m[1]
	}
	return name
}

func widgetMarker(name string) string {
	if m := zeroStackWidgetNameRe.FindStringSubmatch(name); len(m) > 2 {
		return m[2]
	}
	return ""
}

func turnstileIntentName(logical, marker string) string {
	if marker == "" {
		return logical
	}
	return logical + " [zs:" + marker + "]"
}

func newTurnstileMarker() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// formsTurnstileIntent is written before a widget is created. If the create answer is lost or
// saving its ownership fails, a retry looks for exactly this name and adopts only one match.
type formsTurnstileIntent struct {
	AccountID           string `json:"account_id"`
	CloudflareAccountID string `json:"cloudflare_account_id"`
	WidgetName          string `json:"widget_name"`
	Marker              string `json:"marker"`
	CreatedAt           int64  `json:"created_at"`
}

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
	Domains       []string                       `json:"domains"`
	Enabled       bool                           `json:"enabled"`
	SiteKey       string                         `json:"site_key"`
	SecretSet     bool                           `json:"secret_set"`
	Problem       string                         `json:"problem"`
	OrphanWarning bool                           `json:"orphan_warning,omitempty"`
	Assignment    *formsTurnstileAssignmentView  `json:"assignment,omitempty"`
	Cloudflare    formsTurnstileCloudflareStatus `json:"cloudflare"`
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
	OrphanWarning  bool     `json:"orphan_warning,omitempty"`

	cloudflareName string
	recovered      bool
	cleanupIntent  bool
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

func (s *Server) loadSettingMap(ctx context.Context, key string, out any) error {
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && strings.TrimSpace(raw) == "" {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}

func (s *Server) saveSettingMap(ctx context.Context, key string, m any) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, string(raw), time.Now().UnixMilli())
	return err
}

func (s *Server) loadTurnstileAssignments(ctx context.Context) (map[string]formsTurnstileAssignment, error) {
	out := map[string]formsTurnstileAssignment{}
	return out, s.loadSettingMap(ctx, formsTurnstileAssignmentsKey, &out)
}

func (s *Server) saveTurnstileAssignments(ctx context.Context, m map[string]formsTurnstileAssignment) error {
	return s.saveSettingMap(ctx, formsTurnstileAssignmentsKey, m)
}

// ownTurnstileWidgets are the widgets this installation made, by site key. The value is the actual
// Cloudflare name (legacy widgets have the plain "ZeroStack N" name). The name alone proves nothing:
// a second installation on the same Cloudflare account calls its widgets the same.
func (s *Server) ownTurnstileWidgets(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	return out, s.loadSettingMap(ctx, formsTurnstileWidgetsKey, &out)
}

func (s *Server) loadTurnstileIntents(ctx context.Context) (map[string]formsTurnstileIntent, error) {
	out := map[string]formsTurnstileIntent{}
	return out, s.loadSettingMap(ctx, formsTurnstileIntentsKey, &out)
}

// forgetTurnstileIntent removes a pending creation intent for one site, if there is one.
func (s *Server) forgetTurnstileIntent(ctx context.Context, siteID string) error {
	intents, err := s.loadTurnstileIntents(ctx)
	if err != nil {
		return err
	}
	if _, ok := intents[siteID]; !ok {
		return nil
	}
	delete(intents, siteID)
	return s.saveSettingMap(ctx, formsTurnstileIntentsKey, intents)
}

// turnstileCreateRejected reports whether Cloudflare definitely refused a widget creation, so no
// widget exists. Structured 4xx answers (permission, token, invalid body, limit) are refusals;
// timeouts, connection errors, 5xx answers and unreadable 2xx answers are ambiguous.
func turnstileCreateRejected(err error) bool {
	var ce *cloudflare.Error
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Code {
	case cloudflare.CodeMissingPermission, cloudflare.CodeTokenInvalid, cloudflare.CodeRateLimited,
		cloudflare.CodePlanUnsupported, cloudflare.CodeZoneMissing:
		return true
	case cloudflare.CodeAPI:
		status, ok := ce.Params["status"].(int)
		return ok && status >= 400 && status < 500
	}
	return false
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

// turnstileZone tells which Cloudflare account serves the site: the one with its zone, or else the first
// connected one, because a widget also works for domains that are not at Cloudflare. While an account cannot be
// read nothing is guessed, the zone could be there.
func turnstileZone(site publish.Site, zones []cfZoneRef, missing []string, problems []cfAccountProblem) (cfZoneRef, bool) {
	if z, ok := selectTurnstileZone(site, zones); ok {
		return z, true
	}
	if len(zones) == 0 || len(missing) > 0 || len(problems) > 0 {
		return cfZoneRef{}, false
	}
	return zones[0], true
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
	z, ok := turnstileZone(site, zones, missing, problems)
	if !ok {
		if len(missing) > 0 {
			st.MissingPermissions = missing
			st.Reason = cloudflare.CodeMissingPermission
		} else if len(problems) > 0 {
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
	secretSet := s.forms.TurnstileSecretSet(ctx, site.ID)
	problem, err := s.turnstileProblem(ctx, site.ID, info.Settings.TurnstileSiteKey, secretSet)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	cfStatus, accounts, err := s.turnstileAccountStatus(ctx, site)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	intents, err := s.loadTurnstileIntents(ctx)
	if err != nil {
		return formsTurnstileStatus{}, err
	}
	_, pending := intents[site.ID]
	view := formsTurnstileStatus{
		Domains: siteDomainNames(site), Enabled: info.Settings.TurnstileSiteKey != "",
		SiteKey: info.Settings.TurnstileSiteKey, SecretSet: secretSet,
		Problem: problem, OrphanWarning: pending, Cloudflare: cfStatus,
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

// turnstileWidgetDesiredDomains are the domains of all sites that have their place on a widget, and those
// given. A site that switched Turnstile off keeps its place: switching it on again needs no room.
func (s *Server) turnstileWidgetDesiredDomains(ctx context.Context, sitekey string, assignments map[string]formsTurnstileAssignment, excludeSite string, siteDomains []string) ([]string, error) {
	list := slices.Clone(siteDomains)
	for id, a := range assignments {
		if a.Sitekey != sitekey || sitekey == "" || id == excludeSite {
			continue
		}
		site, err := s.pub.Get(ctx, id)
		if errors.Is(err, publish.ErrNotFound) {
			continue // deleted
		}
		if err != nil {
			return nil, err
		}
		list = append(list, siteDomainNames(site)...)
	}
	return widgetNames(list), nil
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

// widgetNames are the names a widget needs for the given domains. Cloudflare accepts a widget on every
// subdomain of its names, and it has room for only a few: with example.com there is no need for
// www.example.com.
func widgetNames(domains []string) []string {
	all := sortedDomains(domains)
	return slices.DeleteFunc(slices.Clone(all), func(d string) bool {
		return slices.ContainsFunc(all, func(parent string) bool { return strings.HasSuffix(d, "."+parent) })
	})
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
	domains := widgetNames(siteDomainNames(site))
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
	zones, missing, problems := s.collectCFZones(ctx, accounts)
	cfAccountID := acct.ID
	if z, ok := turnstileZone(site, zones, missing, problems); ok && z.Zone.Account.ID != "" {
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
	own, err := s.ownTurnstileWidgets(ctx)
	if err != nil {
		return plan, cfAccount{}, "", err
	}
	intents, err := s.loadTurnstileIntents(ctx)
	if err != nil {
		return plan, cfAccount{}, "", err
	}
	intent, pendingIntent := intents[site.ID]
	warning := pendingIntent
	var recovered *cloudflare.TurnstileWidget
	if pendingIntent && intent.AccountID == acct.ID && intent.CloudflareAccountID == cfAccountID &&
		intent.WidgetName != "" && intent.Marker != "" {
		full := turnstileIntentName(intent.WidgetName, intent.Marker)
		var matches []cloudflare.TurnstileWidget
		for _, w := range widgets {
			if w.Name == full {
				matches = append(matches, w)
			}
		}
		switch len(matches) {
		case 1:
			recovered = &matches[0]
		case 0:
			if time.Since(time.UnixMilli(intent.CreatedAt)) >= turnstileIntentGrace {
				if ferr := s.forgetTurnstileIntent(context.WithoutCancel(ctx), site.ID); ferr != nil {
					s.log.Warn("could not clear Turnstile intent", "site", site.ID, "error", ferr)
				} else {
					pendingIntent = false
					warning = false
				}
			}
		}
	}
	managed := widgetsByName(widgets)
	// Only widgets that this installation made, plus a single widget that matches a pending
	// intent's exact name (that is our own creation whose answer was lost). The site's current
	// widget comes first, then the recovered one, then the other owned widgets.
	candidates := []cloudflare.TurnstileWidget{}
	for _, w := range managed {
		if own[w.Sitekey] != "" {
			candidates = append(candidates, w)
		}
	}
	if recovered != nil && !slices.ContainsFunc(candidates, func(w cloudflare.TurnstileWidget) bool { return w.Sitekey == recovered.Sitekey }) {
		candidates = append(candidates, *recovered)
	}
	assignmentKey, recoveredKey := "", ""
	if a, ok := assignments[site.ID]; ok {
		assignmentKey = a.Sitekey
	}
	if recovered != nil {
		recoveredKey = recovered.Sitekey
	}
	rank := func(w cloudflare.TurnstileWidget) int {
		if assignmentKey != "" && w.Sitekey == assignmentKey {
			return 0
		}
		if recoveredKey != "" && w.Sitekey == recoveredKey {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(candidates, func(x, y cloudflare.TurnstileWidget) int { return rank(x) - rank(y) })
	chosen := false
	var oldDomains, newDomains []string
	for _, w := range candidates {
		desired, derr := s.turnstileWidgetDesiredDomains(ctx, w.Sitekey, assignments, site.ID, domains)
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
		plan.WidgetName = widgetLogicalName(w.Name)
		plan.cloudflareName = w.Name
		plan.recovered = recovered != nil && w.Sitekey == recovered.Sitekey
		plan.cleanupIntent = plan.recovered
		if plan.recovered {
			warning = false
		}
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
		plan.cloudflareName = ""
		plan.recovered = false
		plan.cleanupIntent = false
		oldDomains = []string{}
		newDomains = domains
	}
	added, removed := domainDifference(oldDomains, newDomains)
	plan.OrphanWarning = pendingIntent && warning && !plan.recovered
	plan.AccountID = acct.ID
	plan.AccountLabel = acct.Label
	plan.OldDomains = oldDomains
	plan.NewDomains = newDomains
	plan.AddedDomains = added
	plan.RemovedDomains = removed
	h := sha256.Sum256([]byte(strings.Join([]string{
		site.ID, plan.AccountID, plan.Action, plan.WidgetName, plan.WidgetSitekey,
		strconv.FormatBool(plan.NewWidget), strings.Join(plan.OldDomains, ","), strings.Join(plan.NewDomains, ","),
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
		marker, merr := newTurnstileMarker()
		if merr != nil {
			err = merr
			break
		}
		intents, ierr := s.loadTurnstileIntents(ctx)
		if ierr == nil {
			intents[site.ID] = formsTurnstileIntent{
				AccountID: acct.ID, CloudflareAccountID: cfAccountID,
				WidgetName: plan.WidgetName, Marker: marker, CreatedAt: time.Now().UnixMilli(),
			}
			ierr = s.saveSettingMap(context.WithoutCancel(ctx), formsTurnstileIntentsKey, intents)
		}
		if ierr != nil {
			err = ierr
			break
		}
		cloudName := turnstileIntentName(plan.WidgetName, marker)
		widget, err = s.cf.CreateTurnstileWidget(ctx, acct.Token, cfAccountID, cloudName, plan.NewDomains)
		if err != nil && turnstileCreateRejected(err) {
			if ferr := s.forgetTurnstileIntent(context.WithoutCancel(ctx), site.ID); ferr != nil {
				s.log.Warn("could not clear Turnstile intent after refusal", "site", site.ID, "error", ferr)
			}
		}
		if err == nil && widget.Sitekey != "" {
			if widget.Name == "" {
				widget.Name = cloudName
			}
			// Noted at once: whatever fails after this, the widget is known as ours.
			own, oerr := s.ownTurnstileWidgets(ctx)
			if oerr == nil {
				own[widget.Sitekey] = widget.Name
				oerr = s.saveSettingMap(context.WithoutCancel(ctx), formsTurnstileWidgetsKey, own)
			}
			err = oerr
		}
	case "update_widget":
		name := plan.cloudflareName
		if name == "" {
			if own, oerr := s.ownTurnstileWidgets(ctx); oerr == nil && own[plan.WidgetSitekey] != "" {
				name = own[plan.WidgetSitekey]
			}
		}
		if name == "" {
			name = plan.WidgetName
		}
		widget, err = s.cf.UpdateTurnstileWidget(ctx, acct.Token, cfAccountID, plan.WidgetSitekey, name, plan.NewDomains)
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
			widget = fillTurnstileWidget(got, widget)
		}
	}
	// GET returns the secret for a widget; rotate is the fallback if an adopted widget's Get
	// ever leaves it out. The widget was created for this installation and is not in use yet.
	if err == nil && widget.Secret == "" && widget.Sitekey != "" && plan.recovered {
		got, rerr := s.cf.RotateTurnstileSecret(ctx, acct.Token, cfAccountID, widget.Sitekey)
		if rerr == nil {
			widget = fillTurnstileWidget(got, widget)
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
	if err := s.finishTurnstileOwnership(ctx, site.ID, plan, widget); err != nil {
		s.audited(r, "forms.turnstile_setup", site.ID, err, details)
		s.writeDomainError(w, r, err)
		return
	}
	if hadOld && oldAssignment.Sitekey != "" && oldAssignment.Sitekey != widget.Sitekey {
		if uerr := s.updateTurnstileWidgetDomains(ctx, oldAssignment, assignments); uerr != nil {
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

// fillTurnstileWidget keeps fields that a secret-only answer left out.
func fillTurnstileWidget(got, prev cloudflare.TurnstileWidget) cloudflare.TurnstileWidget {
	if got.Sitekey == "" {
		got.Sitekey = prev.Sitekey
	}
	if got.Name == "" {
		got.Name = prev.Name
	}
	if got.Mode == "" {
		got.Mode = prev.Mode
	}
	if got.Domains == nil {
		got.Domains = prev.Domains
	}
	return got
}

// finishTurnstileOwnership records the actual (possibly marked) Cloudflare name of the widget and
// removes the pending creation intent once the site has it safely. A failure leaves the intent so
// that the next attempt can adopt the same widget.
func (s *Server) finishTurnstileOwnership(ctx context.Context, siteID string, plan formsTurnstilePlan, widget cloudflare.TurnstileWidget) error {
	own, err := s.ownTurnstileWidgets(ctx)
	if err != nil {
		return err
	}
	name := widget.Name
	if name == "" {
		name = plan.cloudflareName
	}
	if name != "" && own[widget.Sitekey] != name {
		own[widget.Sitekey] = name
		if err := s.saveSettingMap(ctx, formsTurnstileWidgetsKey, own); err != nil {
			return err
		}
	}
	if plan.Action == "create_widget" || plan.cleanupIntent {
		intents, err := s.loadTurnstileIntents(ctx)
		if err != nil {
			return err
		}
		if _, ok := intents[siteID]; ok {
			delete(intents, siteID)
			if err := s.saveSettingMap(ctx, formsTurnstileIntentsKey, intents); err != nil {
				return err
			}
		}
	}
	return nil
}

// updateTurnstileWidgetDomains gives a shared widget the domains of the sites that have their place on it.
// One that nobody needs any more is removed, because an account has room for only a few. Widgets that this
// installation did not make are never touched.
func (s *Server) updateTurnstileWidgetDomains(ctx context.Context, a formsTurnstileAssignment, assignments map[string]formsTurnstileAssignment) error {
	own, err := s.ownTurnstileWidgets(ctx)
	if err != nil {
		return err
	}
	name := own[a.Sitekey]
	if name == "" {
		return nil
	}
	domains, err := s.turnstileWidgetDesiredDomains(ctx, a.Sitekey, assignments, "", nil)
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
	if len(domains) == 0 {
		if err := s.cf.DeleteTurnstileWidget(ctx, acct.Token, a.CloudflareAccountID, a.Sitekey); err != nil {
			return err
		}
		delete(own, a.Sitekey)
		return s.saveSettingMap(ctx, formsTurnstileWidgetsKey, own)
	}
	_, err = s.cf.UpdateTurnstileWidget(ctx, acct.Token, a.CloudflareAccountID, a.Sitekey, name, domains)
	return err
}

// syncTurnstileAfterFormsChange gives up the place on a shared widget when a site gets keys of its own.
// Switching Turnstile off keeps the place, so nothing changes at Cloudflare then.
func (s *Server) syncTurnstileAfterFormsChange(ctx context.Context, siteID, newKey string) {
	if newKey == "" {
		return
	}
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	// Keys entered by hand (or a saved key) settle the site; a pending creation warning must not
	// outlive the choice.
	if err := s.forgetTurnstileIntent(ctx, siteID); err != nil {
		s.log.Warn("could not clear Turnstile intent", "site", siteID, "error", err)
	}
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		s.log.Warn("could not load Turnstile assignments", "site", siteID, "error", err)
		return
	}
	if a, ok := assignments[siteID]; ok && a.Sitekey != newKey {
		s.leaveTurnstileWidget(ctx, siteID, a, assignments)
	}
}

// leaveTurnstileWidget forgets the place first: a domain that stays at Cloudflare for now does no harm.
func (s *Server) leaveTurnstileWidget(ctx context.Context, siteID string, a formsTurnstileAssignment, assignments map[string]formsTurnstileAssignment) {
	delete(assignments, siteID)
	if err := s.saveTurnstileAssignments(ctx, assignments); err != nil {
		s.log.Warn("could not save Turnstile assignments", "site", siteID, "error", err)
		return
	}
	if err := s.updateTurnstileWidgetDomains(ctx, a, assignments); err != nil {
		s.log.Warn("could not update Turnstile widget domains", "site", siteID, "error", err)
	}
}

// syncTurnstileSiteDomains updates the shared widget when a site's domains change. Visitors on a domain
// that the widget does not know cannot send the form, so a failure is shown in the panel until the site is
// set up again.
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
	if err := s.updateTurnstileWidgetDomains(ctx, a, assignments); err != nil {
		s.log.Warn("could not update Turnstile widget domains", "site", siteID, "error", err)
		s.forms.SetTurnstileProblem(ctx, siteID, forms.TurnstileProblemDomains)
		return
	}
	if p, err := s.forms.TurnstileProblem(ctx, siteID); err == nil && p == forms.TurnstileProblemDomains {
		s.forms.ClearTurnstileProblem(ctx, siteID)
	}
}

// turnstileAfterSiteDeleted gives up the place of a deleted site.
func (s *Server) turnstileAfterSiteDeleted(ctx context.Context, siteID string) {
	s.turnstileMu.Lock()
	defer s.turnstileMu.Unlock()
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err != nil {
		s.log.Warn("could not load Turnstile assignments", "site", siteID, "error", err)
		return
	}
	if a, ok := assignments[siteID]; ok {
		s.leaveTurnstileWidget(ctx, siteID, a, assignments)
	}
}

// turnstileProblem is what keeps the check of a site from working, "" when nothing is known.
func (s *Server) turnstileProblem(ctx context.Context, siteID, siteKey string, secretSet bool) (string, error) {
	if siteKey == "" {
		return "", nil
	}
	problem, err := s.forms.TurnstileProblem(ctx, siteID)
	if err != nil || problem != "" {
		return problem, err
	}
	if !secretSet {
		return forms.TurnstileProblemMissingSecret, nil
	}
	// A site that came back from a backup has its key, but may have lost its place on the widget.
	own, err := s.ownTurnstileWidgets(ctx)
	if err != nil || own[siteKey] == "" {
		return "", err
	}
	assignments, err := s.loadTurnstileAssignments(ctx)
	if err == nil && assignments[siteID].Sitekey != siteKey {
		problem = forms.TurnstileProblemDomains
	}
	return problem, err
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
