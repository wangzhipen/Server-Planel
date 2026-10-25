package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s/helmlite"
	"github.com/goccy/go-yaml"
)

// Helm releases (step 7). Charts are rendered in the panel (helmlite) and
// written through the same pipeline as every other change: policy, dry
// run, diff, the user's identity and the audit log. The release record is
// Helm's own, so the helm CLI sees the panel's releases and the other way
// round. Objects of a release stay read-only elsewhere in the panel.

var releaseName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,51}[a-z0-9])?$`)

const (
	maxHelmObjects = 300
	chartSourceKey = "server-panel.io/chart-source"
)

// HelmSource is where a chart comes from: a repository or an upload.
type HelmSource struct {
	ChartRef
	Upload []byte
}

// ObjectRef names one object.
type ObjectRef struct {
	APIVersion string `json:"apiVersion,omitempty"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
}

func refOf(object map[string]any) ObjectRef {
	return ObjectRef{APIVersion: str(object, "apiVersion"), Kind: str(object, "kind"), Namespace: str(object, "metadata", "namespace"), Name: str(object, "metadata", "name")}
}

func (r ObjectRef) key() string {
	return r.APIVersion + "|" + r.Kind + "|" + r.Namespace + "|" + r.Name
}

func (s *Service) loadChart(ctx context.Context, user hosts.User, source HelmSource) (*helmlite.Chart, string, error) {
	data := source.Upload
	version := ""
	if len(data) == 0 {
		var err error
		data, version, err = s.FetchChart(withLAN(ctx, user.Role == RoleAdmin), source.ChartRef)
		if err != nil {
			return nil, "", err
		}
	}
	chart, err := helmlite.LoadArchive(data)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return chart, nonEmpty(version, chart.Metadata.Version), nil
}

