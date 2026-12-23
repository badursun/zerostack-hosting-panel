package forms

import (
	"context"
	"fmt"

	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// RotateResult counts the stored messages a key change touched.
type RotateResult struct {
	Messages int // re-encrypted under the new key
	Already  int // already under the new key (an earlier, interrupted run)
}

// RotateKey re-encrypts the stored message fields of every form message from the old master key
// to the new one, and recomputes the duplicate-detection hash, in one transaction. A message
// whose fields already open under the new key is left as it is, so an interrupted rotation is
// completed by running it again. With dryRun every message is checked and nothing is written.
func RotateKey(ctx context.Context, store *Store, oldMaster, newMaster []byte, dryRun bool) (RotateResult, error) {
	from := &Service{fieldsKey: secrets.Derive(oldMaster, "forms-fields"), textKey: secrets.Derive(oldMaster, "forms-text")}
	to := &Service{fieldsKey: secrets.Derive(newMaster, "forms-fields"), textKey: secrets.Derive(newMaster, "forms-text")}
	var res RotateResult
	tx, err := store.W.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback() //nolint:errcheck // a committed transaction ignores it
	type row struct {
		id   int64
		site string
		enc  []byte
	}
	var rows []row
	q, err := tx.QueryContext(ctx, `SELECT id, site_id, fields_enc FROM form_messages WHERE length(fields_enc) > 0 ORDER BY id`)
	if err != nil {
		return res, err
	}
	for q.Next() {
		var r row
		if err := q.Scan(&r.id, &r.site, &r.enc); err != nil {
			q.Close()
			return res, err
		}
		rows = append(rows, r)
	}
	if err := q.Close(); err != nil {
		return res, err
	}
	if err := q.Err(); err != nil {
		return res, err
	}
	for _, r := range rows {
		if _, err := to.decryptFields(r.site, r.enc); err == nil {
			res.Already++
			continue
		}
		fields, err := from.decryptFields(r.site, r.enc)
		if err != nil {
			return res, fmt.Errorf("form message %d opens under neither key: %w", r.id, err)
		}
		res.Messages++
		if dryRun {
			continue
		}
		enc, _, err := to.encryptFields(r.site, fields)
		if err != nil {
			return res, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE form_messages SET fields_enc = ?, text_hash = ? WHERE id = ?`,
			enc, to.hashText(fieldText(fields)), r.id); err != nil {
			return res, err
		}
	}
	if dryRun {
		return res, nil
	}
	return res, tx.Commit()
}
