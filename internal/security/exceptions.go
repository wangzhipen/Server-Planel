package security

import (
	"context"
	"log"
	"sort"
	"time"
)

// Exceptions: a finding accepted for a while. Ignoring an event with a
// period keeps the same finding (by fingerprint) from opening again until
// the period ends; then the next check raises it afresh, which is the
// re-check. Ignoring without a period only closes this occurrence.

const exceptionsKey = "exceptions"

// MaxExceptionDays bounds how long a finding can be accepted.
const MaxExceptionDays = 365

// Exception is one accepted finding.
type Exception struct {
	EventID     string    `json:"eventId"`
	Fingerprint string    `json:"fingerprint"`
	Rule        string    `json:"rule"`
	HostID      string    `json:"hostId,omitempty"`
	Title       string    `json:"title"`
	Severity    Severity  `json:"severity"`
	Until       time.Time `json:"until"`
	By          string    `json:"by"`
	Note        string    `json:"note,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	// Suppressed counts how often a check found it again while accepted.
	Suppressed int `json:"suppressed"`
}

type exceptionState struct {
	loaded bool
	items  map[string]Exception // by fingerprint
	dirty  int                  // suppressions not yet saved
}

func (s *Service) exceptionsLocked(ctx context.Context) map[string]Exception {
	if s.exceptions == nil {
		s.exceptions = &exceptionState{}
	}
	if !s.exceptions.loaded {
		items := map[string]Exception{}
		if err := s.Store.Setting(ctx, exceptionsKey, &items); err != nil && err != ErrNotFound {
			log.Printf("security: load exceptions: %v", err)
			return map[string]Exception{}
		}
		if items == nil {
			items = map[string]Exception{}
		}
		s.exceptions.items, s.exceptions.loaded = items, true
	}
	return s.exceptions.items
}

func (s *Service) saveExceptionsLocked(ctx context.Context) error {
	now := s.now()
	for fingerprint, item := range s.exceptions.items {
		if !item.Until.After(now) {
			delete(s.exceptions.items, fingerprint)
		}
	}
	s.exceptions.dirty = 0
	return s.Store.SaveSetting(ctx, exceptionsKey, s.exceptions.items)
}

// excepted reports whether a finding is currently accepted, counting the
// suppression. Counts are saved in batches so busy checks don't write on
// every hit.
func (s *Service) excepted(ctx context.Context, fingerprint string) bool {
	s.exceptionMu.Lock()
	defer s.exceptionMu.Unlock()
	items := s.exceptionsLocked(ctx)
	item, ok := items[fingerprint]
	if !ok {
		return false
	}
	if !item.Until.After(s.now()) {
		delete(items, fingerprint)
		_ = s.saveExceptionsLocked(ctx)
		return false
	}
	item.Suppressed++
	items[fingerprint] = item
	s.exceptions.dirty++
	if s.exceptions.dirty >= 20 {
		_ = s.saveExceptionsLocked(ctx)
	}
	return true
}

// addException accepts the event's finding for days days.
func (s *Service) addException(ctx context.Context, event Event, days int, by, note string) error {
	if days < 1 || days > MaxExceptionDays {
		return ErrInvalid
	}
	s.exceptionMu.Lock()
	defer s.exceptionMu.Unlock()
	items := s.exceptionsLocked(ctx)
	if _, exists := items[event.Fingerprint]; !exists && len(items) >= 2000 {
		return ErrInvalid
	}
	now := s.now()
	items[event.Fingerprint] = Exception{EventID: event.ID, Fingerprint: event.Fingerprint, Rule: event.Rule, HostID: event.HostID, Title: event.Title, Severity: event.Severity,
		Until: now.Add(time.Duration(days) * 24 * time.Hour), By: by, Note: note, CreatedAt: now}
	return s.saveExceptionsLocked(ctx)
}

// dropException ends the acceptance of a finding, by fingerprint.
func (s *Service) dropException(ctx context.Context, fingerprint string) (bool, error) {
	s.exceptionMu.Lock()
	defer s.exceptionMu.Unlock()
	items := s.exceptionsLocked(ctx)
	if _, ok := items[fingerprint]; !ok {
		return false, nil
	}
	delete(items, fingerprint)
	return true, s.saveExceptionsLocked(ctx)
}

// Exceptions lists the accepted findings, the soonest to end first.
func (s *Service) Exceptions(ctx context.Context) []Exception {
	s.exceptionMu.Lock()
	defer s.exceptionMu.Unlock()
	now := s.now()
	list := []Exception{}
	for _, item := range s.exceptionsLocked(ctx) {
		if item.Until.After(now) {
			list = append(list, item)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Until.Before(list[j].Until) })
	return list
}

// EndException ends an exception by the event it was made from, so the next
// check reports the finding again.
func (s *Service) EndException(ctx context.Context, eventID string) (Exception, error) {
	for _, item := range s.Exceptions(ctx) {
		if item.EventID == eventID {
			_, err := s.dropException(ctx, item.Fingerprint)
			return item, err
		}
	}
	return Exception{}, ErrNotFound
}
