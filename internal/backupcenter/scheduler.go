package backupcenter

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Policies are evaluated in the panel host's time zone. Daily and weekly
// policies start in the quiet hours; Cron expressions are read the same way.
const (
	policyHour         = 2
	policyRetryLimit   = 3
	policyRetryBackoff = 30 * time.Minute
	// policyLookback bounds the search for the last scheduled time of a Cron
	// policy. A monthly expression is the longest common period.
	policyLookback = 62 * 24 * time.Hour
	// policyRunTimeout bounds how long the scheduler waits for one backup
	// before moving on to the next policy; the backup itself continues.
	policyRunTimeout = 6 * time.Hour
)

var policyZone = time.Local

var schedulerActor = hosts.User{ID: "backup-scheduler", Role: "admin"}

// lastPolicyTime returns the most recent scheduled start at or before now, or
// the zero time when none falls within the lookback window.
func lastPolicyTime(policy Policy, now time.Time) time.Time {
	local := now.In(policyZone)
	switch policy.Schedule {
	case "daily":
		start := time.Date(local.Year(), local.Month(), local.Day(), policyHour, 0, 0, 0, policyZone)
		if start.After(local) {
			start = start.AddDate(0, 0, -1)
		}
		return start
	case "weekly":
		start := time.Date(local.Year(), local.Month(), local.Day(), policyHour, 0, 0, 0, policyZone)
		start = start.AddDate(0, 0, -((int(start.Weekday()) + 6) % 7))
		if start.After(local) {
			start = start.AddDate(0, 0, -7)
		}
		return start
	case "cron":
		candidate := local.Truncate(time.Minute)
		for end := candidate.Add(-policyLookback); candidate.After(end); candidate = candidate.Add(-time.Minute) {
			if PolicyDue(policy, candidate) {
				return candidate
			}
		}
	}
	return time.Time{}
}

// policyPending reports whether a scheduled run is owed: nothing has run since
// the last scheduled time, or only failures, within the retry budget. A run
// missed while the panel was down is therefore made up on the next check.
func policyPending(policy Policy, items []Artifact, now time.Time) bool {
	if !policy.Enabled || policy.Schedule == "manual" {
		return false
	}
	last := lastPolicyTime(policy, now)
	if last.IsZero() || (!policy.CreatedAt.IsZero() && last.Before(policy.CreatedAt)) {
		return false
	}
	failures := 0
	var latestFailure time.Time
	for _, item := range items {
		if item.PolicyID != policy.ID || item.CreatedAt.Before(last) {
			continue
		}
		if item.State != ArtifactFailed && item.State != ArtifactInterrupted {
			return false
		}
		failures++
		if item.CreatedAt.After(latestFailure) {
			latestFailure = item.CreatedAt
		}
	}
	if failures == 0 {
		return true
	}
	return failures < policyRetryLimit && now.Sub(latestFailure) >= policyRetryBackoff
}

// StartPolicyScheduler runs due policies one at a time, once a minute, until
// ctx ends. notify reports a failed run.
func (s *Service) StartPolicyScheduler(ctx context.Context, notify func(ctx context.Context, policy Policy, message string, resolved bool)) {
	if s == nil || s.Repository == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		holds := map[string]time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runDuePolicies(ctx, holds, notify)
			}
		}
	}()
}

func (s *Service) runDuePolicies(ctx context.Context, holds map[string]time.Time, notify func(ctx context.Context, policy Policy, message string, resolved bool)) {
	if err := s.PruneRestoreSafety(ctx, schedulerActor, s.now()); err != nil && ctx.Err() == nil {
		log.Printf("expired restore safety backups could not be removed: %v", err)
	}
	policies, err := s.Repository.ListPolicies(ctx)
	if err != nil {
		log.Printf("backup policies could not be read: %v", err)
		return
	}
	for _, policy := range policies {
		if ctx.Err() != nil {
			return
		}
		if until, held := holds[policy.ID]; held && s.now().Before(until) {
			continue
		}
		artifact, _, created, runErr := s.RunPolicy(ctx, schedulerActor, policy, s.now())
		if runErr != nil {
			// Nothing was recorded, so the check itself must not ask again a minute later.
			holds[policy.ID] = s.now().Add(policyRetryBackoff)
			log.Printf("backup policy %s failed to start: %v", policy.ID, runErr)
			if notify != nil {
				notify(ctx, policy, safeError(runErr), false)
			}
			continue
		}
		delete(holds, policy.ID)
		if !created {
			continue
		}
		final := s.awaitArtifact(ctx, artifact.ID)
		switch final.State {
		case ArtifactSucceeded:
			if notify != nil {
				notify(ctx, policy, "", true)
			}
		case ArtifactFailed, ArtifactInterrupted:
			if notify != nil {
				notify(ctx, policy, fmt.Sprintf("备份未完成（%s）", final.State), false)
			}
		}
	}
}

func (s *Service) awaitArtifact(ctx context.Context, id string) Artifact {
	waitCtx, cancel := context.WithTimeout(ctx, policyRunTimeout)
	defer cancel()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		item, err := s.Repository.GetArtifact(waitCtx, id)
		if err != nil {
			return Artifact{}
		}
		switch item.State {
		case ArtifactSucceeded, ArtifactFailed, ArtifactCancelled, ArtifactInterrupted:
			return item
		}
		select {
		case <-waitCtx.Done():
			return item
		case <-ticker.C:
		}
	}
}

// afterPolicyBackup applies retention once a policy's backup has succeeded,
// so a run of failures can never remove the backups that still work.
func (s *Service) afterPolicyBackup(actor hosts.User, policyID string) {
	if policyID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	policy, err := s.Repository.GetPolicy(ctx, policyID)
	if err != nil {
		return
	}
	if err = s.prunePolicy(ctx, actor, policy.ID, policy.RetentionCount, policy.MaxAgeDays, s.now()); err != nil {
		log.Printf("backup policy %s retention: %v", policy.ID, err)
	}
}

// backupReserve is the free space a backup always leaves on the panel disk:
// the panel's own database usually lives there.
const backupReserve = 512 << 20

const backupDiskCheck = 5 * time.Second

var errBackupDiskFull = errors.New("备份存储剩余空间不足 512 MB，已停止备份")

// watchBackupDisk cancels a running backup, whichever transport is writing it,
// before it fills the storage disk.
func watchBackupDisk(ctx context.Context, dir string) (context.Context, func()) {
	guarded, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(backupDiskCheck)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-guarded.Done():
				return
			case <-ticker.C:
				if free, known := storageFreeBytes(dir); known && free < backupReserve {
					cancel(errBackupDiskFull)
					return
				}
			}
		}
	}()
	return guarded, func() {
		close(done)
		cancel(nil)
	}
}
