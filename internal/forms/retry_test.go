package forms

import (
	"testing"
	"time"
)

// How long a message still waits when the mail service works again after having been down for a while.
func TestRetriesFollowSoonAfterAnOutage(t *testing.T) {
	for outage, most := range map[time.Duration]time.Duration{
		10 * time.Minute: 30 * time.Minute, 2 * time.Hour: 2 * time.Hour, 12 * time.Hour: 4 * time.Hour, 24 * time.Hour: 8 * time.Hour, 36 * time.Hour: 12 * time.Hour,
	} {
		var at time.Duration
		for _, d := range retryDelays {
			if at += d; at >= outage {
				break
			}
		}
		if at < outage {
			t.Errorf("given up %v into an outage of %v", at, outage)
		} else if at-outage > most {
			t.Errorf("after an outage of %v the next attempt comes %v later", outage, at-outage)
		}
	}
}
