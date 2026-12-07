// Backup policies: running them on schedule, pruning what they keep, and editing them.

package backupcenter

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

// RunPolicy is the scheduler seam for V8.8 policies. It makes the period
// idempotent across scheduler ticks and applies retention only to artifacts
// owned by the same policy.
func (s *Service) RunPolicy(ctx context.Context, actor hosts.User, policy Policy, now time.Time) (Artifact, taskcenter.Task, bool, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, taskcenter.Task{}, false, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return Artifact{}, taskcenter.Task{}, false, ErrRestoreNotAllowed
	}
	if err := policy.Validate(); err != nil {
		return Artifact{}, taskcenter.Task{}, false, err
	}
	items, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return Artifact{}, taskcenter.Task{}, false, err
	}
	if !policyPending(policy, items, now) {
		return Artifact{}, taskcenter.Task{}, false, nil
	}
	plan, err := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: policy.Source, StorageID: policy.StorageID})
	if err != nil || !plan.CanExecute {
		if err == nil {
			err = ErrPreflightBlocked
		}
		return Artifact{}, taskcenter.Task{}, false, err
	}
	artifact, task, err := s.CreateBackup(ctx, actor, CreateRequest{ExpiresAt: expirationFor(policy, now), Source: policy.Source, PlanID: plan.ID, PolicyID: policy.ID, StorageID: policy.StorageID, Confirm: true, IdempotencyKey: fmt.Sprintf("policy:%s:%d", policy.ID, now.Unix())})
	if err != nil {
		return Artifact{}, task, false, err
	}
	// Retention runs when the backup succeeds (see afterPolicyBackup).
	return artifact, task, true, nil
}

// RunPolicyNow runs a policy once now, whatever its schedule says, with the
// same preflight, expiry and retention as a scheduled run.
func (s *Service) RunPolicyNow(ctx context.Context, actor hosts.User, policy Policy, key string) (Artifact, taskcenter.Task, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, taskcenter.Task{}, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return Artifact{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	plan, err := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: policy.Source, StorageID: policy.StorageID})
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if !plan.CanExecute {
		return Artifact{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	now := time.Now().UTC()
	return s.CreateBackup(ctx, actor, CreateRequest{ExpiresAt: expirationFor(policy, now), Source: policy.Source, PlanID: plan.ID, PolicyID: policy.ID, StorageID: policy.StorageID, Confirm: true, IdempotencyKey: key})
}

func (s *Service) prunePolicy(ctx context.Context, actor hosts.User, policyID string, retention, maxAgeDays int, now time.Time) error {
	if retention < 1 {
		return nil
	}
	// The just-created artifact is not in the snapshot passed by the caller;
	// re-read the repository so retention is correct for both memory and SQL.
	items, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return err
	}
	// Only finished, working backups count: failed and running records must
	// not push a good backup out of the retention window.
	filtered := items[:0]
	for _, item := range items {
		if item.PolicyID == policyID && item.State == ArtifactSucceeded {
			filtered = append(filtered, item)
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].CreatedAt.After(filtered[j].CreatedAt) })
	cutoff := time.Time{}
	if maxAgeDays > 0 {
		cutoff = now.UTC().AddDate(0, 0, -maxAgeDays)
	}
	for index, item := range filtered {
		if index < retention && (cutoff.IsZero() || !item.CreatedAt.Before(cutoff)) {
			continue
		}
		if item.Locked {
			continue
		}
		if err := s.DeleteArtifact(ctx, actor, item.ID, true); err != nil {
			return err
		}
	}
	return nil
}

func expirationFor(policy Policy, created time.Time) *time.Time {
	if policy.MaxAgeDays <= 0 {
		return nil
	}
	expires := created.UTC().AddDate(0, 0, policy.MaxAgeDays)
	return &expires
}

func (s *Service) ListPolicies(ctx context.Context) ([]Policy, error) {
	if s == nil || s.Repository == nil {
		return nil, ErrUnavailable
	}
	return s.Repository.ListPolicies(ctx)
}

func (s *Service) GetPolicy(ctx context.Context, id string) (Policy, error) {
	if s == nil || s.Repository == nil {
		return Policy{}, ErrUnavailable
	}
	return s.Repository.GetPolicy(ctx, id)
}
func (s *Service) SavePolicy(ctx context.Context, actor hosts.User, item Policy) (Policy, error) {
	if !actorCanWrite(actor) {
		return Policy{}, ErrRestoreNotAllowed
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if err := s.authorizeSource(actor, item.Source); err != nil {
		return Policy{}, err
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = s.now()
	}
	item.UpdatedAt = s.now()
	if err := item.Validate(); err != nil {
		return Policy{}, err
	}
	if _, err := s.storage(ctx, item.StorageID); err != nil {
		return Policy{}, err
	}
	return item, s.Repository.SavePolicy(ctx, item)
}
func (s *Service) DeletePolicy(ctx context.Context, actor hosts.User, id string, confirm bool) error {
	if !actorCanWrite(actor) {
		return ErrRestoreNotAllowed
	}
	if !confirm {
		return ErrConfirmation
	}
	item, err := s.Repository.GetPolicy(ctx, id)
	if err != nil {
		return err
	}
	if err := s.authorizeSource(actor, item.Source); err != nil {
		return err
	}
	artifacts, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return err
	}
	for _, item := range artifacts {
		if item.PolicyID == id {
			return ErrConflict
		}
	}
	return s.Repository.DeletePolicy(ctx, id)
}
