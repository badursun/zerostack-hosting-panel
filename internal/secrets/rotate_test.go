package secrets

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

func rotateFixture(t *testing.T) (context.Context, *db.DB, []byte, []byte) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	oldKey, _ := ParseKey(GenerateKey())
	newKey, _ := ParseKey(GenerateKey())
	box := NewBox(oldKey, d.W, d.R)
	for name, v := range map[string]string{"smtp.password": "canary-smtp", "resend.key": "canary-resend", "s3.secret": "canary-s3", "cloudflare.token.a": "canary-cf"} {
		if err := box.Set(ctx, name, v); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, d, oldKey, newKey
}

func keyIDs(t *testing.T, ctx context.Context, d *db.DB) map[string]string {
	t.Helper()
	rows, err := d.R.QueryContext(ctx, `SELECT name, key_id FROM secrets`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var n, k string
		if err := rows.Scan(&n, &k); err != nil {
			t.Fatal(err)
		}
		out[n] = k
	}
	return out
}

func TestRotateReencryptsEverySecret(t *testing.T) {
	ctx, d, oldKey, newKey := rotateFixture(t)
	var res RotateResult
	err := d.Tx(ctx, func(tx *sql.Tx) (err error) {
		res, err = RotateTx(ctx, tx, oldKey, newKey, false)
		return err
	})
	if err != nil || res.Secrets != 4 || res.Already != 0 {
		t.Fatalf("rotate: %+v %v", res, err)
	}
	for name, id := range keyIDs(t, ctx, d) {
		if id != KeyID(newKey) {
			t.Fatalf("%s still under key %s", name, id)
		}
	}
	nb := NewBox(newKey, d.W, d.R)
	if v, err := nb.Get(ctx, "smtp.password"); err != nil || v != "canary-smtp" {
		t.Fatalf("new key reads %q %v", v, err)
	}
	if _, err := NewBox(oldKey, d.W, d.R).Get(ctx, "smtp.password"); err == nil {
		t.Fatal("old key still opens a rotated secret")
	}
	// A second run finds everything done.
	err = d.Tx(ctx, func(tx *sql.Tx) (err error) {
		res, err = RotateTx(ctx, tx, oldKey, newKey, false)
		return err
	})
	if err != nil || res.Secrets != 0 || res.Already != 4 {
		t.Fatalf("second rotate: %+v %v", res, err)
	}
}

func TestRotateDryRunChangesNothing(t *testing.T) {
	ctx, d, oldKey, newKey := rotateFixture(t)
	before := keyIDs(t, ctx, d)
	var res RotateResult
	err := d.Tx(ctx, func(tx *sql.Tx) (err error) {
		res, err = RotateTx(ctx, tx, oldKey, newKey, true)
		return err
	})
	if err != nil || res.Secrets != 4 {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	for name, id := range keyIDs(t, ctx, d) {
		if id != before[name] || id != KeyID(oldKey) {
			t.Fatalf("dry run changed %s", name)
		}
	}
}

func TestRotateStopsAndRollsBackOnAForeignSecret(t *testing.T) {
	ctx, d, oldKey, newKey := rotateFixture(t)
	third, _ := ParseKey(GenerateKey())
	if err := NewBox(third, d.W, d.R).Set(ctx, "zz.foreign", "x"); err != nil {
		t.Fatal(err)
	}
	err := d.Tx(ctx, func(tx *sql.Tx) error {
		_, err := RotateTx(ctx, tx, oldKey, newKey, false)
		return err
	})
	if err == nil {
		t.Fatal("a secret under a third key was accepted")
	}
	for name, id := range keyIDs(t, ctx, d) {
		if name != "zz.foreign" && id != KeyID(oldKey) {
			t.Fatalf("%s changed although the rotation failed", name)
		}
	}
	// A failure after every secret was rewritten also leaves the old state.
	boom := errors.New("stop")
	err = d.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE name = 'zz.foreign'`); err != nil {
			return err
		}
		if _, err := RotateTx(ctx, tx, oldKey, newKey, false); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	ids := keyIDs(t, ctx, d)
	if ids["smtp.password"] != KeyID(oldKey) || ids["zz.foreign"] == "" {
		t.Fatalf("a failed transaction left changes: %v", ids)
	}
}
