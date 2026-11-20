package backupcenter

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A restore that overwrites its target first backs the target up. That
// safety backup names its restore in metaRestoreSafety, so the archive list
// can tell it from the person's own backups, and it is kept for
// restoreSafetyKeep, after which the scheduler removes it (BK-01, 2026-11
// inspection: every in-place restore used to leave one more unmarked copy
// with the same name, for ever).
const (
	metaRestoreSafety = "restoreSafetyFor"
	restoreSafetyKeep = 7 * 24 * time.Hour
	safetySweepEvery  = time.Hour
)

func restoreSafetyExpiry(now time.Time) *time.Time {
	expires := now.UTC().Add(restoreSafetyKeep)
	return &expires
}

// safetySweeps is when each service last swept, so the minute scheduler
// reads the archive list once an hour, not every tick.
var safetySweeps sync.Map

// PruneRestoreSafety removes restore safety backups whose time is up. A
// locked one (a restore or a copy is using it) waits for the next sweep.
func (s *Service) PruneRestoreSafety(ctx context.Context, actor hosts.User, now time.Time) error {
	if s == nil || s.Repository == nil {
		return nil
	}
	if last, ok := safetySweeps.Load(s); ok && now.Sub(last.(time.Time)) < safetySweepEvery {
		return nil
	}
	safetySweeps.Store(s, now)
	items, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return err
	}
	var failed error
	for _, item := range items {
		if item.Metadata[metaRestoreSafety] == "" || item.ExpiresAt == nil || now.Before(*item.ExpiresAt) || item.Locked || (item.State != ArtifactSucceeded && item.State != ArtifactFailed) {
			continue
		}
		if err := s.DeleteArtifact(ctx, actor, item.ID, true); err != nil && !errors.Is(err, ErrNotFound) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}
