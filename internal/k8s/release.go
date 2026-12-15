package k8s

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Releases (design KA4): a new image goes out next to the running version
// and takes a growing share of the traffic (canary) or all of it at once
// (blue-green). Each step is watched with the shared health judgement
// (healthwatch, design F1): the new version's readiness and restarts, its
// 5xx share against the old version's when the cluster's Prometheus has the
// ingress metrics, and the site's probes. A worse step switches the traffic
// back and keeps the new pods for a look; a steady last step updates the
// workload itself to the new image and removes the release's objects.

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_releases (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS k8s_releases_cluster ON k8s_releases(cluster_id, started_at)`,
	)
}

// Release strategies.
const (
	StrategyCanary    = "canary"
	StrategyBlueGreen = "bluegreen"
)

// Release states.
const (
	ReleasePreparing = "preparing" // the new version is starting
	ReleaseWatching  = "watching"  // traffic is on it and it is watched
	ReleaseUndecided = "undecided" // a step ended without a verdict; waits for a person
	ReleasePromoting = "promoting" // the workload is being updated to the new image
	ReleasePromoted  = "promoted"
	ReleaseReverted  = "reverted"
	ReleaseFailed    = "failed" // promotion stalled; the traffic is left as it was
)

// Time limits.
const (
	releaseReadyLimit   = 10 * time.Minute
	releasePromoteLimit = 15 * time.Minute
	releaseKeepFor      = 24 * time.Hour // a reverted release's pods are kept this long
)

// releaseSeries are a signal's readings: the old version's (baseline) and
// the new version's (observed) over the current step.
type releaseSeries struct {
	Baseline []healthwatch.Sample `json:"baseline,omitempty"`
	Observed []healthwatch.Sample `json:"observed,omitempty"`
}

// Release is one image rollout.
type Release struct {
	ID        string `json:"id"`
	ClusterID string `json:"clusterId"`
	Namespace string `json:"namespace"`
	Workload  string `json:"workload"`
	Container string `json:"container"`
	Image     string `json:"image"`
	OldImage  string `json:"oldImage"`
	Strategy  string `json:"strategy"`
	// Controller is the ingress controller the canary is written for.
	Controller   string   `json:"controller,omitempty"`
	TraefikGroup string   `json:"traefikGroup,omitempty"`
	Service      string   `json:"service"`
	Ingress      string   `json:"ingress,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
	Port         int      `json:"port,omitempty"`
	// Selector is the Service's own selector, put back after blue-green.
	Selector map[string]string `json:"selector,omitempty"`
	Replicas int               `json:"replicas"`
	Weights  []int             `json:"weights"`
	// StepMinutes is how long each step is watched.
	StepMinutes int `json:"stepMinutes"`
	Step        int `json:"step"`
	// Weight is the share of traffic on the new version now; Pending the
	// share it gets once enough new pods are ready.
	Weight   int                       `json:"weight"`
	Pending  int                       `json:"pending,omitempty"`
	State    string                    `json:"state"`
	Reason   string                    `json:"reason,omitempty"`
	ReasonEN string                    `json:"reasonEn,omitempty"`
	Verdict  *healthwatch.Verdict      `json:"verdict,omitempty"`
	Samples  map[string]*releaseSeries `json:"samples,omitempty"`
	Counters map[string]float64        `json:"counters,omitempty"`
	// Cleaned: the release's own objects were removed.
	Cleaned     bool       `json:"cleaned,omitempty"`
	CreatedBy   string     `json:"createdBy"`
	CreatedRole string     `json:"createdRole"`
	DecidedBy   string     `json:"decidedBy,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	StepAt      time.Time  `json:"stepAt"`
	PromoteAt   time.Time  `json:"promoteAt,omitempty"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// Final: the release will not move by itself any more.
func (r Release) Final() bool {
	return r.State == ReleasePromoted || r.State == ReleaseReverted || r.State == ReleaseFailed
}

func shortName(name string, room int) string {
	if len(name) > room {
		name = strings.TrimRight(name[:room], "-.")
	}
	return name
}

// NextName is the new version's Deployment; NextService its Service;
// RouteName the canary Ingress, IngressRoute and TraefikService.
func (r Release) NextName() string {
	return shortName(r.Workload, 63-len(releaseSuffix)) + releaseSuffix
}
func (r Release) NextService() string {
	return shortName(r.Service, 63-len(releaseSuffix)) + releaseSuffix
}
func (r Release) RouteName() string {
	return shortName(r.Service, 63-len("-sp-route-tls")) + "-sp-route"
}

func (r Release) user() hosts.User { return hosts.User{ID: r.CreatedBy, Role: r.CreatedRole} }

// ReleaseInput starts a release; Preview returns the plan of the objects
// it creates.
type ReleaseInput struct {
	Namespace   string
	Name        string
	Container   string
	Image       string
	Strategy    string
	Weights     []int
	StepMinutes int
	// ID is the id the preview gave; the start reuses it so the objects match.
	ID        string
	Preview   bool
	Digest    string
	Confirmed []string
	TakeOver  bool
}

// ReleaseStart is a preview (Plan and Options) or the started release.
type ReleaseStart struct {
	ID      string         `json:"id,omitempty"`
	Plan    *Plan          `json:"plan,omitempty"`
	Options ReleaseOptions `json:"options"`
	Release *Release       `json:"release,omitempty"`
}

var (
	newReleaseID = func() string { return "rl" + newBuildID() }
	releaseID    = regexp.MustCompile(`^rl[0-9a-f]{12}$`)
	releaseMu    sync.Mutex
)

// normalizeSteps checks the traffic steps: rising shares ending at 100, at
// most five; blue-green has the one step.
func normalizeSteps(strategy string, weights []int, minutes int) ([]int, int, error) {
	if minutes == 0 {
		minutes = 10
	}
	if minutes < 2 || minutes > 120 {
		return nil, 0, fmt.Errorf("%w: each step is watched for 2 to 120 minutes", ErrInvalid)
	}
	switch strategy {
	case StrategyBlueGreen:
		return []int{100}, minutes, nil
	case StrategyCanary:
	default:
		return nil, 0, fmt.Errorf("%w: unknown strategy %q", ErrInvalid, strategy)
	}
	if len(weights) == 0 {
		weights = []int{10, 50, 100}
	}
	if len(weights) > 5 {
		return nil, 0, fmt.Errorf("%w: at most five steps", ErrInvalid)
	}
	last := 0
	for _, weight := range weights {
		if weight <= last || weight > 100 {
			return nil, 0, fmt.Errorf("%w: traffic steps must rise from 1 to 100", ErrInvalid)
		}
		last = weight
	}
	if last != 100 {
		weights = append(append([]int{}, weights...), 100)
	}
	return weights, minutes, nil
}

// ReleaseOptions reads what a release of this Deployment can do.
func (s *Service) ReleaseOptions(ctx context.Context, user hosts.User, clusterID, namespace, name string) (ReleaseOptions, error) {
	cluster, client, as, err := s.releaseClient(ctx, user, clusterID, namespace, name)
	if err != nil {
		return ReleaseOptions{}, err
	}
	target, err := s.findReleaseTarget(ctx, client, as, namespace, name)
	if err != nil {
		return ReleaseOptions{Why: strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")}, err
	}
	options := optionsOf(target)
	if active, err := s.Store.activeRelease(ctx, cluster.ID, namespace, name); err == nil && active != nil {
		options.Active = active
	}
	return options, nil
}

func optionsOf(target releaseTarget) ReleaseOptions {
	options := ReleaseOptions{
		Service: str(target.Service, "metadata", "name"), Ingress: str(target.Ingress, "metadata", "name"),
		Controller: target.Controller, Canary: target.Controller != "", BlueGreen: true, Why: target.Why, WhyEN: target.WhyEN,
		Replicas: intOf(dig(target.Deployment, "spec", "replicas"), 1), Hosts: ingressHosts(target.Ingress),
	}
	for _, entry := range anyList(dig(target.Deployment, "spec", "template", "spec", "containers")) {
		container := mapOf(entry)
		options.Containers = append(options.Containers, ReleaseContainer{Name: str(container, "name"), Image: str(container, "image")})
	}
	return options
}

func ingressHosts(ingress map[string]any) []string {
	out := []string{}
	for _, entry := range anyList(dig(ingress, "spec", "rules")) {
		if host := str(mapOf(entry), "host"); host != "" {
			out = append(out, host)
		}
	}
	return out
}

func (s *Service) releaseClient(ctx context.Context, user hosts.User, clusterID, namespace, name string) (Cluster, *Client, *Identity, error) {
	if !segment.MatchString(namespace) || !segment.MatchString(name) {
		return Cluster{}, nil, nil, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Cluster{}, nil, nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Cluster{}, nil, nil, err
	}
	return cluster, client, s.Identity(ctx, user), nil
}

// StartRelease previews or starts a release of a Deployment's new image.
func (s *Service) StartRelease(ctx context.Context, user hosts.User, clusterID string, input ReleaseInput) (ReleaseStart, error) {
	cluster, client, as, err := s.releaseClient(ctx, user, clusterID, input.Namespace, input.Name)
	if err != nil {
		return ReleaseStart{}, err
	}
	if !validImage(input.Image) || !segment.MatchString(input.Container) {
		return ReleaseStart{}, fmt.Errorf("%w: invalid container or image", ErrInvalid)
	}
	weights, minutes, err := normalizeSteps(input.Strategy, input.Weights, input.StepMinutes)
	if err != nil {
		return ReleaseStart{}, err
	}
	if active, err := s.Store.activeRelease(ctx, cluster.ID, input.Namespace, input.Name); err != nil {
		return ReleaseStart{}, err
	} else if active != nil {
		return ReleaseStart{}, fmt.Errorf("%w: %s already has a release in progress", ErrConflict, input.Name)
	}
	target, err := s.findReleaseTarget(ctx, client, as, input.Namespace, input.Name)
	if err != nil {
		return ReleaseStart{}, err
	}
	options := optionsOf(target)
	if input.Strategy == StrategyCanary && target.Controller == "" {
		return ReleaseStart{Options: options}, fmt.Errorf("%w: %s", ErrInvalid, target.WhyEN)
	}
	oldImage := ""
	for _, item := range options.Containers {
		if item.Name == input.Container {
			oldImage = item.Image
		}
	}
	if oldImage == "" {
		return ReleaseStart{Options: options}, fmt.Errorf("%w: %s has no container %q", ErrInvalid, input.Name, input.Container)
	}
	if oldImage == input.Image {
		return ReleaseStart{Options: options}, fmt.Errorf("%w: the container already runs %s", ErrInvalid, input.Image)
	}
	if input.ID == "" {
		input.ID = newReleaseID()
	} else if !releaseID.MatchString(input.ID) {
		return ReleaseStart{Options: options}, fmt.Errorf("%w: invalid release id", ErrInvalid)
	} else if _, err := s.Store.release(ctx, input.ID); err == nil {
		return ReleaseStart{Options: options}, fmt.Errorf("%w: this release was already started", ErrConflict)
	}
	now := s.now()
	release := Release{
		ID: input.ID, ClusterID: cluster.ID, Namespace: input.Namespace, Workload: input.Name, Container: input.Container,
		Image: input.Image, OldImage: oldImage, Strategy: input.Strategy, Service: options.Service, Ingress: options.Ingress, Hosts: options.Hosts,
		Replicas: max(options.Replicas, 1), Weights: weights, StepMinutes: minutes, State: ReleasePreparing,
		CreatedBy: user.ID, CreatedRole: user.Role, StartedAt: now, StepAt: now, UpdatedAt: now,
	}
	if input.Strategy == StrategyCanary {
		release.Controller, release.TraefikGroup = target.Controller, target.TraefikGroup
	} else {
		release.Selector = map[string]string{}
		for key, value := range mapOf(dig(target.Service, "spec", "selector")) {
			release.Selector[key] = fmt.Sprint(value)
		}
	}
	replicas := release.Replicas
	if input.Strategy == StrategyCanary {
		replicas = canaryReplicas(release.Replicas, weights[0])
	}
	objects := []map[string]any{nextDeployment(release, target.Deployment, target.Service, replicas), nextService(release, target.Service)}
	switch release.Controller {
	case ControllerNginx:
		objects = append(objects, nginxCanaryIngress(release, target.Ingress, 0))
	case ControllerTraefik:
		routing := traefikObjects(release, target, 0)
		release.Port = intOf(mapOf(anyList(dig(routing[0], "spec", "weighted", "services"))[0])["port"], 80)
		objects = append(objects, routing...)
	}
	plan, err := s.planWith(ctx, user, cluster.ID, objects, planOptions{})
	if err != nil {
		return ReleaseStart{Options: options}, err
	}
	if input.Preview {
		return ReleaseStart{ID: release.ID, Plan: &plan, Options: options}, nil
	}
	if _, err := s.Apply(ctx, user, cluster.ID, ApplyInput{Objects: objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver, Action: "k8s.release.start"}); err != nil {
		// Whatever was written before the failure goes again.
		s.removeReleaseObjects(ctx, client, as, release)
		return ReleaseStart{Options: options}, err
	}
	if err := s.Store.saveRelease(ctx, release); err != nil {
		return ReleaseStart{Options: options}, err
	}
	s.audit(ctx, user, "k8s.release.start", cluster, "success", fmt.Sprintf("%s %s/%s %s → %s (%v, %d min)", release.Strategy, release.Namespace, release.Workload, oldImage, release.Image, weights, minutes))
	s.releaseChanged(ctx, release)
	return ReleaseStart{Release: &release, Options: options}, nil
}

// canaryReplicas is the new version's size for a traffic share: the share
// of the workload's replicas, at least one.
func canaryReplicas(replicas, weight int) int {
	return max(1, int(math.Ceil(float64(replicas)*float64(weight)/100)))
}

// Releases lists a cluster's releases, newest first.
func (s *Service) Releases(ctx context.Context, user hosts.User, clusterID string) ([]Release, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	return s.Store.releases(ctx, cluster.ID, 50)
}

// GetRelease reads one release.
func (s *Service) GetRelease(ctx context.Context, user hosts.User, clusterID, id string) (Release, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Release{}, err
	}
	release, err := s.Store.release(ctx, id)
	if err != nil || release.ClusterID != cluster.ID {
		return Release{}, notFoundf("release not found")
	}
	return release, nil
}

// RecentReleases are every cluster's releases since a time (duty card).
func (s *Service) RecentReleases(ctx context.Context, since time.Time) ([]Release, error) {
	return s.Store.releasesSince(ctx, since)
}

// PromoteRelease skips the remaining steps: the workload gets the new image now.
func (s *Service) PromoteRelease(ctx context.Context, user hosts.User, clusterID, id string) (Release, error) {
	return s.decideRelease(ctx, user, clusterID, id, func(release *Release, cluster Cluster, client *Client) error {
		if release.State != ReleaseWatching && release.State != ReleaseUndecided {
			return fmt.Errorf("%w: only a release being watched can be promoted", ErrConflict)
		}
		release.DecidedBy = user.ID
		s.startPromotion(release, "已手动转正", "Promoted by hand")
		return nil
	})
}

// RevertRelease switches the traffic back to the running version.
func (s *Service) RevertRelease(ctx context.Context, user hosts.User, clusterID, id string) (Release, error) {
	return s.decideRelease(ctx, user, clusterID, id, func(release *Release, cluster Cluster, client *Client) error {
		if release.State != ReleasePreparing && release.State != ReleaseWatching && release.State != ReleaseUndecided && release.State != ReleaseFailed {
			return fmt.Errorf("%w: this release cannot be switched back now", ErrConflict)
		}
		return s.revertRelease(ctx, client, release, user, "已手动切回旧版本", "Switched back to the running version by hand")
	})
}

// CleanupRelease removes a finished release's leftover objects (the new
// pods kept after a revert).
func (s *Service) CleanupRelease(ctx context.Context, user hosts.User, clusterID, id string) (Release, error) {
	return s.decideRelease(ctx, user, clusterID, id, func(release *Release, cluster Cluster, client *Client) error {
		if !release.Final() || release.State == ReleasePromoted {
			return fmt.Errorf("%w: only a reverted or failed release is cleaned up", ErrConflict)
		}
		if release.State == ReleaseFailed && release.Strategy == StrategyBlueGreen {
			s.restoreSelector(ctx, client, s.Identity(ctx, user), *release)
		}
		if err := s.removeReleaseObjects(ctx, client, s.Identity(ctx, user), *release); err != nil {
			return err
		}
		release.Cleaned = true
		s.audit(ctx, user, "k8s.release.cleanup", cluster, "success", release.Namespace+"/"+release.Workload+" "+release.ID)
		return nil
	})
}

func (s *Service) decideRelease(ctx context.Context, user hosts.User, clusterID, id string, change func(*Release, Cluster, *Client) error) (Release, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Release{}, err
	}
	releaseMu.Lock()
	defer releaseMu.Unlock()
	release, err := s.Store.release(ctx, id)
	if err != nil || release.ClusterID != cluster.ID {
		return Release{}, notFoundf("release not found")
	}
	if user.Role == RoleReadOnly {
		return release, fmt.Errorf("%w: read-only accounts cannot change releases", ErrDenied)
	}
	if ok, err := s.Can(ctx, user, cluster, "update", Resource{Name: "deployments", Kind: "Deployment", Group: "apps", Version: "v1", Namespaced: true}, release.Namespace); err != nil || !ok {
		return release, fmt.Errorf("%w: you may not change workloads in %s", ErrDenied, release.Namespace)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return release, err
	}
	if err := change(&release, cluster, client); err != nil {
		return release, err
	}
	release.UpdatedAt = s.now()
	if err := s.Store.saveRelease(ctx, release); err != nil {
		return release, err
	}
	s.releaseChanged(ctx, release)
	return release, nil
}

