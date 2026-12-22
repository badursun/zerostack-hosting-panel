package forms

import (
	"container/list"
	"sync"
	"time"
)

// tokenBuckets is a bounded in-memory token bucket set keyed by address or site. The oldest
// key is evicted when the set is full, so memory stays bounded under address spraying.
type tokenBuckets struct {
	mu    sync.Mutex
	burst float64
	rate  float64 // tokens per second
	cap   int
	now   func() time.Time
	items map[string]*list.Element
	order *list.List
}

type bucketItem struct {
	key    string
	tokens float64
	last   time.Time
}

func newTokenBuckets(burst int, interval time.Duration, capacity int, now func() time.Time) *tokenBuckets {
	return &tokenBuckets{
		burst: float64(burst), rate: 1 / interval.Seconds(), cap: capacity,
		now: now, items: map[string]*list.Element{}, order: list.New(),
	}
}

// take removes one token. When none is available it returns how long until one is.
func (b *tokenBuckets) take(key string) (bool, time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	el := b.items[key]
	var it *bucketItem
	if el == nil {
		it = &bucketItem{key: key, tokens: b.burst, last: now}
		el = b.order.PushFront(it)
		b.items[key] = el
		for b.order.Len() > b.cap {
			oldest := b.order.Back()
			if oldest == nil {
				break
			}
			b.order.Remove(oldest)
			delete(b.items, oldest.Value.(*bucketItem).key)
		}
	} else {
		it = el.Value.(*bucketItem)
		b.order.MoveToFront(el)
	}
	if elapsed := now.Sub(it.last).Seconds(); elapsed > 0 {
		it.tokens = min(b.burst, it.tokens+elapsed*b.rate)
	}
	it.last = now
	if it.tokens >= 1 {
		it.tokens--
		return true, 0
	}
	wait := time.Duration((1 - it.tokens) / b.rate * float64(time.Second))
	return false, wait
}

// concurrency limits simultaneous form requests globally and per site.
type concurrency struct {
	global  chan struct{}
	perSite chan struct{}
	mu      sync.Mutex
	sites   map[string]chan struct{}
}

func newConcurrency(global, perSite int) *concurrency {
	return &concurrency{global: make(chan struct{}, global), perSite: make(chan struct{}, perSite), sites: map[string]chan struct{}{}}
}

func (c *concurrency) acquire(site string) (func(), bool) {
	select {
	case c.global <- struct{}{}:
	default:
		return nil, false
	}
	c.mu.Lock()
	ch := c.sites[site]
	if ch == nil {
		ch = make(chan struct{}, cap(c.perSite))
		c.sites[site] = ch
	}
	c.mu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
		<-c.global
		return nil, false
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			<-ch
			<-c.global
		})
	}, true
}
