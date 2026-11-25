package web

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// runUserExpiry disables temporary accounts once a minute when their time
// is up, signs them out, and purges expired sessions hourly.
func runUserExpiry(service *auth.Service, auditor audit.Recorder, stop <-chan struct{}) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	lastPurge := time.Time{}
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		names, err := service.ExpireTemporaryUsers(ctx)
		if time.Since(lastPurge) >= time.Hour {
			_, _ = service.PurgeExpiredSessions(ctx)
			lastPurge = time.Now()
		}
		cancel()
		if errors.Is(err, auth.ErrUnavailable) {
			return
		}
		if err != nil {
			log.Printf("temporary accounts: %v", err)
		}
		for _, name := range names {
			audit.RecordBestEffort(context.Background(), auditor, audit.Event{UserID: "system", Role: "admin", Action: "user.expire", Target: name, Outcome: "success", Message: "temporary account expired"})
		}
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}