func (s *Service) releaseChanged(ctx context.Context, release Release) {
	if s.ReleaseChanged != nil {
		s.ReleaseChanged(ctx, release)
	}
}

// patchAs sends a JSON merge patch as an identity.
func patchAs(ctx context.Context, client *Client, as *Identity, path string, patch map[string]any) error {
	body, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	return translate(client.Do(ctx, Request{Method: "PATCH", Path: path, Query: url.Values{"fieldManager": {FieldManager}}, Body: body, ContentType: "application/merge-patch+json", As: as}, nil))
}

// setWeight puts a share of the traffic on the new version.
func (s *Service) setWeight(ctx context.Context, client *Client, as *Identity, release *Release, weight int) error {
	ns := release.Namespace
	switch {
	case release.Strategy == StrategyBlueGreen:
		selector := map[string]any{}
		for key := range release.Selector {
			selector[key] = nil
		}
		selector[ReleaseLabel] = release.ID
		if err := patchAs(ctx, client, as, "/api/v1/namespaces/"+ns+"/services/"+release.Service, map[string]any{"spec": map[string]any{"selector": selector}}); err != nil {
			return err
		}
	case release.Controller == ControllerNginx:
		if err := patchAs(ctx, client, as, "/apis/networking.k8s.io/v1/namespaces/"+ns+"/ingresses/"+release.RouteName(), map[string]any{"metadata": map[string]any{"annotations": map[string]any{nginxWeight: strconv.Itoa(weight)}}}); err != nil {
			return err
		}
	case release.Controller == ControllerTraefik:
		path := "/apis/" + release.TraefikGroup + "/v1alpha1/namespaces/" + ns + "/traefikservices/" + release.RouteName()
		if err := patchAs(ctx, client, as, path, map[string]any{"spec": map[string]any{"weighted": map[string]any{"services": traefikWeights(*release, release.Port, weight)}}}); err != nil {
			return err
		}
	}
	release.Weight = weight
	return nil
}

