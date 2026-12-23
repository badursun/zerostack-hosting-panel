package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"crypto/hmac"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// ErrNoSnapshot means the restore point does not exist.
var ErrNoSnapshot = &publish.Error{Code: "backup.not_found"}

// ErrForeign means a manifest was not written with this installation's key.
var ErrForeign = &publish.Error{Code: "backup.wrong_key"}

const maxManifest = 64 << 20

// SnapshotIDs lists the restore points, newest first.
func (m *Manager) SnapshotIDs(ctx context.Context) ([]string, error) {
	objs, err := m.Store.List(ctx, m.Prefix+"/snapshots/")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, o := range objs {
		id := strings.TrimSuffix(strings.TrimPrefix(o.Key, m.Prefix+"/snapshots/"), "/manifest.json")
		if snapshotID.MatchString(id) && o.Key == m.snapshotKey(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	return ids, nil
}

// futureTolerance is how far ahead of this server's clock a restore point may be named and still
// count: a clock that was set back keeps its earlier points in order (TestSnapshotOrderSurvivesTheClock),
// a point far ahead was planted in the storage and must not decide the next names.
const futureTolerance = 30 * 24 * time.Hour

// notAhead drops restore points named after now+futureTolerance from ids (newest first). They
// still show in the list, but never decide the next name, the newest point or what retention
// keeps.
func (m *Manager) notAhead(ids []string) []string {
	limit := m.now().UTC().Add(futureTolerance)
	for i, id := range ids {
		at, err := time.Parse(snapshotLayout, id)
		if err == nil && !at.After(limit) {
			if i > 0 && m.Log != nil {
				m.Log.Warn("restore points named in the future are ignored", "count", i, "first", ids[0])
			}
			return ids[i:]
		}
	}
	return nil
}

// Snapshot reads and authenticates one restore point.
func (m *Manager) Snapshot(ctx context.Context, id string) (*Snapshot, error) {
	s, _, err := m.readSnapshot(ctx, id, true)
	return s, err
}

// SnapshotWithoutKey reads a restore point that may have been made with another key (a lost
// one). verified says whether this installation's key authenticated it; when it did not, the
// manifest is only as trustworthy as the storage it came from. Archives are still checked
// against the checksums it lists.
func (m *Manager) SnapshotWithoutKey(ctx context.Context, id string) (snap *Snapshot, verified bool, err error) {
	return m.readSnapshot(ctx, id, false)
}

func (m *Manager) readSnapshot(ctx context.Context, id string, mustVerify bool) (*Snapshot, bool, error) {
	if !snapshotID.MatchString(id) {
		return nil, false, ErrNoSnapshot
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, false, err
	}
	tmp, err := os.MkdirTemp(m.Dir, "manifest-*")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "manifest.json")
	if _, _, err := m.Store.GetFile(ctx, m.snapshotKey(id), path, maxManifest); errors.Is(err, ErrNoObject) {
		return nil, false, ErrNoSnapshot
	} else if err != nil {
		return nil, false, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, false, ErrForeign
	}
	verified := hmac.Equal([]byte(m.mac(env.Manifest)), []byte(env.MAC))
	if !verified && mustVerify {
		return nil, false, ErrForeign
	}
	var s Snapshot
	if err := json.Unmarshal(env.Manifest, &s); err != nil {
		return nil, false, err
	}
	if s.Format != 1 || s.ID != id {
		return nil, false, fmt.Errorf("restore point %s has an unknown format", id)
	}
	return &s, verified, nil
}

// PrunePlan lists what retention would delete, manifests first.
type PrunePlan struct{ Manifests, Objects []string }

// Plan computes retention: the newest Keep restore points stay, and every archive one of
// them refers to. If any of those cannot be read, nothing at all is planned.
func (m *Manager) Plan(ctx context.Context) (PrunePlan, error) {
	var plan PrunePlan
	ids, err := m.SnapshotIDs(ctx)
	if err != nil {
		return plan, err
	}
	ids = m.notAhead(ids)
	if len(ids) == 0 {
		return plan, nil
	}
	referenced := map[string]bool{}
	for _, id := range ids[:min(Keep, len(ids))] {
		s, err := m.Snapshot(ctx, id)
		if err != nil {
			return PrunePlan{}, fmt.Errorf("restore point %s: %w", id, err)
		}
		referenced[s.Control.Key] = true
		for _, site := range s.Sites {
			referenced[site.Archive.Key] = true
		}
	}
	if len(ids) > Keep {
		for _, id := range ids[Keep:] {
			plan.Manifests = append(plan.Manifests, m.snapshotKey(id))
		}
	}
	// Only keys this package writes; anything else below the prefix is left alone.
	q := regexp.QuoteMeta(m.Prefix)
	ours := regexp.MustCompile(`^` + q + `/(test-[0-9a-f]{16}|sites/s_[0-9A-Za-z]{1,64}/[0-9a-f]{64}\.zip|control/\d{8}T\d{6}Z\.sqlite\.gz\.enc)$`)
	cutoff := m.now().Add(-safetyAge)
	for _, dir := range []string{"/sites/", "/control/", "/test-"} {
		objs, err := m.Store.List(ctx, m.Prefix+dir)
		if err != nil {
			return PrunePlan{}, err
		}
		for _, o := range objs {
			if ours.MatchString(o.Key) && !referenced[o.Key] && o.Modified.Before(cutoff) {
				plan.Objects = append(plan.Objects, o.Key)
			}
		}
	}
	return plan, nil
}

// Prune applies the plan; an interrupted run is simply completed by the next one.
func (m *Manager) Prune(ctx context.Context) (int, error) {
	plan, err := m.Plan(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, key := range append(plan.Manifests, plan.Objects...) {
		if err := m.Store.Delete(ctx, key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
