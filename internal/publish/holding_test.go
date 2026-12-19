package publish

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

func pngLogo() []byte {
	return append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 64)...)
}

func TestHoldingSettingsSiteOverrideAndManifest(t *testing.T) {
	f := newFx(t)
	a := f.create("Alpha", "alpha.example.com")
	b := f.create("Beta", "beta.example.com")
	ctx := context.Background()

	logo, err := f.p.SaveHoldingLogo(ctx, pngLogo())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.SaveHoldingLogo(ctx, []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); err == nil {
		t.Fatal("SVG logo accepted")
	}
	if _, err := f.p.SaveHoldingLogo(ctx, make([]byte, holding.MaxLogoBytes+1)); err == nil {
		t.Fatal("oversized logo accepted")
	}
	defaultPage := holding.Page{Template: holding.TemplateContact, Title: "Default title", Text: "Default text"}
	contact := holding.Contact{Name: "Gallery", Phone: "+1 555", Email: "hello@example.com", Website: "https://example.com"}
	writeSetting(t, f, SettingHoldingPage, defaultPage)
	writeSetting(t, f, SettingContactDetails, contact)

	h, err := f.p.GetSiteHolding(ctx, a.ID)
	if err != nil || !h.UseDefault || h.Page.Title != "Default title" || h.Contact.Email != "hello@example.com" {
		t.Fatalf("default holding: %+v %v", h, err)
	}
	own := holding.Page{Template: holding.TemplateLogo, Title: "Back soon", Text: "We are updating.", Logo: &logo}
	if _, err := f.p.SetSiteHolding(ctx, a.ID, false, holding.Page{Template: holding.TemplateLogo, Logo: &holding.Logo{SHA256: strings.Repeat("a", 64), Size: 1, Type: "image/png"}}); err == nil {
		t.Fatal("missing logo accepted")
	}
	h, err = f.p.SetSiteHolding(ctx, a.ID, false, own)
	if err != nil || h.UseDefault || h.Page.Title != "Back soon" || h.Page.Logo == nil || h.Page.Logo.SHA256 != logo.SHA256 {
		t.Fatalf("own holding: %+v %v", h, err)
	}
	m, err := manifest.Read(filepath.Join(f.dir, "content", manifest.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != manifest.Version || m.Holding == nil || m.Holding.Page.Title != "Default title" || m.Holding.Contact.Email != "hello@example.com" {
		t.Fatalf("manifest defaults: %+v", m.Holding)
	}
	if m.Sites[a.ID].Holding == nil || m.Sites[a.ID].Holding.Title != "Back soon" || m.Sites[b.ID].Holding != nil {
		t.Fatalf("manifest site override: %+v / %+v", m.Sites[a.ID].Holding, m.Sites[b.ID].Holding)
	}
	// Back to the default clears the override.
	h, err = f.p.SetSiteHolding(ctx, a.ID, true, holding.Page{})
	if err != nil || !h.UseDefault || h.Page.Title != "Default title" {
		t.Fatalf("reset holding: %+v %v", h, err)
	}
	// A logo kept only in the database is written back to the content store on manifest write.
	if err := os.Remove(f.p.store.ObjectFile(holding.StoreSite, logo.SHA256)); err != nil {
		t.Fatal(err)
	}
	if err := f.p.WriteManifest(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.p.store.ObjectFile(holding.StoreSite, logo.SHA256)); err != nil {
		t.Fatalf("logo not materialized: %v", err)
	}
}

func writeSetting(t *testing.T, f *fx, key string, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 0) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(b)); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceStateAndManifestCompatibility(t *testing.T) {
	f := newFx(t)
	f.now = time.Now().UTC()
	ctx := context.Background()
	a := f.create("Alpha", "alpha.example.com")
	until := f.now.Truncate(time.Millisecond).Add(2 * time.Hour)
	if err := f.p.SetMaintenance(ctx, a.ID, &until); err != nil {
		t.Fatal(err)
	}
	s, err := f.p.Get(ctx, a.ID)
	if err != nil || s.State != "maintenance" || s.MaintenanceUntil != until.UTC().Format(time.RFC3339) {
		t.Fatalf("site during maintenance: %+v %v", s, err)
	}
	m, err := manifest.Read(filepath.Join(f.dir, "content", manifest.FileName))
	if err != nil {
		t.Fatal(err)
	}
	ms := m.Sites[a.ID]
	// The manifest keeps the old state word so an origin from before maintenance keeps
	// serving 503; the new field carries the end time.
	if ms.State != manifest.StateSuspended || ms.Maintenance == nil || ms.Maintenance.Until == nil || !ms.Maintenance.Until.Equal(until.UTC()) {
		t.Fatalf("manifest maintenance: %+v", ms)
	}
	if f.get("alpha.example.com", "/").Code != 503 {
		t.Fatal("site did not answer 503")
	}
	f.now = until.Add(time.Minute)
	s, err = f.p.Get(ctx, a.ID)
	if err != nil || s.State != "active" || s.MaintenanceUntil != "" {
		t.Fatalf("site after maintenance: %+v %v", s, err)
	}
	if err := f.p.SetMaintenance(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if p, _ := f.p.Get(ctx, a.ID); p.State != "maintenance" || p.MaintenanceUntil != "" {
		t.Fatalf("maintenance without end: %+v", p)
	}
	if err := f.p.SetState(ctx, a.ID, manifest.StateActive); err != nil {
		t.Fatal(err)
	}
	if p, _ := f.p.Get(ctx, a.ID); p.State != "active" {
		t.Fatalf("SetState did not end maintenance: %+v", p)
	}
	if err := f.p.SetState(ctx, a.ID, manifest.StateSuspended); err != nil {
		t.Fatal(err)
	}
	if err := f.p.SetMaintenance(ctx, a.ID, nil); code(err) != "site.invalid_state" {
		t.Fatalf("maintenance while suspended: %v", err)
	}
	past := f.now.Add(-time.Second)
	if err := f.p.SetState(ctx, a.ID, manifest.StateActive); err != nil {
		t.Fatal(err)
	}
	if err := f.p.SetMaintenance(ctx, a.ID, &past); code(err) != "site.invalid_maintenance_until" {
		t.Fatalf("past maintenance end: %v", err)
	}
	// A maintenance site is not a suspended site and cannot be deleted.
	if err := f.p.SetMaintenance(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.p.Delete(ctx, a.ID, "Alpha"); code(err) != "site.delete_active" {
		t.Fatalf("deleting maintenance site: %v", err)
	}
	// A refused logo error is a holding.Error, not a plain error.
	var he *holding.Error
	if _, err := f.p.SetSiteHolding(ctx, a.ID, false, holding.Page{Template: "nope"}); !errors.As(err, &he) {
		t.Fatalf("invalid page error: %v", err)
	}
}
