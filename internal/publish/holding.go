package publish

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

// Setting keys shared with the settings API and mail. Kept here as the single spelling.
const (
	SettingHoldingPage    = "holding_page"
	SettingContactDetails = "contact_details"
)

// SiteHolding is a site's holding page view: its own page when UseDefault is false, otherwise
// the installation default. Contact is the contact details shown by the contact template.
type SiteHolding struct {
	UseDefault  bool            `json:"use_default"`
	Page        holding.Page    `json:"page"`
	DefaultPage holding.Page    `json:"default_page"`
	Contact     holding.Contact `json:"contact_details"`
	Version     string          `json:"version"`
}

// SiteHoldingVersionOf hashes a site's own holding state only: the installation default
// changing elsewhere does not invalidate an edit of this site's page.
func SiteHoldingVersionOf(useDefault bool, page holding.Page) string {
	if useDefault {
		return revision.Of(struct {
			UseDefault bool `json:"use_default"`
		}{true})
	}
	return revision.Of(struct {
		UseDefault bool         `json:"use_default"`
		Page       holding.Page `json:"page"`
	}{false, page})
}

// QueryRower is the part of *sql.DB and *sql.Tx needed to read settings inside a transaction.
type QueryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (p *Publisher) defaultHoldingQ(ctx context.Context, q QueryRower) (holding.Page, holding.Contact, error) {

	// defaultHolding reads the global holding page and contact setting. Absent or unreadable values
	// fall back to a plain page and empty contact details, so a damaged setting never prevents the
	// manifest from being written.
	page := holding.Page{Template: holding.TemplatePlain}
	contact := holding.Contact{}
	read := func(key string) (string, error) {
		var v string
		err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return v, err
	}
	rawPage, err := read(SettingHoldingPage)
	if err != nil {
		return page, contact, err
	}
	if strings.TrimSpace(rawPage) != "" {
		var in holding.Page
		if json.Unmarshal([]byte(rawPage), &in) == nil {
			if n, err := holding.NormalizePage(in); err == nil {
				page = n
			} else {
				p.log.Warn("stored holding page is invalid; using the default", "error", err)
			}
		}
	}
	rawContact, err := read(SettingContactDetails)
	if err != nil {
		return page, contact, err
	}
	if strings.TrimSpace(rawContact) != "" {
		var in holding.Contact
		if json.Unmarshal([]byte(rawContact), &in) == nil {
			if n, err := holding.NormalizeContact(in); err == nil {
				contact = n
			} else {
				p.log.Warn("stored contact details are invalid; leaving them empty", "error", err)
			}
		}
	}
	return page, contact, nil
}

func (p *Publisher) defaultHolding(ctx context.Context) (holding.Page, holding.Contact, error) {
	return p.defaultHoldingQ(ctx, p.db.R)
}

// HoldingSettingsQ reads the normalized installation default page and customer contact details
// through the given queryer, so a caller inside a write transaction sees the same values it
// is about to compare.
func (p *Publisher) HoldingSettingsQ(ctx context.Context, q QueryRower) (holding.Page, holding.Contact, error) {
	return p.defaultHoldingQ(ctx, q)
}

// HoldingSettings returns the normalized installation default page and customer contact details.
func (p *Publisher) HoldingSettings(ctx context.Context) (holding.Page, holding.Contact, error) {
	return p.defaultHolding(ctx)
}

// SaveHoldingLogo validates logo bytes by content, stores them in the content store and keeps
// a copy in the control database (so a restore point carries the logo). It returns the reference
// to store in a page.
func (p *Publisher) SaveHoldingLogo(ctx context.Context, data []byte) (holding.Logo, error) {
	typ, err := holding.DetectLogoType(data)
	if err != nil {
		return holding.Logo{}, err
	}
	hash, size, err := p.store.PutObject(holding.StoreSite, bytes.NewReader(data))
	if err != nil {
		return holding.Logo{}, err
	}
	if _, err := p.db.W.ExecContext(ctx, `INSERT INTO holding_logos (sha256, type, size, data) VALUES (?, ?, ?, ?)
		ON CONFLICT(sha256) DO NOTHING`, hash, typ, size, data); err != nil {
		return holding.Logo{}, err
	}
	return holding.Logo{SHA256: hash, Size: size, Type: typ}, nil
}

// HoldingLogoData reads the bytes of a stored logo reference from the control database. The
// panel preview uses it; origin reads the same object from the content store.
func (p *Publisher) HoldingLogoData(ctx context.Context, ref holding.Logo) ([]byte, error) {
	if !holding.ValidLogoRef(ref) {
		return nil, &holding.Error{Code: "holding.invalid_logo"}
	}
	var typ string
	var size int64
	var data []byte
	err := p.db.R.QueryRowContext(ctx, `SELECT type, size, data FROM holding_logos WHERE sha256 = ?`, ref.SHA256).Scan(&typ, &size, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &holding.Error{Code: "holding.logo_missing"}
	}
	if err != nil {
		return nil, err
	}
	if typ != ref.Type || size != ref.Size {
		return nil, &holding.Error{Code: "holding.invalid_logo"}
	}
	return data, nil
}