// restoreSelector puts the Service's own selector back (blue-green).
func (s *Service) restoreSelector(ctx context.Context, client *Client, as *Identity, release Release) error {
	selector := map[string]any{ReleaseLabel: nil}
	for key, value := range release.Selector {
		selector[key] = value
	}
	return patchAs(ctx, client, as, "/api/v1/namespaces/"+release.Namespace+"/services/"+release.Service, map[string]any{"spec": map[string]any{"selector": selector}})
}

// revertRelease sends all traffic back to the running version and keeps the
// new pods for a look; they are removed after a day or by a person.
func (s *Service) revertRelease(ctx context.Context, client *Client, release *Release, by hosts.User, reason, reasonEN string) error {
	as := s.Identity(ctx, release.user())
	if by.ID != "" && by.ID != "system" {
		as = s.Identity(ctx, by)
	}
	var err error
	if release.Strategy == StrategyBlueGreen {
		if release.Weight > 0 || release.State == ReleaseFailed {
			err = s.restoreSelector(ctx, client, as, *release)
		}
	} else {
		for _, path := range releasePaths(*release) {
			if failed := deleteQuiet(ctx, client, as, path); failed != nil && err == nil {
				err = failed
			}
		}
	}
	if err != nil {
		return fmt.Errorf("切回失败 / switching back failed: %w", err)
	}
	now := s.now()
	release.Weight, release.Pending = 0, 0
	release.State, release.Reason, release.ReasonEN, release.FinishedAt = ReleaseReverted, reason, reasonEN, &now
	if release.DecidedBy == "" {
		release.DecidedBy = nonEmpty(by.ID, "system")
	}
	cluster, _, _ := s.Store.Get(ctx, release.ClusterID)
	s.audit(ctx, nonEmptyUser(by, release.user()), "k8s.release.revert", cluster, "success", release.Namespace+"/"+release.Workload+" "+release.Image+": "+reason)
	return nil
}

