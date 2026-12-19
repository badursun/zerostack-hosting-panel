package mail

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
)

func (e *testEnv) setOwner(id, email string, notice bool) {
	e.t.Helper()
	noticeInt := 0
	if notice {
		noticeInt = 1
	}
	if _, err := e.db.W.Exec(`UPDATE sites SET owner_email = ?, owner_notice = ? WHERE id = ?`, email, noticeInt, id); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) messageRecipients() []string {
	e.t.Helper()
	rows, err := e.db.R.Query(`SELECT recipient FROM mail_messages ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestOwnerTemplatesHaveNoPanelLinkOrInternalInfo(t *testing.T) {
	data := OwnerRenewalData{Site: "Cedar Gallery", Domain: "gallery.example.com", Expires: "25 December 2026", DaysLeft: 7, DaysAgo: 2}
	for _, lang := range []string{"en", "tr"} {
		for _, th := range []string{"30", "7", "1", "expired"} {
			subject, text, html, err := RenderTemplate(lang, OwnerTemplateName(th), data)
			if err != nil {
				t.Fatalf("%s/%s: %v", lang, th, err)
			}
			all := strings.ToLower(subject + "\n" + text + "\n" + html)
			for _, bad := range []string{"panel.example.com", "open the panel", "paneli aç", "panelden", "panelinde", "http://", "https://"} {
				if strings.Contains(all, bad) {
					t.Errorf("%s/%s contains internal/panel text %q:\n%s", lang, th, bad, all)
				}
			}
			if !strings.Contains(text, "Cedar Gallery") || !strings.Contains(text, "gallery.example.com") || !strings.Contains(text, "25 December 2026") {
				t.Errorf("%s/%s missing site details: %q", lang, th, text)
			}
			if strings.Contains(html, "<a ") {
				t.Errorf("%s/%s owner html has a link", lang, th)
			}
		}
	}
}

func TestPlanOwnerNoticesSeparateFromAdminAndDigest(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings("admin@example.com"))
	ctx := context.Background()
	// Three sites due on the same day so the admin reminders would be folded into a digest.
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-25")
	e.addSite("s_2", "Beta", "beta.example.com", "2026-12-25")
	e.addSite("s_3", "Gamma", "gamma.example.com", "2026-12-25")
	e.setOwner("s_1", "owner-a@example.com", true)
	e.setOwner("s_2", "owner-b@example.com", true)
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) // 7 days left

	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Digests != 1 || res.Events != 2 || res.Messages != 3 {
		t.Fatalf("plan: %+v", res)
	}
	if got := e.eventState("digest:2026-12-18"); got != "pending" {
		t.Fatalf("digest state: %q", got)
	}
	for _, id := range []string{"s_1", "s_2"} {
		key := OwnerEventKey(id, "2026-12-25", "7")
		if got := e.eventState(key); got != "pending" {
			t.Fatalf("%s owner event state: %q", id, got)
		}
	}
	if e.eventCount(OwnerEventKey("s_3", "2026-12-25", "7")) != 0 {
		t.Fatal("owner notice created without owner_notice")
	}
	if got := e.messageRecipients(); len(got) != 3 || got[0] != "admin@example.com" || got[1] != "owner-a@example.com" || got[2] != "owner-b@example.com" {
		t.Fatalf("recipients: %v", got)
	}
	// Running the planner again never sends the same event or message twice.
	res, err = e.svc.PlanReminders(ctx)
	if err != nil || res.Events != 0 || res.Messages != 0 || res.Digests != 0 {
		t.Fatalf("second plan: %+v %v", res, err)
	}
	if err := e.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	texts := append([]string(nil), f.texts...)
	recips := append([]string(nil), f.recips...)
	subjects := append([]string(nil), f.subjects...)
	f.mu.Unlock()
	if len(texts) != 3 {
		t.Fatalf("mails: %d %v", len(texts), texts)
	}
	foundAdmin, foundOwner := false, 0
	for i, text := range texts {
		if recips[i] == "admin@example.com" {
			foundAdmin = true
			if !strings.Contains(text, "https://panel.example.com") {
				t.Errorf("admin digest lost panel link: %q", text)
			}
			continue
		}
		foundOwner++
		lower := strings.ToLower(text)
		if strings.Contains(lower, "panel") || strings.Contains(lower, "http") {
			t.Errorf("owner mail contains internal/panel text: %q (subject %q)", text, subjects[i])
		}
		if !strings.Contains(text, "expires on") || !strings.Contains(text, "7 days") {
			t.Errorf("owner mail text: %q", text)
		}
	}
	if !foundAdmin || foundOwner != 2 {
		t.Fatalf("admin=%v owner=%d texts=%v", foundAdmin, foundOwner, texts)
	}
	// The owner messages are not part of the digest event.
	var digested int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM notification_events WHERE key LIKE 'owner-renewal:%' AND state = 'digested'`).Scan(&digested); err != nil || digested != 0 {
		t.Fatalf("owner events digested: %d %v", digested, err)
	}
}

