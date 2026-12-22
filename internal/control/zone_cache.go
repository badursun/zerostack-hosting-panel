package control

import (
	"context"
	"crypto/sha256"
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

type cfZoneCacheEntry struct {
	tokenSum [32]byte
	zones    []cloudflare.Zone
	errCode  string
	expires  time.Time
}

// cachedCFZones returns the zone list of one account, reusing a successful list for
// cfZoneCacheTTL and a failure for cfZoneCacheFailureTTL. The key includes a hash of the token,
// so replacing a token under the same account id cannot reuse the old zones.
func (s *Server) cachedCFZones(ctx context.Context, acct cfAccount) ([]cloudflare.Zone, string) {
	if acct.Token == "" {
		return nil, cloudflare.CodeTokenInvalid
	}
	sum := sha256.Sum256([]byte(acct.Token))
	now := s.nowTime()
	s.zoneCacheMu.Lock()
	entry, ok := s.zoneCache[acct.ID]
	s.zoneCacheMu.Unlock()
	if ok && entry.tokenSum == sum && now.Before(entry.expires) {
		return entry.zones, entry.errCode
	}

	list, err := s.cf.ListZones(ctx, acct.Token)
	entry = cfZoneCacheEntry{tokenSum: sum}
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
	s.zoneCache[acct.ID] = entry
	s.zoneCacheMu.Unlock()
	return entry.zones, entry.errCode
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
	s.zoneCacheMu.Unlock()
}
