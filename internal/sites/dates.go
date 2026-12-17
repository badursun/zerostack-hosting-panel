package sites

import (
	"fmt"
	"time"
)

// DateLayout is how site dates are stored and exchanged.
const DateLayout = "2006-01-02"

// Date is a calendar day without time or zone.
type Date struct{ Y, M, D int }

// ParseDate parses YYYY-MM-DD.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(DateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q", s)
	}
	return Date{t.Year(), int(t.Month()), t.Day()}, nil
}

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Y, d.M, d.D) }

func (d Date) t() time.Time { return time.Date(d.Y, time.Month(d.M), d.D, 0, 0, 0, 0, time.UTC) }

// Today returns the current day in the business time zone.
func Today(now time.Time, loc *time.Location) Date {
	l := now.In(loc)
	return Date{l.Year(), int(l.Month()), l.Day()}
}

// AddYear adds one calendar year; 29 February becomes 28 February in a non-leap year.
func (d Date) AddYear() Date {
	y := d.Y + 1
	if d.M == 2 && d.D == 29 {
		if time.Date(y, 2, 29, 0, 0, 0, 0, time.UTC).Month() != 2 {
			return Date{y, 2, 28}
		}
	}
	return Date{y, d.M, d.D}
}

// DaysUntil is the number of days from d to other (negative if other is earlier).
func (d Date) DaysUntil(other Date) int {
	return int(other.t().Sub(d.t()).Hours() / 24)
}

// Before reports whether d is earlier than other.
func (d Date) Before(other Date) bool { return d.t().Before(other.t()) }

// Renewal states shown in the site list.
const (
	RenewalOK      = "ok"
	RenewalDueSoon = "due_soon"
	RenewalExpired = "expired"
)

// DueSoonDays is when a site starts showing as due soon.
const DueSoonDays = 30

// Renewal returns the renewal state and the days left (negative after expiry). Expiry never
// changes whether a site is served.
func Renewal(today, expires Date) (string, int) {
	left := today.DaysUntil(expires)
	switch {
	case left < 0:
		return RenewalExpired, left
	case left <= DueSoonDays:
		return RenewalDueSoon, left
	default:
		return RenewalOK, left
	}
}