func TestOwnerNoticesWithoutAdminRecipientsAndWhenTurnedOff(t *testing.T) {
	f := &fakeResend{}
	st := resendSettings()
	st.Recipients = nil
	e, _ := setupResendEnv(t, f, st)
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-25")
	e.setOwner("s_1", "owner@example.com", true)
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || res.Messages != 1 || e.eventCount("renewal:s_1:2026-12-25:7") != 0 {
		t.Fatalf("owner-only plan: %+v admin event=%d", res, e.eventCount("renewal:s_1:2026-12-25:7"))
	}
	// If the owner notice is switched off before delivery, nothing is sent.
	e.setOwner("s_1", "owner@example.com", false)
	if err := e.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if f.count() != 0 {
		t.Fatalf("sent an owner notice after it was turned off: %d", f.count())
	}
	var state string
	if err := e.db.R.QueryRow(`SELECT state FROM mail_messages WHERE recipient = 'owner@example.com'`).Scan(&state); err != nil || state != "failed" {
		t.Fatalf("message state: %q %v", state, err)
	}
}

func TestOwnerNoticeCatchUpAndExpiredNotDuplicated(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2027-01-27")
	e.setOwner("s_1", "owner@example.com", true)
	// Jump to 5 days left: only 7 owner notice is queued, 30 is skipped.
	e.now = time.Date(2027, 1, 22, 9, 0, 0, 0, time.UTC)
	res, err := e.svc.PlanReminders(ctx)
	if err != nil || res.Events != 2 || e.eventState(OwnerEventKey("s_1", "2027-01-27", "7")) != "pending" || e.eventState(OwnerEventKey("s_1", "2027-01-27", "30")) != "skipped" {
		t.Fatalf("owner catch-up: %+v %v", res, err)
	}
	// Day after expiry: one expired owner notice, then none on the following day.
	e.now = time.Date(2027, 1, 28, 9, 0, 0, 0, time.UTC)
	res, err = e.svc.PlanReminders(ctx)
	if err != nil || e.eventState(OwnerEventKey("s_1", "2027-01-27", "expired")) != "pending" {
		t.Fatalf("owner expired: %+v %v", res, err)
	}
	e.now = time.Date(2027, 1, 29, 9, 0, 0, 0, time.UTC)
	res, err = e.svc.PlanReminders(ctx)
	if err != nil || res.Events != 0 || res.Messages != 0 {
		t.Fatalf("owner expired spam: %+v %v", res, err)
	}
	if err := e.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	texts := append([]string(nil), f.texts...)
	f.mu.Unlock()
	ownerMails := 0
	for _, text := range texts {
		if strings.Contains(text, "owner") || strings.Contains(text, "Alpha") {
			ownerMails++
		}
	}
	if ownerMails == 0 || !strings.Contains(strings.Join(texts, "\n"), "expired on") {
		t.Fatalf("owner mails: %v", texts)
	}
}

