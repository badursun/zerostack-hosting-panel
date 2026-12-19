package publish

import (
	"context"
	"testing"
)

func TestSiteOwnerEmailValidationAndUpdates(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	zip := f.zip(map[string]string{"index.html": "<h1>Owner</h1>"})
	for _, tc := range []struct {
		name, email string
		notice      bool
		want        string
	}{
		{"invalid address", "not-an-email", false, "site.invalid_owner_email"},
		{"display name", "Owner <owner@example.com>", false, "site.invalid_owner_email"},
		{"notice without address", "  ", true, "site.owner_email_required"},
	} {
		if _, _, err := f.p.Create(ctx, CreateInput{Name: "Owner test", Domain: "owner-test.example.com", ExpiresOn: "2027-12-17",
			ZipPath: zip, OwnerEmail: tc.email, OwnerNotice: tc.notice}); code(err) != tc.want {
			t.Errorf("%s: got %v, want %s", tc.name, err, tc.want)
		}
	}

	s, _, err := f.p.Create(ctx, CreateInput{Name: "Owner", Domain: "owner.example.com", ExpiresOn: "2027-12-17",
		ZipPath: zip, OwnerEmail: " owner@example.com "})
	if err != nil {
		t.Fatal(err)
	}
	if s.OwnerEmail != "owner@example.com" || s.OwnerNotice {
		t.Fatalf("created owner fields: %+v", s)
	}
	got, _ := f.p.Get(ctx, s.ID)
	if got.OwnerEmail != "owner@example.com" || got.OwnerNotice {
		t.Fatalf("stored owner fields: %+v", got)
	}

	notice := true
	got, err = f.p.UpdateDetails(ctx, s.ID, DetailsInput{OwnerNotice: &notice})
	if err != nil || got.OwnerEmail != "owner@example.com" || !got.OwnerNotice {
		t.Fatalf("enable notice: %+v %v", got, err)
	}
	bad := "owner@example"
	if _, err := f.p.UpdateDetails(ctx, s.ID, DetailsInput{OwnerEmail: &bad}); code(err) != "site.invalid_owner_email" {
		t.Fatalf("invalid owner email update: %v", err)
	}
	empty := ""
	if _, err := f.p.UpdateDetails(ctx, s.ID, DetailsInput{OwnerEmail: &empty}); code(err) != "site.owner_email_required" {
		t.Fatalf("clearing email while notice is on: %v", err)
	}
	other := "second@example.com"
	got, err = f.p.UpdateDetails(ctx, s.ID, DetailsInput{OwnerEmail: &other})
	if err != nil || got.OwnerEmail != "second@example.com" || !got.OwnerNotice {
		t.Fatalf("change email: %+v %v", got, err)
	}
	off := false
	got, err = f.p.UpdateDetails(ctx, s.ID, DetailsInput{OwnerEmail: &empty, OwnerNotice: &off})
	if err != nil || got.OwnerEmail != "" || got.OwnerNotice {
		t.Fatalf("clear both: %+v %v", got, err)
	}
}
