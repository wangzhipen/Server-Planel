package audit

import (
	"context"
	"sync"
	"time"
)

// Looking at audit records is itself recorded (log audit design LA5):
// audit.view for reading a listing, audit.search for a search, audit.export
// for a download. Pages ask for the same listing many times while someone
// reads, so one record per person and listing per ViewWindow is kept.
const (
	ActionView   = "audit.view"
	ActionSearch = "audit.search"
	ActionExport = "audit.export"
)

// ViewWindow is how long repeated views of one listing count as one.
const ViewWindow = 10 * time.Minute

type viewLog struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

var views = &viewLog{seen: map[string]time.Time{}}

// RecordView records that someone looked at or searched audit records,
// at most once per ViewWindow for the same person, action and key (what
// was asked for).
func RecordView(ctx context.Context, recorder Recorder, event Event, key string) {
	if recorder == nil || event.UserID == "" {
		return
	}
	now := time.Now()
	id := event.UserID + "|" + event.Action + "|" + key
	views.mu.Lock()
	if last, ok := views.seen[id]; ok && now.Sub(last) < ViewWindow {
		views.mu.Unlock()
		return
	}
	views.seen[id] = now
	if len(views.seen) > 5000 {
		for k, at := range views.seen {
			if now.Sub(at) >= ViewWindow {
				delete(views.seen, k)
			}
		}
	}
	views.mu.Unlock()
	if event.Outcome == "" {
		event.Outcome = "success"
	}
	_ = recorder.Record(ctx, event)
}
