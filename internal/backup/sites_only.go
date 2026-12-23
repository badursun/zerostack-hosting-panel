package backup

import (
	"context"
	"errors"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// SitesOnly is the outcome of bringing back only the sites of a restore point.
type SitesOnly struct {
	Snapshot string
	// Verified says whether this installation's key authenticated the restore point. After
	// a lost key it did not: the site list is read as the storage holds it.
	Verified bool
	Sites    []SiteResult
}

// LatestSnapshotID returns the newest restore point.
func (m *Manager) LatestSnapshotID(ctx context.Context) (string, error) {
	ids, err := m.SnapshotIDs(ctx)
	if err != nil {
		return "", err
	}
	if ids = m.notAhead(ids); len(ids) == 0 {
		return "", errors.New("there is no restore point in storage")
	}
	return ids[0], nil
}

// RestoreSitesOnly publishes every site of a restore point ("latest" or an ID) into this
// installation with its name, dates, state, domains and redirects, without the database of the
// restore point: it needs no key. Each archive is checked against its checksum; a site that
// fails does not stop the others. With dryRun the restore point is read and nothing changes.
func (m *Manager) RestoreSitesOnly(ctx context.Context, id string, pub *publish.Publisher, dryRun bool) (*SitesOnly, error) {
	if id == "latest" {
		var err error
		if id, err = m.LatestSnapshotID(ctx); err != nil {
			return nil, err
		}
	}
	snap, verified, err := m.SnapshotWithoutKey(ctx, id)
	if err != nil {
		return nil, err
	}
	out := &SitesOnly{Snapshot: id, Verified: verified}
	for _, sb := range snap.Sites {
		if dryRun {
			out.Sites = append(out.Sites, SiteResult{Site: sb.ID, Name: sb.Name})
			continue
		}
		rep, err := m.restoreSite(ctx, pub, id, sb, true)
		out.Sites = append(out.Sites, SiteResult{Site: sb.ID, Name: sb.Name, Report: rep, Err: err})
	}
	return out, nil
}
