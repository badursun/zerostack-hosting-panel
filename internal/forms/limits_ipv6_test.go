package forms

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestIPv6SubnetLimitLeavesSiteCapacityForVisitors(t *testing.T) {
	f := newFx(t)
	for sec := 0; sec < 10; sec++ {
		for i := 0; i < 100; i++ {
			idx := sec*100 + i
			ip := fmt.Sprintf("[2001:db8:77:%x::1]:1", idx%65536)
			f.do(http.MethodPost, pathForm, "x", func(r *http.Request) {
				r.RemoteAddr = ip
				r.Header.Set("Content-Type", "text/plain")
			})
			f.advance(10 * time.Millisecond)
		}
		rec := f.do(http.MethodPost, pathForm, "message=hi", func(r *http.Request) {
			r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1", sec+1)
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("visitor at second %d refused while one /48 floods: %d %s", sec, rec.Code, rec.Body.String())
		}
	}
}

func TestBodySlotsHavePerSiteAndSubnetCaps(t *testing.T) {
	f := newFx(t)
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for i := 0; i < 20; i++ {
		for j, site := range []string{"site-a", "site-b"} {
			release, ok := f.svc.acquireBodySlots(fmt.Sprintf("2001:db8:77:%x::1", i+j+1), "2001:db8:77::", site)
			if !ok {
				t.Fatalf("slot %d of %s refused", i, site)
			}
			releases = append(releases, release)
		}
	}
	if _, ok := f.svc.acquireBodySlots("2001:db8:77:ffff::1", "2001:db8:77::", "site-c"); ok {
		t.Fatal("41st body slot from one /48 allowed")
	}
	if release, ok := f.svc.acquireBodySlots("2001:db8:78::1", "2001:db8:78::", "site-c"); !ok {
		t.Fatal("another /48 and site refused while one /48 filled 40 slots")
	} else {
		release()
	}
}

