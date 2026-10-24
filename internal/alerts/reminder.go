package alerts

import (
	"context"
	"sync"
	"time"
)

// Alerts that keep firing are reminded about on a widening schedule, so a
// problem nobody fixed is not forgotten after its first notification, and
// once a day the open alerts are summed up for review.

// reminderAfter is how long after firing each reminder goes out; after the
// last one, a reminder follows every day.
var reminderAfter = []time.Duration{time.Hour, 4 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// digestHour is the local hour of the daily review; it is sent within the
// first ten minutes of that hour.
const digestHour = 9

type reminderState struct {
	mu   sync.Mutex
	sent map[string]int
	day  string
}

// remindersDue returns how many reminders an alert firing for elapsed should
// have had by now.
func remindersDue(elapsed time.Duration) int {
	count := 0
	for _, after := range reminderAfter {
		if elapsed >= after {
			count++
		}
	}
	last := reminderAfter[len(reminderAfter)-1]
	if elapsed > last {
		count += int((elapsed - last) / (24 * time.Hour))
	}
	return count
}

// firing lists every alert that is firing now.
func (s *Service) firing(ctx context.Context) []Instance {
	items, _, err := s.Store.ListInstances(ctx, Filter{State: string(Firing), Limit: 500})
	if err != nil {
		return nil
	}
	return items
}

// remind sends the reminders and the daily review that are due.
func (s *Service) remind(ctx context.Context) {
	if s.OnReminder == nil && s.OnDigest == nil {
		return
	}
	now := s.now()
	items := s.firing(ctx)
	s.reminders.mu.Lock()
	if s.reminders.sent == nil {
		s.reminders.sent = map[string]int{}
		// After a restart, alerts already reminded about are not reminded
		// again at once: count the reminders they would have had.
		for _, item := range items {
			s.reminders.sent[item.ID] = remindersDue(now.Sub(item.FiredAt))
		}
	}
	open := map[string]bool{}
	var due []Instance
	var counts []int
	for _, item := range items {
		open[item.ID] = true
		if item.FiredAt.IsZero() {
			continue
		}
		want := remindersDue(now.Sub(item.FiredAt))
		if want > s.reminders.sent[item.ID] {
			s.reminders.sent[item.ID] = want
			due = append(due, item)
			counts = append(counts, want)
		}
	}
	for id := range s.reminders.sent {
		if !open[id] {
			delete(s.reminders.sent, id)
		}
	}
	local := now.Local()
	day := local.Format("2006-01-02")
	digest := len(items) > 0 && local.Hour() == digestHour && local.Minute() < 10 && s.reminders.day != day
	if digest {
		s.reminders.day = day
	}
	s.reminders.mu.Unlock()
	if s.OnReminder != nil {
		for index, item := range due {
			go s.OnReminder(item, counts[index], now.Sub(item.FiredAt))
		}
	}
	if digest && s.OnDigest != nil {
		go s.OnDigest(items)
	}
}