func nonEmptyUser(user, fallback hosts.User) hosts.User {
	if user.ID == "" {
		return fallback
	}
	return user
}

func (s *Service) removeReleaseObjects(ctx context.Context, client *Client, as *Identity, release Release) error {
	var err error
	for _, path := range append(releasePaths(release), nextPaths(release)...) {
		if failed := deleteQuiet(ctx, client, as, path); failed != nil && err == nil {
			err = failed
		}
	}
	return err
}

// startPromotion moves to updating the workload itself.
func (s *Service) startPromotion(release *Release, reason, reasonEN string) {
	release.State, release.PromoteAt = ReleasePromoting, s.now()
	release.Reason, release.ReasonEN = reason, reasonEN
}

// RunReleases moves every release along once per interval.
func (s *Service) RunReleases(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		s.TickReleases(ctx)
	}
}

// TickReleases runs one round: the active releases, then the leftovers of
// reverted ones that were kept long enough.
func (s *Service) TickReleases(ctx context.Context) {
	list, err := s.Store.releasesSince(ctx, s.now().Add(-14*24*time.Hour))
	if err != nil {
		return
	}
	for _, item := range list {
		if item.Final() && (item.Cleaned || item.State == ReleasePromoted || item.FinishedAt == nil || s.now().Sub(*item.FinishedAt) < releaseKeepFor) {
			continue
		}
		s.tickRelease(ctx, item.ID)
	}
}

