package forms

import "sync"

// addrSlots limits simultaneous body reads per visitor address and globally. Entries are
// removed when their last reader leaves, so the map never grows with address spraying.
type addrSlots struct {
	mu      sync.Mutex
	global  chan struct{}
	per     map[string]chan struct{}
	perAddr int
}

func newAddrSlots(global, perAddr int) *addrSlots {
	return &addrSlots{global: make(chan struct{}, global), per: map[string]chan struct{}{}, perAddr: perAddr}
}

func (a *addrSlots) acquire(addr string) (func(), bool) {
	select {
	case a.global <- struct{}{}:
	default:
		return nil, false
	}
	a.mu.Lock()
	ch := a.per[addr]
	if ch == nil {
		ch = make(chan struct{}, a.perAddr)
		a.per[addr] = ch
	}
	select {
	case ch <- struct{}{}:
		a.mu.Unlock()
	default:
		a.mu.Unlock()
		<-a.global
		return nil, false
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			<-ch
			if len(ch) == 0 {
				delete(a.per, addr)
			}
			a.mu.Unlock()
			<-a.global
		})
	}, true
}
