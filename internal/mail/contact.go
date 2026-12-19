package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// ownerContact reads the single "Contact details for customers" setting used by the owner
// notices. A missing or unreadable value leaves the generic wording in place.
func (s *Service) ownerContact(ctx context.Context) (holding.Contact, error) {
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, publish.SettingContactDetails).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return holding.Contact{}, nil
	}
	if err != nil {
		return holding.Contact{}, err
	}
	var c holding.Contact
	if json.Unmarshal([]byte(raw), &c) != nil {
		return holding.Contact{}, nil
	}
	n, err := holding.NormalizeContact(c)
	if err != nil {
		return holding.Contact{}, nil
	}
	return n, nil
}