func (s *Service) tickRelease(ctx context.Context, id string) {
	releaseMu.Lock()
	defer releaseMu.Unlock()
	release, err := s.Store.release(ctx, id)
	if err != nil {
		return
	}
	cluster, _, err := s.Store.Get(ctx, release.ClusterID)
	if err != nil {
		return
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return // offline: the next round tries again
	}
	before := release.State
	as := s.Identity(ctx, release.user())
	switch release.State {
	case ReleasePreparing:
		s.tickPreparing(ctx, client, as, &release)
	case ReleaseWatching:
		s.tickWatching(ctx, client, as, &release)
	case ReleasePromoting:
		s.tickPromoting(ctx, client, as, &release)
	case ReleaseReverted, ReleaseFailed:
		if !release.Cleaned && release.FinishedAt != nil && s.now().Sub(*release.FinishedAt) >= releaseKeepFor {
			if release.State == ReleaseFailed && release.Strategy == StrategyBlueGreen {
				// A failed blue-green release keeps the traffic where it
				// was; it is not cleaned up behind anyone's back.
				return
			}
			if s.removeReleaseObjects(ctx, client, as, release) == nil {
				release.Cleaned = true
			}
		}
	default:
		return
	}
	release.UpdatedAt = s.now()
	if err := s.Store.saveRelease(ctx, release); err != nil {
		log.Printf("k8s: save release %s: %v", release.ID, err)
		return
	}
	if release.State != before || release.State == ReleaseWatching {
		s.releaseChanged(ctx, release)
	}
}

// deploymentStatus is what a Deployment reports about its rollout.
type deploymentStatus struct {
	Desired, Ready, Updated, Available int
	Done                               bool
	Found                              bool
}

func readDeployment(ctx context.Context, client *Client, as *Identity, namespace, name string) deploymentStatus {
	var object map[string]any
	if client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + namespace + "/deployments/" + name, As: as}, &object) != nil {
		return deploymentStatus{}
	}
	status := deploymentStatus{Found: true, Desired: intOf(dig(object, "spec", "replicas"), 1),
		Ready: intOf(dig(object, "status", "readyReplicas"), 0), Updated: intOf(dig(object, "status", "updatedReplicas"), 0), Available: intOf(dig(object, "status", "availableReplicas"), 0)}
	observed, generation := intOf(dig(object, "status", "observedGeneration"), 0), intOf(dig(object, "metadata", "generation"), 0)
	status.Done = observed >= generation && status.Updated >= status.Desired && status.Available >= status.Desired && intOf(dig(object, "status", "replicas"), 0) == status.Desired
	return status
}

