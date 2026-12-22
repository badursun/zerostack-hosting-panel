package jobs

import (
	"context"
	"errors"
	"time"
)

// Schedule enqueues a job kind periodically. Keys make each period's job unique, so a
// restart in the same period does not enqueue it twice.
type Schedule struct {
	Kind string
	// Every runs the job at a fixed interval (key: kind@<interval start>).
	Every time.Duration
	// Daily runs the job once a day at this time of day in Location (key: kind@<date>).
	Daily    *TimeOfDay
	Location *time.Location
}

// TimeOfDay is an hour and minute.
type TimeOfDay struct{ Hour, Minute int }

// next returns the next run time strictly after t and the period key for it.
func (s Schedule) next(t time.Time) (time.Time, string) {
	if s.Daily != nil {
		loc := s.Location
		if loc == nil {
			loc = time.UTC
		}
		lt := t.In(loc)
		run := time.Date(lt.Year(), lt.Month(), lt.Day(), s.Daily.Hour, s.Daily.Minute, 0, 0, loc)
		if !run.After(lt) {
			run = time.Date(lt.Year(), lt.Month(), lt.Day()+1, s.Daily.Hour, s.Daily.Minute, 0, 0, loc)
		}
		return run, s.Kind + "@" + run.Format("2006-01-02")
	}
	run := t.Truncate(s.Every).Add(s.Every)
	return run, s.Kind + "@" + run.UTC().Format(time.RFC3339)
}

// RunSchedules enqueues scheduled jobs until ctx ends. On start, each schedule's next
// occurrence is enqueued immediately with its run_after time.
func (rn *Runner) RunSchedules(ctx context.Context, schedules []Schedule) {
	for _, s := range schedules {
		go func() {
			for {
				at, key := s.next(rn.now())
				if _, err := rn.EnqueueExclusive(ctx, s.Kind, key, struct{}{}, at); err != nil && !errors.Is(err, ErrDuplicate) && ctx.Err() == nil {
					rn.log.Error("schedule enqueue failed", "kind", s.Kind, "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Until(at) + time.Second):
				}
			}
		}()
	}
}
