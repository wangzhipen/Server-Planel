package backupcenter

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Coverage is the 3-2-1 standing of one policy: the live data plus its
// newest backup on the panel's disk plus every offsite copy of that backup.
// Three copies, two kinds of media, one of them away from the panel.
type Coverage struct {
	PolicyID   string `json:"policyId"`
	Name       string `json:"name"`
	Source     Source `json:"source"`
	ArtifactID string `json:"artifactId,omitempty"`
	// Copies counts the live data, the local backup and its uploaded copies.
	Copies int `json:"copies"`
	// Media are the kinds of storage holding a copy: "disk" plus target
	// kinds ("s3", "sftp").
	Media []string `json:"media"`
	// Offsite: the newest backup is uploaded somewhere.
	Offsite bool `json:"offsite"`
	// OffsiteAt is the newest backup of this policy that is offsite, which
	// may be older than the newest local one.
	OffsiteAt *time.Time `json:"offsiteAt,omitempty"`
	// Pending copies of the newest backup are still on the way.
	Pending int `json:"pending"`
	// Targets copy this policy by themselves (scope all, or listed).
	Targets []string `json:"targets"`
	// State: ok (3-2-1 met), stale (only an older backup or a copy on the
	// way is offsite), local (nothing offsite) or none (no backup yet).
	State string `json:"state"`
}

// CoverageReport is the 3-2-1 check of every visible policy, local-only ones
// first, with the targets one can be added to.
type CoverageReport struct {
	Items   []Coverage      `json:"items"`
	Targets []OffsiteTarget `json:"targets"`
	OK      int             `json:"ok"`
	Local   int             `json:"local"`
}

func copyCounts(item OffsiteCopy) bool {
	return item.State == CopyUploaded && item.Error == "" && item.UploadedAt != nil
}

func targetCovers(target OffsiteTarget, policyID string) bool {
	switch target.Scope {
	case "", "all":
		return true
	case "policies":
		for _, id := range target.PolicyIDs {
			if id == policyID {
				return true
			}
		}
	}
	return false
}

// CoverageForActor checks each visible policy against 3-2-1.
func (s *Service) CoverageForActor(ctx context.Context, actor hosts.User) (CoverageReport, error) {
	protections, err := s.ProtectionForActor(ctx, actor)
	if err != nil {
		return CoverageReport{}, err
	}
	artifacts, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: 5000})
	if err != nil {
		return CoverageReport{}, err
	}
	report := CoverageReport{Items: []Coverage{}, Targets: []OffsiteTarget{}}
	var targets []OffsiteTarget
	var copies []OffsiteCopy
	if s.Offsite != nil && s.Offsite.ready() == nil {
		all, err := s.Offsite.Store.ListTargets(ctx)
		if err != nil {
			return CoverageReport{}, err
		}
		for _, target := range all {
			if target.Enabled {
				targets = append(targets, target)
			}
		}
		if copies, err = s.Offsite.Store.ListCopies(ctx, ""); err != nil {
			return CoverageReport{}, err
		}
	}
	report.Targets = append(report.Targets, targets...)
	byTarget := map[string]OffsiteTarget{}
	for _, target := range targets {
		byTarget[target.ID] = target
	}
	policyOf := map[string]Artifact{}
	for _, item := range artifacts {
		policyOf[item.ID] = item
	}
	// Uploaded copies by artifact, and the newest offsite backup by policy.
	uploaded := map[string][]OffsiteTarget{}
	pending := map[string]int{}
	newestOffsite := map[string]time.Time{}
	for _, item := range copies {
		target, ok := byTarget[item.TargetID]
		if !ok || item.Kind != copyArtifact {
			continue
		}
		switch {
		case copyCounts(item):
			uploaded[item.Ref] = append(uploaded[item.Ref], target)
			if artifact, ok := policyOf[item.Ref]; ok && artifact.PolicyID != "" && artifact.CreatedAt.After(newestOffsite[artifact.PolicyID]) {
				newestOffsite[artifact.PolicyID] = artifact.CreatedAt
			}
		case item.State != CopyFailed:
			pending[item.Ref]++
		}
	}
	for _, protection := range protections {
		item := Coverage{PolicyID: protection.PolicyID, Name: protection.Name, Source: protection.Source, ArtifactID: protection.LastArtifactID, Media: []string{}, Targets: []string{}}
		for _, target := range targets {
			if targetCovers(target, protection.PolicyID) {
				item.Targets = append(item.Targets, target.Name)
			}
		}
		if at, ok := newestOffsite[protection.PolicyID]; ok {
			value := at
			item.OffsiteAt = &value
		}
		if item.ArtifactID == "" {
			item.State = "none"
			report.Items = append(report.Items, item)
			continue
		}
		item.Copies = 2 // the live data and the backup on the panel's disk
		media := map[string]bool{"disk": true}
		for _, target := range uploaded[item.ArtifactID] {
			item.Copies++
			media[target.Kind] = true
		}
		item.Offsite = len(uploaded[item.ArtifactID]) > 0
		item.Pending = pending[item.ArtifactID]
		for kind := range media {
			item.Media = append(item.Media, kind)
		}
		sort.Strings(item.Media)
		switch {
		case item.Offsite && item.Copies >= 3:
			item.State = "ok"
			report.OK++
		case item.OffsiteAt != nil || item.Pending > 0:
			item.State = "stale"
		default:
			item.State = "local"
			report.Local++
		}
		report.Items = append(report.Items, item)
	}
	rank := map[string]int{"local": 0, "stale": 1, "none": 2, "ok": 3}
	sort.SliceStable(report.Items, func(i, j int) bool { return rank[report.Items[i].State] < rank[report.Items[j].State] })
	return report, nil
}