func (s *Service) tickPreparing(ctx context.Context, client *Client, as *Identity, release *Release) {
	next := readDeployment(ctx, client, as, release.Namespace, release.NextName())
	wanted := 1
	if release.Strategy == StrategyBlueGreen {
		wanted = release.Replicas
	}
	if next.Found && next.Ready >= wanted {
		if err := s.setWeight(ctx, client, as, release, release.Weights[0]); err != nil {
			_ = s.revertRelease(ctx, client, release, hosts.User{}, "切换流量失败："+err.Error(), "Moving traffic failed: "+err.Error())
			return
		}
		release.State, release.Step, release.StepAt = ReleaseWatching, 0, s.now()
		release.Samples, release.Counters, release.Verdict = nil, nil, nil
		release.Reason, release.ReasonEN = "", ""
		return
	}
	if s.now().Sub(release.StartedAt) > releaseReadyLimit {
		_ = s.revertRelease(ctx, client, release, hosts.User{}, "新版本 10 分钟内没有就绪，没有切流量", "The new version was not ready within 10 minutes; no traffic was moved")
	}
}

// tickWatching takes one reading, judges the step and acts on the verdict.
func (s *Service) tickWatching(ctx context.Context, client *Client, as *Identity, release *Release) {
	now := s.now()
	if release.Pending > 0 {
		// The new version was scaled for the next share; move the
		// traffic once enough of it is ready.
		next := readDeployment(ctx, client, as, release.Namespace, release.NextName())
		if next.Ready >= canaryReplicas(release.Replicas, release.Pending) {
			if err := s.setWeight(ctx, client, as, release, release.Pending); err != nil {
				_ = s.revertRelease(ctx, client, release, hosts.User{}, "切换流量失败："+err.Error(), "Moving traffic failed: "+err.Error())
				return
			}
			release.Pending, release.StepAt = 0, now
			release.Samples, release.Counters = nil, nil
		} else if now.Sub(release.StepAt) > releaseReadyLimit {
			_ = s.revertRelease(ctx, client, release, hosts.User{}, "扩容的新版本副本 10 分钟内没有就绪", "The added new-version replicas were not ready within 10 minutes")
		}
		return
	}
	s.sampleRelease(ctx, client, as, release, now)
	verdict := s.judgeRelease(*release)
	release.Verdict = &verdict
	if verdict.State == healthwatch.Worse {
		_ = s.revertRelease(ctx, client, release, hosts.User{}, verdict.Reason+"，已切回旧版本", verdict.ReasonEN+"; switched back to the running version")
		return
	}
	if now.Sub(release.StepAt) < time.Duration(release.StepMinutes)*time.Minute {
		return
	}
	if verdict.State == healthwatch.Unknown {
		release.State, release.Reason, release.ReasonEN = ReleaseUndecided, verdict.Reason, verdict.ReasonEN
		return
	}
	if release.Step+1 >= len(release.Weights) {
		s.startPromotion(release, verdict.Reason+"，转正中", verdict.ReasonEN+"; promoting")
		return
	}
	release.Step++
	weight := release.Weights[release.Step]
	if release.Strategy == StrategyCanary {
		replicas := canaryReplicas(release.Replicas, weight)
		if err := patchAs(ctx, client, as, "/apis/apps/v1/namespaces/"+release.Namespace+"/deployments/"+release.NextName(), map[string]any{"spec": map[string]any{"replicas": replicas}}); err != nil {
			_ = s.revertRelease(ctx, client, release, hosts.User{}, "扩容新版本失败："+err.Error(), "Scaling the new version failed: "+err.Error())
			return
		}
	}
	release.Pending, release.StepAt = weight, now
}

// tickPromoting updates the workload to the new image, waits for it and
// then removes the release's objects.
func (s *Service) tickPromoting(ctx context.Context, client *Client, as *Identity, release *Release) {
	user := release.user()
	stable := readDeployment(ctx, client, as, release.Namespace, release.Workload)
	current := ""
	var live map[string]any
	if client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + release.Namespace + "/deployments/" + release.Workload, As: as}, &live) == nil {
		for _, entry := range anyList(dig(live, "spec", "template", "spec", "containers")) {
			if container := mapOf(entry); str(container, "name") == release.Container {
				current = str(container, "image")
			}
		}
	}
	if current != release.Image {
		input := ActionInput{Target: Target{Resource: "deployments", Namespace: release.Namespace, Name: release.Workload}, Action: "image", Container: release.Container, Image: release.Image, Preview: true}
		preview, err := s.Act(ctx, user, release.ClusterID, input)
		if err == nil && (preview.Plan == nil || preview.Plan.Blocked) {
			err = errors.New(blockedOrConfirm(preview.Plan))
		}
		if err == nil {
			input.Preview, input.Digest = false, preview.Plan.Digest
			for _, need := range preview.Plan.Decision.Confirmations {
				input.Confirmed = append(input.Confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
			}
			_, err = s.Act(ctx, user, release.ClusterID, input)
		}
		if err != nil {
			_ = s.revertRelease(ctx, client, release, hosts.User{}, "转正时更新负载镜像失败（"+err.Error()+"），已切回旧版本", "Updating the workload's image failed ("+err.Error()+"); switched back to the running version")
		}
		return
	}
	if !stable.Done {
		if s.now().Sub(release.PromoteAt) > releasePromoteLimit {
			now := s.now()
			release.State, release.FinishedAt = ReleaseFailed, &now
			release.Reason = "负载更新到新镜像后 15 分钟没有完成滚动，流量保持现状，请检查后切回或清理"
			release.ReasonEN = "The workload did not finish rolling out the new image within 15 minutes; traffic is left as it is — check it, then switch back or clean up"
		}
		return
	}
	if release.Strategy == StrategyBlueGreen {
		if err := s.restoreSelector(ctx, client, as, *release); err != nil {
			return // try again next round
		}
	}
	if err := s.removeReleaseObjects(ctx, client, as, *release); err != nil {
		return
	}
	now := s.now()
	release.Weight, release.Cleaned = 0, true
	release.State, release.FinishedAt = ReleasePromoted, &now
	if release.Reason == "" || strings.HasSuffix(release.Reason, "转正中") {
		release.Reason = strings.TrimSuffix(release.Reason, "，转正中") + "，已转正"
		release.ReasonEN = strings.TrimSuffix(release.ReasonEN, "; promoting") + "; promoted"
	}
	cluster, _, _ := s.Store.Get(ctx, release.ClusterID)
	s.audit(ctx, user, "k8s.release.promote", cluster, "success", release.Namespace+"/"+release.Workload+" "+release.Image)
}

