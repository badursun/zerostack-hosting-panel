package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
)

const (
	// cfZoneCacheTTL keeps each connected account's zone list in memory briefly so a check
	// pass over many domains asks Cloudflare once per account, not once per domain.
	cfZoneCacheTTL = 10 * time.Minute
	// cfZoneCacheFailureTTL is shorter so a transient Cloudflare failure recovers sooner.
	cfZoneCacheFailureTTL = time.Minute
)

// cfZoneListTimeout bounds one listing of an account's zones (every page). It is longer than the
// short budgets of the checks that read the list: a check that cannot wait goes on without it, and
// the listing still finishes and fills the cache for the next one. Tests may lower it.
var cfZoneListTimeout = 30 * time.Second

// cfZoneFetch is one zone listing in flight; callers wait for done or for their own deadline.
type cfZoneFetch struct {
	done  chan struct{}
	entry cfZoneCacheEntry
}

type cfZoneCacheEntry struct {
	tokenSum [32]byte
	zones    []cloudflare.Zone
	errCode  string
	expires  time.Time
}

// cachedCFZones returns the zone list of one account, reusing a successful list for
// cfZoneCacheTTL and a failure for cfZoneCacheFailureTTL. The key includes a hash of the token,
// so replacing a token under the same account id cannot reuse the old zones.
//
// The listing runs on its own deadline (cfZoneListTimeout), shared by every caller that needs it
// at the same time. A caller whose context ends first gets CodeTimeout, and nothing is cached for
// it: only the listing's own result is.
func (s *Server) cachedCFZones(ctx context.Context, acct cfAccount) ([]cloudflare.Zone, string) {
	if acct.Token == "" {
		return nil, cloudflare.CodeTokenInvalid
	}
	sum := sha256.Sum256([]byte(acct.Token))
	key := acct.ID + "\x00" + hex.EncodeToString(sum[:])
	s.zoneCacheMu.Lock()
	entry, ok := s.zoneCache[acct.ID]
	if ok && entry.tokenSum == sum && s.nowTime().Before(entry.expires) {
		s.zoneCacheMu.Unlock()
		return entry.zones, entry.errCode
	}
	fetch, running := s.zoneFetches[key]
	if !running {
		fetch = &cfZoneFetch{done: make(chan struct{})}
		if s.zoneFetches == nil {
			s.zoneFetches = map[string]*cfZoneFetch{}
		}
		s.zoneFetches[key] = fetch
		go s.listCFZones(context.WithoutCancel(ctx), acct, sum, key, fetch)
	}
	s.zoneCacheMu.Unlock()
	select {
	case <-fetch.done:
		return fetch.entry.zones, fetch.entry.errCode
	case <-ctx.Done():
		return nil, cloudflare.CodeTimeout
	}
}

// listCFZones lists one account's zones and stores the result in the cache.
func (s *Server) listCFZones(ctx context.Context, acct cfAccount, sum [32]byte, key string, fetch *cfZoneFetch) {
	ctx, cancel := context.WithTimeout(ctx, cfZoneListTimeout)
	defer cancel()
	list, err := s.cf.ListZones(ctx, acct.Token)
	entry := cfZoneCacheEntry{tokenSum: sum}
	now := s.nowTime()
	if err != nil {
		entry.errCode = cloudflare.CodeOf(err)
		if entry.errCode == "" {
			entry.errCode = cloudflare.CodeAPI
		}
		entry.expires = now.Add(cfZoneCacheFailureTTL)
		s.log.Warn("cloudflare account failed", "account", acct.ID, "error", err.Error())
	} else {
		entry.zones = list
		entry.expires = now.Add(cfZoneCacheTTL)
	}
	s.zoneCacheMu.Lock()
	if s.zoneCache == nil {
		s.zoneCache = map[string]cfZoneCacheEntry{}
	}
	// An account changed while the list was on its way may have dropped the cache; a stale list is
	// then not put back.
	if s.zoneFetches[key] == fetch {
		s.zoneCache[acct.ID] = entry
		delete(s.zoneFetches, key)
	}
	s.zoneCacheMu.Unlock()
	fetch.entry = entry
	close(fetch.done)
}

// collectCachedCFZones lists the zones of all connected accounts through the per-account
// cache. Failed accounts are skipped (their warning is logged once per cache refresh).
func (s *Server) collectCachedCFZones(ctx context.Context, accounts []cfAccount) []cfZoneRef {
	var zones []cfZoneRef
	for _, acct := range accounts {
		list, errCode := s.cachedCFZones(ctx, acct)
		if errCode != "" {
			continue
		}
		for _, z := range list {
			zones = append(zones, cfZoneRef{Zone: z, AccountID: acct.ID, AccountLabel: acct.Label, Token: acct.Token})
		}
	}
	return zones
}

// invalidateCFZoneCache drops every cached zone list. It is called when an account is added,
// reconnected or removed, and tests also use it.
func (s *Server) invalidateCFZoneCache() {
	s.zoneCacheMu.Lock()
	clear(s.zoneCache)
	// A listing still on its way answers its callers but is not cached.
	clear(s.zoneFetches)
	s.zoneCacheMu.Unlock()
}