// materializeLogos makes sure every logo kept in the database exists in the content store. On
// a normal run the files are already there; after a disaster recovery the objects are rebuilt
// from the recovered control database before the manifest points origin at them.
func (p *Publisher) materializeLogos(ctx context.Context) error {
	rows, err := p.db.W.QueryContext(ctx, `SELECT sha256 FROM holding_logos`)
	if err != nil {
		return err
	}
	var hashes []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return err
		}
		hashes = append(hashes, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, h := range hashes {
		if st, err := os.Stat(p.store.ObjectFile(holding.StoreSite, h)); err == nil && st.Mode().IsRegular() {
			continue
		}
		var typ string
		var size int64
		var data []byte
		if err := p.db.W.QueryRowContext(ctx, `SELECT type, size, data FROM holding_logos WHERE sha256 = ?`, h).Scan(&typ, &size, &data); err != nil {
			return err
		}
		got, n, err := p.store.PutObject(holding.StoreSite, bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("restore holding logo: %w", err)
		}
		if got != h || n != size {
			return fmt.Errorf("restore holding logo: hash or size mismatch")
		}
	}
	return nil
}

// getSiteHolding returns the page a site uses: its own override, or the installation default.
func (p *Publisher) getSiteHolding(ctx context.Context, id string) (SiteHolding, error) {
	if _, err := p.Get(ctx, id); err != nil {
		return SiteHolding{}, err
	}
	page, contact, err := p.defaultHolding(ctx)
	if err != nil {
		return SiteHolding{}, err
	}
	var raw string
	if err := p.db.R.QueryRowContext(ctx, `SELECT holding_page FROM sites WHERE id = ? AND deleted_at IS NULL`, id).Scan(&raw); err != nil {
		return SiteHolding{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return SiteHolding{UseDefault: true, Page: page, DefaultPage: page, Contact: contact,
			Version: SiteHoldingVersionOf(true, holding.Page{})}, nil
	}
	var own holding.Page
	if err := json.Unmarshal([]byte(raw), &own); err != nil {
		return SiteHolding{}, &holding.Error{Code: "holding.invalid_page"}
	}
	own, err = holding.NormalizePage(own)
	if err != nil {
		return SiteHolding{}, err
	}
	return SiteHolding{UseDefault: false, Page: own, DefaultPage: page, Contact: contact,
		Version: SiteHoldingVersionOf(false, own)}, nil
}

// GetSiteHolding returns the page a site uses: its own override, or the installation default.
func (p *Publisher) GetSiteHolding(ctx context.Context, id string) (SiteHolding, error) {
	return p.getSiteHolding(ctx, id)
}

// SetSiteHolding stores a site's own holding page for trusted internal callers.
func (p *Publisher) SetSiteHolding(ctx context.Context, id string, useDefault bool, in holding.Page) (SiteHolding, error) {
	return p.setSiteHolding(ctx, id, "", false, useDefault, in)
}

// SetSiteHoldingVersion stores a site's own holding page only when the caller read the same
// version. A missing or stale version gets a conflict carrying the current holding state.
func (p *Publisher) SetSiteHoldingVersion(ctx context.Context, id, version string, useDefault bool, in holding.Page) (SiteHolding, error) {
	return p.setSiteHolding(ctx, id, version, true, useDefault, in)
}

func (p *Publisher) setSiteHolding(ctx context.Context, id, version string, check, useDefault bool, in holding.Page) (SiteHolding, error) {
	unlock := p.lock(id)
	defer unlock()
	cur, err := p.getSiteHolding(ctx, id)
	if err != nil {
		return SiteHolding{}, err
	}
	if check && (version == "" || version != cur.Version) {
		return SiteHolding{}, revision.NewConflict(map[string]any{"holding": cur})
	}
	defaultPage, contact := cur.DefaultPage, cur.Contact
	page, raw := defaultPage, ""
	if !useDefault {
		pg, err := holding.NormalizePage(in)
		if err != nil {
			return SiteHolding{}, err
		}
		if pg.Logo != nil {
			var n int
			if err := p.db.W.QueryRowContext(ctx, `SELECT count(*) FROM holding_logos WHERE sha256 = ? AND type = ? AND size = ?`,
				pg.Logo.SHA256, pg.Logo.Type, pg.Logo.Size).Scan(&n); err != nil {
				return SiteHolding{}, err
			}
			if n == 0 {
				return SiteHolding{}, &holding.Error{Code: "holding.logo_missing"}
			}
		}
		b, err := json.Marshal(pg)
		if err != nil {
			return SiteHolding{}, err
		}
		raw, page = string(b), pg
	}
	res, err := p.db.W.ExecContext(ctx, `UPDATE sites SET holding_page = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, raw, p.now().UnixMilli(), id)
	if err != nil {
		return SiteHolding{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return SiteHolding{}, ErrNotFound
	}
	if err := p.WriteManifest(ctx, id); err != nil {
		return SiteHolding{}, err
	}
	nextVersion := SiteHoldingVersionOf(false, page)
	if useDefault {
		nextVersion = SiteHoldingVersionOf(true, holding.Page{})
	}
	return SiteHolding{UseDefault: useDefault, Page: page, DefaultPage: defaultPage, Contact: contact, Version: nextVersion}, nil
}

// EffectiveState computes the state shown to the panel (and copied by health): an active
// maintenance period hides the stored base state, and once its end has passed the base state is back.
func EffectiveState(base string, maintenance int, until, nowMs int64) string {
	if maintenance != 0 {
		if until == 0 || nowMs < until {
			return "maintenance"
		}
	}
	return base
}

// maintenanceUntilString formats a stored end time for the API.
func maintenanceUntilString(until int64) string {
	if until <= 0 {
		return ""
	}
	return time.UnixMilli(until).UTC().Format(time.RFC3339)
}