// ---- readings ----

func (r *Release) add(signal string, baseline, observed *healthwatch.Sample) {
	if r.Samples == nil {
		r.Samples = map[string]*releaseSeries{}
	}
	series := r.Samples[signal]
	if series == nil {
		series = &releaseSeries{}
		r.Samples[signal] = series
	}
	if baseline != nil {
		series.Baseline = append(series.Baseline, *baseline)
	}
	if observed != nil {
		series.Observed = append(series.Observed, *observed)
	}
	const keep = 240 // two hours of readings
	if len(series.Baseline) > keep {
		series.Baseline = series.Baseline[len(series.Baseline)-keep:]
	}
	if len(series.Observed) > keep {
		series.Observed = series.Observed[len(series.Observed)-keep:]
	}
}

// restarts sums the container restarts of the pods a selector picks.
func restarts(ctx context.Context, client *Client, as *Identity, namespace, selector string) (float64, int, bool) {
	var pods list
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods", Query: url.Values{"labelSelector": {selector}}, As: as}, &pods) != nil {
		return 0, 0, false
	}
	total := 0.0
	for _, pod := range pods.Items {
		for _, entry := range anyList(dig(pod, "status", "containerStatuses")) {
			total += num(mapOf(entry)["restartCount"])
		}
	}
	return total, len(pods.Items), true
}

const (
	signalReady    = "ready"
	signalRestarts = "restarts"
	signal5xx      = "5xx"
	signalProbe    = "probe"
)

func (s *Service) sampleRelease(ctx context.Context, client *Client, as *Identity, release *Release, now time.Time) {
	next := readDeployment(ctx, client, as, release.Namespace, release.NextName())
	ready := 0.0
	if next.Ready > 0 {
		ready = 1
	}
	release.add(signalReady, nil, &healthwatch.Sample{At: now, Value: ready})
	if release.Counters == nil {
		release.Counters = map[string]float64{}
	}
	var stableSelector string
	var live map[string]any
	if client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + release.Namespace + "/deployments/" + release.Workload, As: as}, &live) == nil {
		stableSelector = labelSelector(mapOf(dig(live, "spec", "selector", "matchLabels")))
	}
	nextTotal, nextPods, okNext := restarts(ctx, client, as, release.Namespace, ReleaseLabel+"="+release.ID)
	stableTotal, stablePods, okStable := 0.0, 0, false
	if stableSelector != "" {
		stableTotal, stablePods, okStable = restarts(ctx, client, as, release.Namespace, stableSelector)
	}
	if okNext && okStable {
		lastNext, seenNext := release.Counters["next"]
		lastStable, seenStable := release.Counters["stable"]
		release.Counters["next"], release.Counters["stable"] = nextTotal, stableTotal
		if seenNext && seenStable {
			observed := math.Max(nextTotal-lastNext, 0)
			baseline := math.Max(stableTotal-lastStable, 0)
			if stablePods > 0 {
				// Per pod, scaled to the new version's size.
				baseline = baseline / float64(stablePods) * float64(max(nextPods, 1))
			}
			release.add(signalRestarts, &healthwatch.Sample{At: now, Value: baseline}, &healthwatch.Sample{At: now, Value: observed})
		}
	}
	if release.Strategy == StrategyCanary && release.Weight > 0 {
		if stable, next, ok := s.errorShares(ctx, client, *release, now); ok {
			release.add(signal5xx, &healthwatch.Sample{At: now, Value: stable}, &healthwatch.Sample{At: now, Value: next})
		}
	}
	if s.ReleaseProbe != nil && len(release.Hosts) > 0 {
		if value, ok := s.ReleaseProbe(ctx, release.Hosts, release.StepAt); ok {
			release.add(signalProbe, nil, &healthwatch.Sample{At: now, Value: value})
		}
	}
}

