package origin

import (
	"fmt"
	"testing"
	"time"
)

func TestUsedLinksOnceAndBounded(t *testing.T) {
	var u usedLinks
	now := time.Now()
	if !u.first("a", now.Add(time.Minute), now) || u.first("a", now.Add(time.Minute), now) {
		t.Fatal("a link opened twice, or not at all")
	}
	for i := 0; len(u.seen) < maxUsedLinks; i++ {
		u.first(fmt.Sprint(i), now.Add(time.Minute), now)
	}
	if u.first("full", now.Add(time.Minute), now) {
		t.Fatal("grew past the bound with only live links")
	}
	// Once they expired, room is made again.
	later := now.Add(2 * time.Minute)
	if !u.first("after", later.Add(time.Minute), later) || len(u.seen) != 1 {
		t.Fatalf("expired links not dropped: %d", len(u.seen))
	}
}