// HelmChartInfo is what the install form shows about a chart.
type HelmChartInfo struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	AppVersion  string   `json:"appVersion,omitempty"`
	Description string   `json:"description,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Versions    []string `json:"versions,omitempty"`
	Values      string   `json:"values"`
	Readme      string   `json:"readme,omitempty"`
}

// HelmChart reads a chart's description, versions and default values.
func (s *Service) HelmChart(ctx context.Context, user hosts.User, source HelmSource) (HelmChartInfo, error) {
	if user.Role == RoleReadOnly {
		return HelmChartInfo{}, ErrDenied
	}
	chart, version, err := s.loadChart(ctx, user, source)
	if err != nil {
		return HelmChartInfo{}, err
	}
	info := HelmChartInfo{Name: chart.Metadata.Name, Version: version, AppVersion: chart.Metadata.AppVersion, Description: chart.Metadata.Description, Icon: chart.Metadata.Icon, Values: string(chart.RawValues)}
	if len(source.Upload) == 0 {
		if versions, err := s.ChartVersions(withLAN(ctx, user.Role == RoleAdmin), source.ChartRef); err == nil {
			if len(versions) > 50 {
				versions = versions[:50]
			}
			info.Versions = versions
		}
	}
	for _, file := range chart.Files {
		if strings.EqualFold(file.Name, "README.md") {
			info.Readme = string(file.Data)
			if len(info.Readme) > 200<<10 {
				info.Readme = info.Readme[:200<<10]
			}
		}
	}
	return info, nil
}

// HelmRelease summarises a release (its latest revision).
type HelmRelease struct {
	Name        string `json:"name"`
	Namespace   string `json:"namespace"`
	Revision    int    `json:"revision"`
	Status      string `json:"status"`
	Chart       string `json:"chart"`
	Version     string `json:"version"`
	AppVersion  string `json:"appVersion,omitempty"`
	Updated     string `json:"updated,omitempty"`
	Description string `json:"description,omitempty"`
	Repo        string `json:"repo,omitempty"`
}

func summary(record *helmlite.Release) HelmRelease {
	out := HelmRelease{Name: record.Name, Namespace: record.Namespace, Revision: record.Version}
	if record.Info != nil {
		out.Status, out.Description = record.Info.Status, record.Info.Description
		if !record.Info.LastDeployed.IsZero() {
			out.Updated = record.Info.LastDeployed.UTC().Format(time.RFC3339)
		}
	}
	if record.Chart != nil && record.Chart.Metadata != nil {
		out.Chart, out.Version, out.AppVersion = record.Chart.Metadata.Name, record.Chart.Metadata.Version, record.Chart.Metadata.AppVersion
	}
	return out
}

type storedRelease struct {
	record *helmlite.Release
	source ChartRef
}

// helmRecords reads release records (all revisions) as the user.
func (s *Service) helmRecords(ctx context.Context, client *Client, as *Identity, namespace, name string) ([]storedRelease, error) {
	selector := "owner=helm"
	if name != "" {
		selector += ",name=" + name
	}
	secrets, _ := LookupResource("secrets")
	var items list
	if err := client.Do(ctx, Request{Path: secrets.Path(namespace, ""), Query: url.Values{"labelSelector": {selector}, "limit": {"1000"}}, As: as}, &items); err != nil {
		return nil, translate(err)
	}
	var out []storedRelease
	for _, item := range items.Items {
		encoded, err := base64.StdEncoding.DecodeString(str(item, "data", "release"))
		if err != nil {
			continue
		}
		record, err := helmlite.Decode(string(encoded))
		if err != nil {
			continue
		}
		stored := storedRelease{record: record}
		_ = json.Unmarshal([]byte(str(item, "metadata", "annotations", chartSourceKey)), &stored.source)
		out = append(out, stored)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].record.Version > out[j].record.Version })
	return out, nil
}

// HelmReleases lists releases (newest revision of each).
func (s *Service) HelmReleases(ctx context.Context, user hosts.User, clusterID, namespace string) ([]HelmRelease, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	if namespace != "" && !segment.MatchString(namespace) {
		return nil, ErrInvalid
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	records, err := s.helmRecords(ctx, client, s.Identity(ctx, user), namespace, "")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []HelmRelease{}
	for _, stored := range records {
		key := stored.record.Namespace + "/" + stored.record.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		item := summary(stored.record)
		item.Repo = stored.source.Repo
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Name })
	return out, nil
}

// HelmReleaseDetail is one release with its history.
type HelmReleaseDetail struct {
	HelmRelease
	Source  ChartRef      `json:"source"`
	History []HelmRelease `json:"history"`
	// Values are the user's values with secret-looking ones hidden; send
	// them back unchanged and the stored values are kept.
	Values  string      `json:"values"`
	Notes   string      `json:"notes,omitempty"`
	Objects []ObjectRef `json:"objects"`
}

// HelmReleaseInfo reads one release.
func (s *Service) HelmReleaseInfo(ctx context.Context, user hosts.User, clusterID, namespace, name string) (HelmReleaseDetail, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return HelmReleaseDetail{}, err
	}
	if !segment.MatchString(namespace) || !releaseName.MatchString(name) {
		return HelmReleaseDetail{}, ErrInvalid
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return HelmReleaseDetail{}, err
	}
	records, err := s.helmRecords(ctx, client, s.Identity(ctx, user), namespace, name)
	if err != nil {
		return HelmReleaseDetail{}, err
	}
	if len(records) == 0 {
		return HelmReleaseDetail{}, ErrNotFound
	}
	latest := records[0]
	detail := HelmReleaseDetail{HelmRelease: summary(latest.record), Source: latest.source, Objects: []ObjectRef{}}
	detail.Repo = latest.source.Repo
	for _, stored := range records {
		detail.History = append(detail.History, summary(stored.record))
	}
	if latest.record.Info != nil {
		detail.Notes = latest.record.Info.Notes
	}
	if len(latest.record.Config) > 0 {
		data, _ := yaml.Marshal(maskValues(latest.record.Config))
		detail.Values = string(data)
	}
	objects, _ := helmlite.ParseManifestText(latest.record.Manifest)
	for _, object := range objects {
		ref := refOf(object)
		if ref.Namespace == "" {
			if resource, ok := ResourceForKind(ref.APIVersion, ref.Kind); !ok || resource.Namespaced {
				ref.Namespace = namespace
			}
		}
		detail.Objects = append(detail.Objects, ref)
	}
	return detail, nil
}

var secretKey = regexp.MustCompile(`(?i)(password|passwd|secret|token|apikey|api_key|privatekey|private_key|credential|accesskey|access_key)`)

// maskValues hides values whose key looks like a secret.
func maskValues(values map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range values {
		switch typed := value.(type) {
		case map[string]any:
			out[key] = maskValues(typed)
		case string:
			if secretKey.MatchString(key) && typed != "" {
				out[key] = Hidden
			} else {
				out[key] = typed
			}
		default:
			out[key] = value
		}
	}
	return out
}

// unmaskValues puts stored values back where the edited values still carry
// the placeholder.
func unmaskValues(values, stored map[string]any, path string) error {
	for key, value := range values {
		switch typed := value.(type) {
		case map[string]any:
			inner, _ := stored[key].(map[string]any)
			if err := unmaskValues(typed, inner, path+key+"."); err != nil {
				return err
			}
		case string:
			if typed == Hidden {
				original, ok := stored[key]
				if !ok {
					return fmt.Errorf("%w: %s%s still holds the hidden-value placeholder; enter the value", ErrInvalid, path, key)
				}
				values[key] = original
			}
		}
	}
	return nil
}

// HelmInput installs or upgrades a release.
type HelmInput struct {
	Namespace string
	Release   string
	Source    HelmSource
	Values    string
	Apply     ApplyInput // Digest, Confirmed, TakeOver for the apply
}

// HelmPlanResult is the preview of a release change.
type HelmPlanResult struct {
	Plan     Plan        `json:"plan"`
	Revision int         `json:"revision"`
	Upgrade  bool        `json:"upgrade"`
	Chart    string      `json:"chart"`
	Version  string      `json:"version"`
	Notes    string      `json:"notes,omitempty"`
	Removed  []ObjectRef `json:"removed"`
	Hooks    []string    `json:"hooks,omitempty"`
	Warnings []string    `json:"warnings,omitempty"`
}

type helmBuild struct {
	cluster  Cluster
	client   *Client
	as       *Identity
	record   *helmlite.Release
	previous *helmlite.Release
	deployed *helmlite.Release
	source   ChartRef
	objects  []map[string]any
	hooks    []helmlite.Manifest // pre hooks first, then post hooks
	hookAt   map[int]helmlite.Manifest
	preEnd   int // objects[:preEnd] are set-up objects and pre hooks
	mainEnd  int // objects[preEnd:mainEnd] are the release
	removed  []map[string]any
	warnings []string
}

func (b *helmBuild) releaseKey() string { return b.record.Namespace + "/" + b.record.Name }

// Previewed builds are applied as rendered: charts that generate a
// certificate or a password render differently each time, so building again
// for the apply never matched the preview's digest. A build is kept for 15
// minutes and used once; the apply still re-checks it against the cluster.
var helmBuilds = struct {
	sync.Mutex
	items map[string]previewedBuild
}{items: map[string]previewedBuild{}}

type previewedBuild struct {
	build *helmBuild
	input string
	until time.Time
}

func helmBuildKey(user hosts.User, clusterID, digest string) string {
	return user.ID + "|" + clusterID + "|" + digest
}

func helmInputKey(input HelmInput) string {
	source, _ := json.Marshal(input.Source)
	return input.Namespace + "|" + input.Release + "|" + string(source) + "|" + input.Values
}

func rememberHelmBuild(user hosts.User, clusterID, digest string, input HelmInput, build *helmBuild) {
	helmBuilds.Lock()
	defer helmBuilds.Unlock()
	now := time.Now()
	for key, item := range helmBuilds.items {
		if now.After(item.until) {
			delete(helmBuilds.items, key)
		}
	}
	helmBuilds.items[helmBuildKey(user, clusterID, digest)] = previewedBuild{build: build, input: helmInputKey(input), until: now.Add(15 * time.Minute)}
}

func previewedHelmBuild(user hosts.User, clusterID string, input HelmInput) *helmBuild {
	if input.Apply.Digest == "" {
		return nil
	}
	helmBuilds.Lock()
	defer helmBuilds.Unlock()
	key := helmBuildKey(user, clusterID, input.Apply.Digest)
	item, ok := helmBuilds.items[key]
	if !ok || time.Now().After(item.until) || item.input != helmInputKey(input) {
		return nil
	}
	delete(helmBuilds.items, key)
	return item.build
}

// apiVersions lists the cluster's group versions for .Capabilities.
func apiVersions(ctx context.Context, client *Client) []string {
	out := []string{"v1"}
	var groups struct {
		Groups []struct {
			Versions []struct {
				GroupVersion string `json:"groupVersion"`
			} `json:"versions"`
		} `json:"groups"`
	}
	if client.Do(ctx, Request{Path: "/apis"}, &groups) == nil {
		for _, group := range groups.Groups {
			for _, version := range group.Versions {
				out = append(out, version.GroupVersion)
			}
		}
	}
	return out
}

func markRelease(object map[string]any, namespace, name string) {
	metadata, _ := object["metadata"].(map[string]any)
	annotations, _ := metadata["annotations"].(map[string]any)
	if annotations == nil {
		annotations = map[string]any{}
		metadata["annotations"] = annotations
	}
	annotations["meta.helm.sh/release-name"] = name
	annotations["meta.helm.sh/release-namespace"] = namespace
	labels, _ := metadata["labels"].(map[string]any)
	if labels == nil {
		labels = map[string]any{}
		metadata["labels"] = labels
	}
	labels["app.kubernetes.io/managed-by"] = "Helm"
}

// registerCRD makes the kind a chart's CRD defines known before it exists.
func registerCRD(crd map[string]any) {
	group := str(crd, "spec", "group")
	kind := str(crd, "spec", "names", "kind")
	plural := str(crd, "spec", "names", "plural")
	if group == "" || kind == "" || !segment.MatchString(plural) {
		return
	}
	for _, entry := range anyList(dig(crd, "spec", "versions")) {
		version := str(entry.(map[string]any), "name")
		discovered.Store(group+"/"+version+"|"+kind, Resource{Name: plural, Kind: kind, Group: group, Version: version, Namespaced: str(crd, "spec", "scope") != "Cluster", Category: "custom", Zh: kind, En: kind})
	}
}

func (s *Service) buildHelm(ctx context.Context, user hosts.User, clusterID string, input HelmInput) (*helmBuild, error) {
	if user.Role == RoleReadOnly {
		return nil, ErrDenied
	}
	if !segment.MatchString(input.Namespace) || !releaseName.MatchString(input.Release) {
		return nil, fmt.Errorf("%w: the release name must be lower-case letters, digits and dashes (at most 53)", ErrInvalid)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	as := s.Identity(ctx, user)
	build := &helmBuild{cluster: cluster, client: client, as: as, source: input.Source.ChartRef}
	records, err := s.helmRecords(ctx, client, as, input.Namespace, input.Release)
	if err != nil {
		return nil, err
	}
	revision := 1
	if len(records) > 0 {
		build.previous = records[0].record
		revision = build.previous.Version + 1
		for _, stored := range records {
			if stored.record.Info != nil && stored.record.Info.Status == helmlite.StatusDeployed {
				build.deployed = stored.record
				break
			}
		}
		if input.Source.Repo == "" && len(input.Source.Upload) == 0 {
			build.source = records[0].source // upgrade with the same chart source
			input.Source.ChartRef = build.source
		}
	}
	if input.Source.Repo == "" && len(input.Source.Upload) == 0 {
		return nil, fmt.Errorf("%w: choose a chart", ErrInvalid)
	}
	chart, version, err := s.loadChart(ctx, user, input.Source)
	if err != nil {
		return nil, err
	}
	userValues, err := helmlite.ParseValues(input.Values)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if build.previous != nil {
		if err := unmaskValues(userValues, build.previous.Config, ""); err != nil {
			return nil, err
		}
	} else if err := unmaskValues(userValues, nil, ""); err != nil {
		return nil, err
	}
	values, warnings, err := helmlite.Prepare(chart, userValues)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	build.warnings = warnings
	upgrade := build.deployed != nil
	options := helmlite.Options{
		Release:     helmlite.ReleaseInfo{Name: input.Release, Namespace: input.Namespace, Revision: revision, IsInstall: !upgrade, IsUpgrade: upgrade},
		KubeVersion: cluster.Version, APIVersions: apiVersions(ctx, client),
		Lookup: func(apiVersion, kind, namespace, name string) (map[string]any, error) {
			discoverKinds(ctx, client, []map[string]any{{"apiVersion": apiVersion, "kind": kind}})
			resource, ok := ResourceForKind(apiVersion, kind)
			if !ok {
				return nil, ErrInvalid
			}
			if !resource.Namespaced {
				namespace = ""
			}
			var out map[string]any
			err := client.Do(ctx, Request{Path: resource.Path(namespace, name), As: as}, &out)
			if IsStatus(err, 404) {
				return map[string]any{}, nil
			}
			return out, err
		},
	}
	rendered, err := helmlite.Render(chart, values, options)
	if err != nil {
		return nil, fmt.Errorf("%w: the chart cannot be rendered: %v", ErrInvalid, err)
	}
	// CRDs come first and are only created, never changed (as in Helm).
	var crds []map[string]any
	var collect func(c *helmlite.Chart)
	collect = func(c *helmlite.Chart) {
		for _, file := range c.CRDs {
			objects, err := helmlite.ParseManifestText(string(file.Data))
			if err != nil {
				build.warnings = append(build.warnings, "CRD "+file.Name+": "+err.Error())
				continue
			}
			for _, object := range objects {
				if str(object, "kind") == "CustomResourceDefinition" {
					crds = append(crds, object)
				}
			}
		}
		for _, sub := range c.Dependencies {
			collect(sub)
		}
	}
	collect(chart)
	var newCRDs []map[string]any
	for _, crd := range crds {
		registerCRD(crd)
		if current, _ := s.current(ctx, client, crd); current == nil {
			newCRDs = append(newCRDs, crd)
		}
	}
	// Kinds the chart uses must be known to find their namespacing.
	var probe []map[string]any
	for _, text := range rendered {
		if objects, err := helmlite.ParseManifestText(text); err == nil {
			probe = append(probe, objects...)
		}
	}
	discoverKinds(ctx, client, probe)
	manifests, notes, err := helmlite.Split(rendered, input.Namespace, func(apiVersion, kind string) bool {
		resource, ok := ResourceForKind(apiVersion, kind)
		return !ok || resource.Namespaced
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var regular []helmlite.Manifest
	var pre, post []helmlite.Manifest
	event := "install"
	if upgrade {
		event = "upgrade"
	}
	for _, manifest := range manifests {
		switch {
		case len(manifest.Hooks) == 0:
			regular = append(regular, manifest)
		case manifest.HasHook("pre-" + event):
			pre = append(pre, manifest)
		case manifest.HasHook("post-" + event):
			post = append(post, manifest)
		}
		// Other hooks (test, delete, rollback) are not run here.
	}
	sort.SliceStable(pre, func(i, j int) bool { return pre[i].Weight < pre[j].Weight })
	sort.SliceStable(post, func(i, j int) bool { return post[i].Weight < post[j].Weight })
	// Order: a missing namespace, new CRDs, pre hooks | the release | post hooks.
	build.hookAt = map[int]helmlite.Manifest{}
	namespaceObject := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": input.Namespace}}
	if current, _ := s.current(ctx, client, namespaceObject); current == nil {
		build.objects = append(build.objects, namespaceObject)
	}
	for _, crd := range newCRDs {
		markRelease(crd, input.Namespace, input.Release)
	}
	build.objects = append(build.objects, newCRDs...)
	for _, manifest := range pre {
		markRelease(manifest.Object, input.Namespace, input.Release)
		build.hookAt[len(build.objects)] = manifest
		build.objects = append(build.objects, manifest.Object)
	}
	build.preEnd = len(build.objects)
	for _, manifest := range regular {
		markRelease(manifest.Object, input.Namespace, input.Release)
		build.objects = append(build.objects, manifest.Object)
	}
	build.mainEnd = len(build.objects)
	for _, manifest := range post {
		markRelease(manifest.Object, input.Namespace, input.Release)
		build.hookAt[len(build.objects)] = manifest
		build.objects = append(build.objects, manifest.Object)
	}
	build.hooks = append(pre, post...)
	if len(build.objects) == 0 {
		return nil, fmt.Errorf("%w: the chart renders no objects", ErrInvalid)
	}
	// Objects of the deployed revision that the new one no longer has.
	if build.deployed != nil {
		build.removed = removedObjects(build.deployed.Manifest, build.objects, input.Namespace)
	}
	now := helmlite.Time{Time: s.now()}
	first := now
	if build.previous != nil && build.previous.Info != nil && !build.previous.Info.FirstDeployed.IsZero() {
		first = build.previous.Info.FirstDeployed
	}
	description := "Install complete"
	if upgrade {
		description = "Upgrade complete"
	}
	var hooks []*helmlite.Hook
	for _, hook := range build.hooks {
		hooks = append(hooks, &helmlite.Hook{Name: hook.Name, Kind: hook.Kind, Path: hook.Source, Manifest: hook.Text, Events: hook.Hooks, Weight: hook.Weight, DeletePolicies: hook.DeletePolicies})
	}
	chart.Metadata.Version = nonEmpty(chart.Metadata.Version, version)
	build.record = &helmlite.Release{
		Name: input.Release, Namespace: input.Namespace, Version: revision, Chart: chart, Config: userValues,
		Manifest: helmlite.ManifestText(regular), Hooks: hooks,
		Info: &helmlite.Info{FirstDeployed: first, LastDeployed: now, Status: helmlite.StatusDeployed, Description: description, Notes: notes},
	}
	return build, nil
}

// removedObjects are the objects of a manifest that next no longer has
// (unless annotated helm.sh/resource-policy: keep).
func removedObjects(manifest string, next []map[string]any, namespace string) []map[string]any {
	keep := map[string]bool{}
	for _, object := range next {
		keep[refOf(object).key()] = true
	}
	previous, _ := helmlite.ParseManifestText(manifest)
	var out []map[string]any
	for _, object := range previous {
		metadata, _ := object["metadata"].(map[string]any)
		if metadata != nil && metadata["namespace"] == nil {
			if resource, ok := ResourceForKind(str(object, "apiVersion"), str(object, "kind")); !ok || resource.Namespaced {
				metadata["namespace"] = namespace
			}
		}
		if keep[refOf(object).key()] || str(object, "metadata", "annotations", "helm.sh/resource-policy") == "keep" {
			continue
		}
		out = append(out, object)
	}
	return out
}

func (b *helmBuild) planOptions() planOptions {
	return planOptions{HelmRelease: b.releaseKey(), Max: maxHelmObjects}
}

func refs(objects []map[string]any) []ObjectRef {
	out := []ObjectRef{}
	for _, object := range objects {
		out = append(out, refOf(object))
	}
	return out
}

// HelmPlan previews an install or upgrade.
func (s *Service) HelmPlan(ctx context.Context, user hosts.User, clusterID string, input HelmInput) (HelmPlanResult, error) {
	build, err := s.buildHelm(ctx, user, clusterID, input)
	if err != nil {
		return HelmPlanResult{}, err
	}
	plan, err := s.planWith(ctx, user, clusterID, build.objects, build.planOptions())
	if err != nil {
		return HelmPlanResult{}, err
	}
	rememberHelmBuild(user, clusterID, plan.Digest, input, build)
	result := HelmPlanResult{Plan: plan, Revision: build.record.Version, Upgrade: build.deployed != nil, Chart: build.record.Chart.Metadata.Name, Version: build.record.Chart.Metadata.Version,
		Notes: build.record.Info.Notes, Removed: refs(build.removed), Warnings: build.warnings}
	for _, hook := range build.hooks {
		result.Hooks = append(result.Hooks, fmt.Sprintf("%s %s (%s)", hook.Kind, hook.Name, strings.Join(hook.Hooks, ",")))
	}
	return result, nil
}

// HelmApplyResult is what an install, upgrade or rollback did.
type HelmApplyResult struct {
	Results  []Result `json:"results"`
	Revision int      `json:"revision"`
	Notes    string   `json:"notes,omitempty"`
}

// HelmApply installs or upgrades after the preview.
func (s *Service) HelmApply(ctx context.Context, user hosts.User, clusterID string, input HelmInput) (HelmApplyResult, error) {
	build := previewedHelmBuild(user, clusterID, input)
	if build == nil {
		var err error
		if build, err = s.buildHelm(ctx, user, clusterID, input); err != nil {
			return HelmApplyResult{}, err
		}
	}
	action := "k8s.helm.install"
	if build.deployed != nil {
		action = "k8s.helm.upgrade"
	}
	return s.runHelm(ctx, user, build, input.Apply, action)
}

// runHelm writes a checked build: pre hooks (waiting for them), the
// release's objects, post hooks, removals and the release record.
func (s *Service) runHelm(ctx context.Context, user hosts.User, build *helmBuild, confirmed ApplyInput, action string) (HelmApplyResult, error) {
	plan, err := s.planWith(ctx, user, build.cluster.ID, build.objects, build.planOptions())
	if err != nil {
		return HelmApplyResult{}, err
	}
	input := ApplyInput{Objects: build.objects, Digest: confirmed.Digest, Confirmed: confirmed.Confirmed, TakeOver: confirmed.TakeOver, Action: action, HelmRelease: build.releaseKey(), MaxObjects: maxHelmObjects}
	if input.Digest == "" {
		return HelmApplyResult{}, fmt.Errorf("%w: preview the change first", ErrInvalid)
	}
	if err := checkApply(plan, input); err != nil {
		return HelmApplyResult{}, err
	}
	out := HelmApplyResult{Revision: build.record.Version, Notes: build.record.Info.Notes}
	fail := func(err error) (HelmApplyResult, error) {
		build.record.Info.Status, build.record.Info.Description = helmlite.StatusFailed, "Failed: "+err.Error()
		_ = s.saveRecord(ctx, build, false)
		return out, err
	}
	runHooks := func(from, to int) error {
		for index := from; index < to; index++ {
			if hook, ok := build.hookAt[index]; ok {
				if err := s.runHook(ctx, user, build, plan, input, index, hook, &out); err != nil {
					return err
				}
				continue
			}
			results, err := s.write(ctx, user, build.cluster, build.client, plan, input, index, index+1)
			out.Results = append(out.Results, results...)
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := runHooks(0, build.preEnd); err != nil {
		return fail(err)
	}
	results, err := s.write(ctx, user, build.cluster, build.client, plan, input, build.preEnd, build.mainEnd)
	out.Results = append(out.Results, results...)
	if err != nil {
		return fail(err)
	}
	if err := runHooks(build.mainEnd, len(build.objects)); err != nil {
		return fail(err)
	}
	for index := len(build.removed) - 1; index >= 0; index-- {
		object := build.removed[index]
		resource, namespace, name, err := locate(object)
		if err != nil {
			continue
		}
		err = build.client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(namespace, name), Query: url.Values{"propagationPolicy": {"Background"}}, As: build.as}, nil)
		result := Result{Kind: resource.Kind, Namespace: namespace, Name: name, Action: "delete"}
		if err != nil && !IsStatus(err, 404) {
			result.Error = translate(err).Error()
		}
		out.Results = append(out.Results, result)
		s.audit(ctx, user, action, build.cluster, map[bool]string{true: "success", false: "failed"}[result.Error == ""], fmt.Sprintf("delete %s/%s %s (no longer in the chart)", namespace, name, resource.Kind))
	}
	if err := s.saveRecord(ctx, build, true); err != nil {
		return out, fmt.Errorf("the objects were written, but the release record was not: %w", err)
	}
	s.audit(ctx, user, action, build.cluster, "success", fmt.Sprintf("%s revision %d (%s %s)", build.releaseKey(), build.record.Version, build.record.Chart.Metadata.Name, build.record.Chart.Metadata.Version))
	return out, nil
}

// runHook applies one hook object and waits for a Job or Pod to finish.
func (s *Service) runHook(ctx context.Context, user hosts.User, build *helmBuild, plan Plan, input ApplyInput, index int, hook helmlite.Manifest, out *HelmApplyResult) error {
	resource, namespace, name, err := locate(build.objects[index])
	if err != nil {
		return err
	}
	path := resource.Path(namespace, name)
	has := func(policy string) bool {
		for _, item := range hook.DeletePolicies {
			if item == policy {
				return true
			}
		}
		return false
	}
	if has("before-hook-creation") {
		_ = build.client.Do(ctx, Request{Method: "DELETE", Path: path, Query: url.Values{"propagationPolicy": {"Background"}}, As: build.as}, nil)
		_ = waitFor(ctx, time.Minute, func() (bool, error) {
			return IsStatus(build.client.Do(ctx, Request{Path: path, As: build.as}, nil), 404), nil
		}, "the previous hook object was not removed")
	}
	results, err := s.write(ctx, user, build.cluster, build.client, plan, input, index, index+1)
	out.Results = append(out.Results, results...)
	if err != nil {
		return err
	}
	if resource.Kind == "Job" || resource.Kind == "Pod" {
		err = waitFor(ctx, 5*time.Minute, func() (bool, error) {
			var object map[string]any
			if err := build.client.Do(ctx, Request{Path: path, As: build.as}, &object); err != nil {
				return false, nil
			}
			if resource.Kind == "Pod" {
				switch str(object, "status", "phase") {
				case "Succeeded":
					return true, nil
				case "Failed":
					return false, fmt.Errorf("hook pod %s failed", name)
				}
				return false, nil
			}
			if intOf(dig(object, "status", "succeeded"), 0) > 0 {
				return true, nil
			}
			for _, entry := range anyList(dig(object, "status", "conditions")) {
				condition, _ := entry.(map[string]any)
				if str(condition, "type") == "Failed" && str(condition, "status") == "True" {
					return false, fmt.Errorf("hook job %s failed: %s", name, str(condition, "message"))
				}
			}
			return false, nil
		}, "hook "+name+" did not finish in 5 minutes")
		if err != nil {
			if has("hook-failed") {
				_ = build.client.Do(ctx, Request{Method: "DELETE", Path: path, Query: url.Values{"propagationPolicy": {"Background"}}, As: build.as}, nil)
			}
			return err
		}
	}
	if has("hook-succeeded") {
		_ = build.client.Do(ctx, Request{Method: "DELETE", Path: path, Query: url.Values{"propagationPolicy": {"Background"}}, As: build.as}, nil)
	}
	return nil
}

// saveRecord writes the new revision's record and, when it deployed, marks
// the previously deployed one superseded.
func (s *Service) saveRecord(ctx context.Context, build *helmBuild, deployed bool) error {
	secret, err := helmlite.Secret(build.record)
	if err != nil {
		return err
	}
	if build.source.Repo != "" {
		source, _ := json.Marshal(build.source)
		secret["metadata"].(map[string]any)["annotations"] = map[string]any{chartSourceKey: string(source)}
	}
	if _, err := applyObject(ctx, build.client, build.as, secret, false, true); err != nil {
		return translate(err)
	}
	if deployed && build.deployed != nil && build.deployed.Version != build.record.Version {
		build.deployed.Info.Status = helmlite.StatusSuperseded
		old, err := helmlite.Secret(build.deployed)
		if err != nil {
			return err
		}
		secrets, _ := LookupResource("secrets")
		var current map[string]any
		if build.client.Do(ctx, Request{Path: secrets.Path(build.deployed.Namespace, helmlite.SecretName(build.deployed.Name, build.deployed.Version)), As: build.as}, &current) == nil {
			// Keep its annotations (the chart source).
			if notes := dig(current, "metadata", "annotations"); notes != nil {
				old["metadata"].(map[string]any)["annotations"] = notes
			}
		}
		if _, err := applyObject(ctx, build.client, build.as, old, false, true); err != nil {
			return translate(err)
		}
	}
	return nil
}

// HelmRollbackInput rolls a release back to an earlier revision.
type HelmRollbackInput struct {
	Namespace string
	Release   string
	Revision  int
	Apply     ApplyInput
}

func (s *Service) buildRollback(ctx context.Context, user hosts.User, clusterID string, input HelmRollbackInput) (*helmBuild, error) {
	if user.Role == RoleReadOnly {
		return nil, ErrDenied
	}
	if !segment.MatchString(input.Namespace) || !releaseName.MatchString(input.Release) || input.Revision < 1 {
		return nil, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	as := s.Identity(ctx, user)
	records, err := s.helmRecords(ctx, client, as, input.Namespace, input.Release)
	if err != nil {
		return nil, err
	}
	var target *helmlite.Release
	build := &helmBuild{cluster: cluster, client: client, as: as}
	for _, stored := range records {
		if stored.record.Version == input.Revision {
			target = stored.record
			build.source = stored.source
		}
		if build.deployed == nil && stored.record.Info != nil && stored.record.Info.Status == helmlite.StatusDeployed {
			build.deployed = stored.record
		}
	}
	if target == nil || len(records) == 0 {
		return nil, ErrNotFound
	}
	build.previous = records[0].record
	objects, err := helmlite.ParseManifestText(target.Manifest)
	if err != nil || len(objects) == 0 {
		return nil, fmt.Errorf("%w: revision %d has no objects to restore", ErrInvalid, input.Revision)
	}
	discoverKinds(ctx, client, objects)
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]any)
		if metadata != nil && metadata["namespace"] == nil {
			if resource, ok := ResourceForKind(str(object, "apiVersion"), str(object, "kind")); !ok || resource.Namespaced {
				metadata["namespace"] = input.Namespace
			}
		}
		markRelease(object, input.Namespace, input.Release)
	}
	build.objects, build.mainEnd = objects, len(objects)
	if build.deployed != nil {
		build.removed = removedObjects(build.deployed.Manifest, objects, input.Namespace)
	}
	now := helmlite.Time{Time: s.now()}
	record := *target
	info := *target.Info
	info.LastDeployed, info.Status, info.Description = now, helmlite.StatusDeployed, fmt.Sprintf("Rollback to %d", input.Revision)
	record.Info, record.Version = &info, build.previous.Version+1
	build.record = &record
	return build, nil
}

// HelmRollbackPlan previews a rollback.
func (s *Service) HelmRollbackPlan(ctx context.Context, user hosts.User, clusterID string, input HelmRollbackInput) (HelmPlanResult, error) {
	build, err := s.buildRollback(ctx, user, clusterID, input)
	if err != nil {
		return HelmPlanResult{}, err
	}
	plan, err := s.planWith(ctx, user, clusterID, build.objects, build.planOptions())
	if err != nil {
		return HelmPlanResult{}, err
	}
	return HelmPlanResult{Plan: plan, Revision: build.record.Version, Upgrade: true, Chart: build.record.Chart.Metadata.Name, Version: build.record.Chart.Metadata.Version, Removed: refs(build.removed)}, nil
}

// HelmRollback rolls back after the preview.
func (s *Service) HelmRollback(ctx context.Context, user hosts.User, clusterID string, input HelmRollbackInput) (HelmApplyResult, error) {
	build, err := s.buildRollback(ctx, user, clusterID, input)
	if err != nil {
		return HelmApplyResult{}, err
	}
	return s.runHelm(ctx, user, build, input.Apply, "k8s.helm.rollback")
}

// HelmUninstall deletes a release's objects and its records. The caller
// repeats the release name to confirm.
func (s *Service) HelmUninstall(ctx context.Context, user hosts.User, clusterID, namespace, name, confirmName string) ([]Result, error) {
	if user.Role == RoleReadOnly {
		return nil, ErrDenied
	}
	if !segment.MatchString(namespace) || !releaseName.MatchString(name) || confirmName != name {
		return nil, fmt.Errorf("%w: type the release name to confirm", ErrInvalid)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	as := s.Identity(ctx, user)
	records, err := s.helmRecords(ctx, client, as, namespace, name)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	var objects []map[string]any
	for _, stored := range records {
		if stored.record.Info != nil && stored.record.Info.Status == helmlite.StatusDeployed {
			objects, _ = helmlite.ParseManifestText(stored.record.Manifest)
			break
		}
	}
	if objects == nil {
		objects, _ = helmlite.ParseManifestText(records[0].record.Manifest)
	}
	discoverKinds(ctx, client, objects)
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]any)
		if metadata != nil && metadata["namespace"] == nil {
			if resource, ok := ResourceForKind(str(object, "apiVersion"), str(object, "kind")); !ok || resource.Namespaced {
				metadata["namespace"] = namespace
			}
		}
		markRelease(object, namespace, name)
	}
	policy := s.PolicyFor(ctx, user, cluster, client)
	policy.HelmRelease = namespace + "/" + name
	if len(objects) > 0 {
		if decision := Evaluate(policy, objects); !decision.Allowed {
			return nil, fmt.Errorf("%w: %s", ErrDenied, decision.Denials[0].En)
		}
	}
	var results []Result
	for index := len(objects) - 1; index >= 0; index-- {
		object := objects[index]
		if str(object, "metadata", "annotations", "helm.sh/resource-policy") == "keep" {
			continue
		}
		resource, objectNamespace, objectName, err := locate(object)
		if err != nil {
			continue
		}
		err = client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(objectNamespace, objectName), Query: url.Values{"propagationPolicy": {"Background"}}, As: as}, nil)
		result := Result{Kind: resource.Kind, Namespace: objectNamespace, Name: objectName, Action: "delete"}
		if err != nil && !IsStatus(err, 404) {
			result.Error = translate(err).Error()
		}
		results = append(results, result)
	}
	secrets, _ := LookupResource("secrets")
	for _, stored := range records {
		_ = client.Do(ctx, Request{Method: "DELETE", Path: secrets.Path(namespace, helmlite.SecretName(name, stored.record.Version)), As: as}, nil)
	}
	failed := 0
	for _, result := range results {
		if result.Error != "" {
			failed++
		}
	}
	outcome := "success"
	if failed > 0 {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.helm.uninstall", cluster, outcome, fmt.Sprintf("%s/%s: %d objects deleted, %d failed", namespace, name, len(results)-failed, failed))
	return results, nil
}