// errorShares reads the old and new versions' 5xx share (percent) over the
// last two minutes from the cluster's Prometheus, when it has the ingress
// controller's metrics.
func (s *Service) errorShares(ctx context.Context, client *Client, release Release, at time.Time) (float64, float64, bool) {
	config, err := s.Store.monitorConfig(ctx, release.ClusterID)
	if err != nil || config.Mode == "" {
		return 0, 0, false
	}
	if config.Mode == "external" {
		client.AllowPrometheus(config.Namespace + "/" + fmt.Sprintf("%s:%d", config.Service, config.Port))
	}
	share := func(service string) (float64, bool) {
		var queries []string
		switch release.Controller {
		case ControllerNginx:
			for _, label := range []string{"service", "exported_service"} {
				selector := fmt.Sprintf(`%s="%s"`, label, service)
				queries = append(queries, fmt.Sprintf(`100 * sum(rate(nginx_ingress_controller_requests{%s,status=~"5.."}[2m])) / sum(rate(nginx_ingress_controller_requests{%s}[2m]))`, selector, selector))
			}
		case ControllerTraefik:
			selector := fmt.Sprintf(`service=~"%s-%s-[^-]+@kubernetes(crd)?"`, release.Namespace, service)
			queries = append(queries, fmt.Sprintf(`100 * sum(rate(traefik_service_requests_total{%s,code=~"5.."}[2m])) / sum(rate(traefik_service_requests_total{%s}[2m]))`, selector, selector))
		}
		for _, query := range queries {
			samples, err := s.promQuery(ctx, client, config, query, at)
			if err != nil || len(samples) == 0 || math.IsNaN(samples[0].Value) || math.IsInf(samples[0].Value, 0) {
				continue
			}
			return samples[0].Value, true
		}
		return 0, false
	}
	next, ok := share(release.NextService())
	if !ok {
		return 0, 0, false
	}
	stable, ok := share(release.Service)
	if !ok {
		// The old version has no traffic left at 100 %: its share is
		// taken as clean rather than unknown.
		if release.Weight < 100 {
			return 0, 0, false
		}
		stable = 0
	}
	return stable, next, true
}

// judgeRelease judges the current step with the signals that have
// readings: the new version against the old one over the same minutes.
func (s *Service) judgeRelease(release Release) healthwatch.Verdict {
	window := time.Duration(release.StepMinutes) * time.Minute
	spec := healthwatch.Spec{Target: healthwatch.Target{Kind: "workload", ClusterID: release.ClusterID, Object: release.Namespace + "/" + release.Workload}, Baseline: window, Window: window}
	series := map[string]healthwatch.Series{}
	signals := map[string]healthwatch.Signal{
		signalReady:    {Name: signalReady, Label: [2]string{"新版本就绪副本", "the new version's ready replicas"}, Rule: healthwatch.RuleUp, Run: 2},
		signalRestarts: {Name: signalRestarts, Label: [2]string{"新版本重启", "new version restarts"}, Rule: healthwatch.RuleCount, Floor: 2},
		signal5xx:      {Name: signal5xx, Label: [2]string{"新版本的 5xx 比例", "the new version's 5xx share"}, Rule: healthwatch.RuleRatio, Factor: 3, Floor: 2, Unit: "%"},
		signalProbe:    {Name: signalProbe, Label: [2]string{"站点拨测", "the site's probes"}, Rule: healthwatch.RuleUp, Run: 2},
	}
	for _, name := range []string{signalReady, signalRestarts, signal5xx, signalProbe} {
		readings := release.Samples[name]
		if readings == nil || len(readings.Observed) == 0 {
			continue
		}
		signal := signals[name]
		if !signal.Hard() && len(readings.Baseline) == 0 {
			continue
		}
		spec.Signals = append(spec.Signals, signal)
		series[name] = healthwatch.Series{Baseline: readings.Baseline, Observed: readings.Observed}
	}
	return healthwatch.Judge(spec, series)
}

// ---- store ----

func (s Store) saveRelease(ctx context.Context, release Release) error {
	data, err := json.Marshal(release)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO k8s_releases (id,cluster_id,state,started_at,data) VALUES (?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET state=excluded.state, data=excluded.data`, release.ID, release.ClusterID, release.State, stampText(release.StartedAt), string(data))
	return err
}

func (s Store) release(ctx context.Context, id string) (Release, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_releases WHERE id=?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Release{}, notFoundf("release not found")
	}
	if err != nil {
		return Release{}, err
	}
	var release Release
	return release, json.Unmarshal([]byte(data), &release)
}

func (s Store) scanReleases(rows *sql.Rows, err error) ([]Release, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Release{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var release Release
		if json.Unmarshal([]byte(data), &release) == nil {
			out = append(out, release)
		}
	}
	return out, rows.Err()
}

func (s Store) releases(ctx context.Context, clusterID string, limit int) ([]Release, error) {
	return s.scanReleases(s.DB.QueryContext(ctx, `SELECT data FROM k8s_releases WHERE cluster_id=? ORDER BY started_at DESC LIMIT ?`, clusterID, limit))
}

func (s Store) releasesSince(ctx context.Context, since time.Time) ([]Release, error) {
	return s.scanReleases(s.DB.QueryContext(ctx, `SELECT data FROM k8s_releases WHERE started_at>=? ORDER BY started_at DESC LIMIT 500`, stampText(since)))
}

// activeRelease is the workload's release that is not finished, if any.
func (s Store) activeRelease(ctx context.Context, clusterID, namespace, name string) (*Release, error) {
	list, err := s.scanReleases(s.DB.QueryContext(ctx, `SELECT data FROM k8s_releases WHERE cluster_id=? AND state IN (?,?,?,?) ORDER BY started_at DESC`, clusterID, ReleasePreparing, ReleaseWatching, ReleaseUndecided, ReleasePromoting))
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if item.Namespace == namespace && item.Workload == name {
			return &item, nil
		}
	}
	return nil, nil
}