// Switching the notice on for a site that ended long ago tells its owner nothing; a fresh end does.
func TestOwnerIsNotToldAboutAnOldEnd(t *testing.T) {
	e, _ := setupResendEnv(t, &fakeResend{}, resendSettings("admin@example.com"))
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	for id, end := range map[string]string{"s_old": "2026-12-10", "s_new": "2026-12-11"} {
		e.addSite(id, id, strings.TrimPrefix(id, "s_")+".example.com", end)
		e.setOwner(id, "owner@example.com", true)
	}
	if _, err := e.svc.PlanReminders(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.eventCount(OwnerEventKey("s_old", "2026-12-10", "expired")); n != 0 {
		t.Error("told about an end eight days ago")
	}
	if n := e.eventCount(OwnerEventKey("s_new", "2026-12-11", "expired")); n != 1 {
		t.Error("not told about an end seven days ago")
	}
}

// The owner of a site may see the ZeroStack mark and wordmark in the header, but the copy still
// does not name the software and there is no panel address or link: the customer cannot sign in
// to the panel. The brand appears only once, as live text beside the mark image (alt="").
func TestOwnerMailDoesNotNameTheSoftware(t *testing.T) {
	for _, lang := range []string{"en", "tr"} {
		for _, name := range []string{tplOwner30, tplOwner7, tplOwner1, tplOwnerExpired} {
			subject, text, html, err := RenderTemplate(lang, name, OwnerRenewalData{Site: "Bakery", Domain: "bakery.example.com", Expires: "x", DaysLeft: 7, DaysAgo: 2})
			if err != nil || !strings.Contains(html, "Bakery") {
				t.Errorf("%s/%s: %v", lang, name, err)
				continue
			}
			if strings.Contains(subject+text, "ZeroStack") || strings.Contains(strings.ToLower(subject+text), "zerostack") {
				t.Errorf("%s/%s: copy names the software: subject=%q text=%q", lang, name, subject, text)
			}
			if strings.Count(html, "ZeroStack") != 1 || !strings.Contains(html, `alt=""`) || strings.Contains(html, `alt="ZeroStack"`) {
				t.Errorf("%s/%s: the brand should appear only once, as live text beside the empty-alt mark", lang, name)
			}
			if strings.Count(html, "<img ") != 1 || !strings.Contains(html, `src="cid:`+MailLogoContentID+`"`) {
				t.Errorf("%s/%s: missing the single inline logo image", lang, name)
			}
		}
	}
}

func TestOwnerNoticeUsesCustomerContactDetails(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings("admin@example.com"))
	contact := holding.Contact{Name: "Cedar & Co", Phone: "+1 555 0100", Email: "hello@example.com", Website: "https://example.com"}
	raw, _ := json.Marshal(contact)
	if _, err := e.db.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('contact_details', ?, 0)`, string(raw)); err != nil {
		t.Fatal(err)
	}
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-25")
	e.setOwner("s_1", "owner@example.com", true)
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := e.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := -1
	for i, r := range f.recips {
		if r == "owner@example.com" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("no owner mail sent: recips=%v", f.recips)
	}
	text := f.texts[idx]
	for _, want := range []string{"Cedar & Co", "+1 555 0100", "hello@example.com", "https://example.com"} {
		if !strings.Contains(text, want) {
			t.Errorf("owner mail lacks contact %q: %q", want, text)
		}
	}
	if strings.Contains(strings.ToLower(text), "panel") {
		t.Errorf("owner mail leaked panel text: %q", text)
	}
	if strings.Contains(text, "person who manages your hosting") {
		t.Errorf("owner mail kept the generic wording despite contact details: %q", text)
	}
}

func TestOwnerTemplateContactDetailsAreEscaped(t *testing.T) {
	data := OwnerRenewalData{Site: "Alpha", Domain: "alpha.example.com", Expires: "25 December 2026", DaysLeft: 7,
		Contact: holding.Contact{Name: "Cedar & Co <b>", Phone: "+1 555 0100", Email: "hello@example.com", Website: "https://example.com"}}
	for _, lang := range []string{"en", "tr"} {
		_, text, html, err := RenderTemplate(lang, tplOwner7, data)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		for _, want := range []string{"Cedar & Co <b>", "+1 555 0100", "hello@example.com", "https://example.com"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s plain text lacks %q: %q", lang, want, text)
			}
		}
		if strings.Contains(html, "<b>") || !strings.Contains(html, "Cedar &amp; Co &lt;b&gt;") || !strings.Contains(html, "hello@example.com") || !strings.Contains(html, "555 0100") {
			t.Errorf("%s html not escaped or missing contact: %s", lang, html)
		}
		if strings.Contains(html, "person who manages your hosting") {
			t.Errorf("%s html kept generic wording: %s", lang, html)
		}
	}
}
