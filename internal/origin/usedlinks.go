package origin

import (
	"sync"
	"time"
)

// usedLinks remembers preview links that were opened, until they expire, so each works once. A
// restart forgets them; the links' own two minutes still bound what is left.
type usedLinks struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

const maxUsedLinks = 10_000

// first reports whether token is opened for the first time and records it.
func (u *usedLinks) first(token string, exp, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen == nil {
		u.seen = map[string]time.Time{}
	}
	if _, ok := u.seen[token]; ok {
		return false
	}
	if len(u.seen) >= maxUsedLinks {
		for t, e := range u.seen {
			if !now.Before(e) {
				delete(u.seen, t)
			}
		}
		if len(u.seen) >= maxUsedLinks {
			return false // more open links in two minutes than anyone makes: refuse, do not grow
		}
	}
	u.seen[token] = exp
	return true
}