// AddPolicyOffsite makes a target copy a policy from now on and sends the
// policy's newest backup right away. A target copying everything is left as
// it is; one copying only by hand starts copying just this policy.
func (s *Service) AddPolicyOffsite(ctx context.Context, actor hosts.User, targetID, policyID string) (OffsiteTarget, *OffsiteCopy, error) {
	o := s.Offsite
	if o == nil {
		return OffsiteTarget{}, nil, ErrUnavailable
	}
	if err := o.ready(); err != nil {
		return OffsiteTarget{}, nil, err
	}
	if err := requireAdmin(actor); err != nil {
		return OffsiteTarget{}, nil, err
	}
	policy, err := s.GetPolicyForActor(ctx, actor, policyID)
	if err != nil {
		return OffsiteTarget{}, nil, err
	}
	target, err := o.addPolicy(ctx, targetID, policy.ID)
	if err != nil {
		return OffsiteTarget{}, nil, err
	}
	artifacts, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: 5000})
	if err != nil {
		return target, nil, err
	}
	var newest *Artifact
	for i := range artifacts {
		item := artifacts[i]
		if item.PolicyID == policy.ID && item.State == ArtifactSucceeded && (newest == nil || item.CreatedAt.After(newest.CreatedAt)) {
			newest = &artifacts[i]
		}
	}
	if newest == nil {
		o.Wake()
		return target, nil, nil
	}
	created, err := o.CopyArtifact(ctx, actor, newest.ID, target.ID)
	if err != nil {
		return target, nil, err
	}
	return target, &created, nil
}

func (o *Offsite) addPolicy(ctx context.Context, targetID, policyID string) (OffsiteTarget, error) {
	unlock, err := o.lockTarget(ctx, targetID)
	if err != nil {
		return OffsiteTarget{}, err
	}
	defer unlock()
	target, sealed, err := o.Store.GetTarget(ctx, targetID)
	if err != nil {
		return OffsiteTarget{}, err
	}
	if !target.Enabled {
		return OffsiteTarget{}, fmt.Errorf("%w: the offsite target is disabled", ErrInvalid)
	}
	if targetCovers(target, policyID) {
		return target, nil
	}
	if target.Scope == "manual" {
		target.Scope, target.PolicyIDs = "policies", nil
	}
	target.PolicyIDs = append(target.PolicyIDs, policyID)
	target.UpdatedAt = o.now()
	if err := o.Store.SaveTarget(ctx, target, sealed); err != nil {
		return OffsiteTarget{}, err
	}
	return target, nil
}
