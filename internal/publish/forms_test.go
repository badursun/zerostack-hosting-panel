package publish

import (
	"context"
	"strings"
	"testing"
)

const contactPage = `<!doctype html><html><head><meta charset="windows-1254"></head><body>
<!-- <form action="old.asp"><textarea name="x"></textarea></form> -->
<form data-contact-form ACTION="iletisim-gonder.asp" method="post" class="mt-6 space-y-5" novalidate>
<input name="website" type="text"><input name='name' type=text><input name="email" type="email"><textarea name="message"></textarea>
<input type="hidden" name="secret"><button type="submit">` + "G\xf6nder" + `</button></form>
<form action="arama.asp" method="get"><input name="q"></form>
<form action="/uye-giris.asp" method="post"><input name="email"><input type="password" name="p"></form>
<form action="https://forms.example.net/x" method="post"><textarea name="m"></textarea></form>
<form action="Sonuc.html"><input name="q"></form>
<form method='post' enctype="multipart/form-data"/><input name="cv" type="file"></form>
<form method='post' enctype="text/plain"/><textarea name="mesaj"></textarea></form>
<script>var s = '<form action="x.asp"></form></body>';</script>
</body></html>`

func TestConnectForms(t *testing.T) {
	f, ctx := newFx(t), context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Forms", Domain: "forms.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(map[string]string{
		"index.html": "<p>home</p>", "iletisim.html": contactPage, "sonuc.html": "results",
		"base.html": `<base href="https://example.net/"><form action="a.asp"><textarea name="m"></textarea></form>`,
	})})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.PlanForms(ctx, s.ID)
	if err != nil || len(plan.Forms) != 8 {
		t.Fatalf("%+v %v", plan, err)
	}
	type row struct {
		state, reason string
		suggested     bool
	}
	want := map[int]row{0: {FormBroken, "", true}, 1: {FormBroken, "", false}, 2: {FormBroken, FormHasPassword, false}, 3: {FormExternal, "", false},
		4: {FormWorks, "", false}, 5: {FormNoTarget, FormHasFiles, false}, 6: {FormNoTarget, "", true}}
	for _, form := range plan.Forms {
		if form.Path == "/base.html" {
			if form.Reason != FormHasBase || form.After != "" {
				t.Errorf("page with base: %+v", form)
			}
			continue
		}
		if got := (row{form.State, form.Reason, form.Suggested}); got != want[form.Index] {
			t.Errorf("form %d: %+v, want %+v", form.Index, got, want[form.Index])
		}
	}
	first := plan.Forms[0]
	const after = `<form data-contact-form class="mt-6 space-y-5" novalidate action="/_zerostack/form" method="post" accept-charset="utf-8" data-zerostack-form>`
	if first.After != after || first.Line != 3 || strings.Join(first.Fields, ",") != "website,name,email,message" {
		t.Fatalf("%+v", first)
	}

	pick := func(gen int64, indexes ...int) error {
		var picks []FormPick
		for _, i := range indexes {
			picks = append(picks, FormPick{"/iletisim.html", i})
		}
		return f.p.ConnectForms(ctx, s.ID, gen, picks)
	}
	for _, bad := range []int{2, 5, 7, -1} {
		if err := pick(1, bad); code(err) != "forms.not_found" {
			t.Errorf("form %d: %v", bad, err)
		}
	}
	if err := pick(1); code(err) != "forms.not_found" {
		t.Errorf("nothing chosen: %v", err)
	}
	if err := pick(1, 0, 6, 0); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(contactPage, `<form data-contact-form ACTION="iletisim-gonder.asp" method="post" class="mt-6 space-y-5" novalidate>`, after, 1)
	changed = strings.Replace(changed, `<form method='post' enctype="text/plain"/>`, `<form action="/_zerostack/form" method="post" accept-charset="utf-8" data-zerostack-form>`, 1)
	changed = strings.Replace(changed, "</script>\n</body>", "</script>\n"+formHelperTag+"\n</body>", 1)
	if got := f.get("forms.example.com", "/iletisim.html").Body.String(); got != changed {
		t.Fatalf("got:\n%s\nwant:\n%s", got, changed)
	}
	if err := pick(1, 1); code(err) != "site.conflict" {
		t.Errorf("old plan: %v", err)
	}
	if plan, _ = f.p.PlanForms(ctx, s.ID); plan.Generation != 2 {
		t.Fatalf("generation %d", plan.Generation)
	}
	if err := pick(2, 0); code(err) != "forms.not_found" {
		t.Errorf("connected twice: %v", err)
	}
	if err := pick(2, 1); err != nil {
		t.Fatal(err)
	}
	if got := f.get("forms.example.com", "/iletisim.html").Body.String(); strings.Count(got, FormHelper) != 1 {
		t.Fatal("the helper is there more than once")
	}
}
