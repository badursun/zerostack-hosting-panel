package forms

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func TestRotateKeyReencryptsMessages(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "forms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	oldKey, _ := secrets.ParseKey(secrets.GenerateKey())
	newKey, _ := secrets.ParseKey(secrets.GenerateKey())
	from := &Service{fieldsKey: secrets.Derive(oldKey, "forms-fields"), textKey: secrets.Derive(oldKey, "forms-text")}
	to := &Service{fieldsKey: secrets.Derive(newKey, "forms-fields"), textKey: secrets.Derive(newKey, "forms-text")}
	fields := []Field{{Name: "email", Value: "visitor@example.com"}, {Name: "message", Value: "hello canary"}}
	for _, site := range []string{"s_a", "s_b"} {
		enc, size, err := from.encryptFields(site, fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.insertMessage(ctx, &Message{SiteID: site, ReceivedAt: 1, State: StateWaiting, Size: int64(size), TextHash: from.hashText(fieldText(fields))}, enc); err != nil {
			t.Fatal(err)
		}
	}
	// A pruned message (no fields) is left alone.
	if _, err := store.W.ExecContext(ctx, `INSERT INTO form_messages (site_id, received_at, state, reason, page, fields_enc, size, ip_hash, attempts, next_at, sent_at, last_error, text_hash)
		VALUES ('s_a', 1, 'sent', '', '', x'', 0, '', 0, 0, NULL, '', '')`); err != nil {
		t.Fatal(err)
	}
	read := func() (encs map[int64][]byte, hashes map[int64]string, sites map[int64]string) {
		encs, hashes, sites = map[int64][]byte{}, map[int64]string{}, map[int64]string{}
		rows, err := store.R.QueryContext(ctx, `SELECT id, site_id, fields_enc, text_hash FROM form_messages WHERE length(fields_enc) > 0`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var site, h string
			var enc []byte
			if err := rows.Scan(&id, &site, &enc, &h); err != nil {
				t.Fatal(err)
			}
			encs[id], hashes[id], sites[id] = enc, h, site
		}
		return
	}
	before, _, _ := read()

	res, err := RotateKey(ctx, store, oldKey, newKey, true)
	if err != nil || res.Messages != 2 {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	if after, _, _ := read(); string(after[1]) != string(before[1]) {
		t.Fatal("dry run changed a message")
	}

	res, err = RotateKey(ctx, store, oldKey, newKey, false)
	if err != nil || res.Messages != 2 || res.Already != 0 {
		t.Fatalf("rotate: %+v %v", res, err)
	}
	encs, hashes, sites := read()
	for id, enc := range encs {
		got, err := to.decryptFields(sites[id], enc)
		if err != nil || len(got) != 2 || got[1].Value != "hello canary" {
			t.Fatalf("message %d under the new key: %v %v", id, got, err)
		}
		if _, err := from.decryptFields(sites[id], enc); err == nil {
			t.Fatalf("message %d still opens under the old key", id)
		}
		if hashes[id] != to.hashText(fieldText(fields)) {
			t.Fatalf("message %d keeps the old duplicate hash", id)
		}
	}
	// Running again (an interrupted rotation) finds everything done.
	res, err = RotateKey(ctx, store, oldKey, newKey, false)
	if err != nil || res.Messages != 0 || res.Already != 2 {
		t.Fatalf("second rotate: %+v %v", res, err)
	}
	// A message under neither key stops the rotation without changing anything.
	third, _ := secrets.ParseKey(secrets.GenerateKey())
	other := &Service{fieldsKey: secrets.Derive(third, "forms-fields"), textKey: secrets.Derive(third, "forms-text")}
	enc, size, _ := other.encryptFields("s_c", fields)
	if _, err := store.insertMessage(ctx, &Message{SiteID: "s_c", ReceivedAt: 2, State: StateWaiting, Size: int64(size)}, enc); err != nil {
		t.Fatal(err)
	}
	newer, _ := secrets.ParseKey(secrets.GenerateKey())
	before, _, _ = read()
	if _, err := RotateKey(ctx, store, newKey, newer, false); err == nil {
		t.Fatal("a message under a third key was accepted")
	}
	after, _, _ := read()
	for id := range before {
		if string(after[id]) != string(before[id]) {
			t.Fatalf("message %d changed although the rotation failed", id)
		}
	}
}
