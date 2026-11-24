package k8s

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Environment promotion (design KB5): compares the same application across
// two namespaces or clusters (e.g., dev -> prod), shows container image and
// config-key diffs without exposing secret values, and promotes ONLY container
// images to the target workload so production ConfigMaps, Secrets, and
// replicas remain untouched.

type PromotionInput struct {
	SourceClusterID string   `json:"sourceClusterId"`
	SourceNamespace string   `json:"sourceNamespace"`
	TargetClusterID string   `json:"targetClusterId"`
	TargetNamespace string   `json:"targetNamespace"`
	Kind            string   `json:"kind"` // Deployment | StatefulSet | DaemonSet
	SourceName      string   `json:"sourceName"`
	TargetName      string   `json:"targetName,omitempty"`
	Digest          string   `json:"digest,omitempty"`
	Confirmed       []string `json:"confirmed,omitempty"`
	TakeOver        bool     `json:"takeOver,omitempty"`
}

type PromotionContainerDiff struct {
	Container   string `json:"container"`
	SourceImage string `json:"sourceImage"`
	TargetImage string `json:"targetImage"`
	Changed     bool   `json:"changed"`
}

type PromotionDiff struct {
	Kind              string                   `json:"kind"`
	SourceClusterID   string                   `json:"sourceClusterId"`
	SourceNamespace   string                   `json:"sourceNamespace"`
	SourceName        string                   `json:"sourceName"`
	TargetClusterID   string                   `json:"targetClusterId"`
	TargetNamespace   string                   `json:"targetNamespace"`
	TargetName        string                   `json:"targetName"`
	SourceReplicas    int                      `json:"sourceReplicas"`
	TargetReplicas    int                      `json:"targetReplicas"`
	Containers        []PromotionContainerDiff `json:"containers"`
	ChangedContainers int                      `json:"changedContainers"`
	ConfigDiffNotes   []string                 `json:"configDiffNotes"`
	EnvKeysOnlySource []string                 `json:"envKeysOnlySource,omitempty"`
	EnvKeysOnlyTarget []string                 `json:"envKeysOnlyTarget,omitempty"`
}

func (s *Service) readWorkloadForPromotion(ctx context.Context, user hosts.User, clusterID, ns, kind, name string) (map[string]any, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	resource := workloadAPIResource(kind)
	if resource == "" {
		return nil, fmt.Errorf("%w: unsupported workload kind %q", ErrInvalid, kind)
	}
	var obj map[string]any
	if err := client.Do(ctx, Request{
		Path: "/apis/apps/v1/namespaces/" + url.PathEscape(ns) + "/" + resource + "/" + url.PathEscape(name),
		As:   s.Identity(ctx, user),
	}, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func workloadAPIResource(kind string) string {
	switch strings.TrimSpace(kind) {
	case "Deployment":
		return "deployments"
	case "StatefulSet":
		return "statefulsets"
	case "DaemonSet":
		return "daemonsets"
	default:
		return ""
	}
}

func normalizePromotionInput(input PromotionInput) (PromotionInput, error) {
	input.SourceClusterID = strings.TrimSpace(input.SourceClusterID)
	input.TargetClusterID = strings.TrimSpace(input.TargetClusterID)
	if input.TargetClusterID == "" {
		input.TargetClusterID = input.SourceClusterID
	}
	input.SourceNamespace = strings.TrimSpace(input.SourceNamespace)
	input.TargetNamespace = strings.TrimSpace(input.TargetNamespace)
	input.Kind = strings.TrimSpace(input.Kind)
	if input.Kind == "" {
		input.Kind = "Deployment"
	}
	input.SourceName = strings.TrimSpace(input.SourceName)
	input.TargetName = strings.TrimSpace(input.TargetName)
	if input.TargetName == "" {
		input.TargetName = input.SourceName
	}
	if input.SourceClusterID == "" || !segment.MatchString(input.SourceNamespace) || !segment.MatchString(input.TargetNamespace) || !segment.MatchString(input.SourceName) || !segment.MatchString(input.TargetName) {
		return PromotionInput{}, fmt.Errorf("%w: source/target cluster, namespace and workload name are required", ErrInvalid)
	}
	if workloadAPIResource(input.Kind) == "" {
		return PromotionInput{}, fmt.Errorf("%w: unsupported kind %q", ErrInvalid, input.Kind)
	}
	if input.SourceClusterID == input.TargetClusterID && input.SourceNamespace == input.TargetNamespace && input.SourceName == input.TargetName {
		return PromotionInput{}, fmt.Errorf("%w: source and target workload must differ", ErrInvalid)
	}
	return input, nil
}

// ComparePromotion compares source and target workloads across environments.
func (s *Service) ComparePromotion(ctx context.Context, user hosts.User, raw PromotionInput) (PromotionDiff, error) {
	input, err := normalizePromotionInput(raw)
	if err != nil {
		return PromotionDiff{}, err
	}
	src, err := s.readWorkloadForPromotion(ctx, user, input.SourceClusterID, input.SourceNamespace, input.Kind, input.SourceName)
	if err != nil {
		return PromotionDiff{}, err
	}
	dst, err := s.readWorkloadForPromotion(ctx, user, input.TargetClusterID, input.TargetNamespace, input.Kind, input.TargetName)
	if err != nil {
		return PromotionDiff{}, err
	}
	return buildPromotionDiff(input, src, dst), nil
}

func buildPromotionDiff(input PromotionInput, src, dst map[string]any) PromotionDiff {
	diff := PromotionDiff{
		Kind:            input.Kind,
		SourceClusterID: input.SourceClusterID,
		SourceNamespace: input.SourceNamespace,
		SourceName:      input.SourceName,
		TargetClusterID: input.TargetClusterID,
		TargetNamespace: input.TargetNamespace,
		TargetName:      input.TargetName,
		SourceReplicas:  workloadReplicas(src, input.Kind),
		TargetReplicas:  workloadReplicas(dst, input.Kind),
		Containers:      []PromotionContainerDiff{},
		ConfigDiffNotes: []string{},
	}

	srcImages := map[string]string{}
	srcEnvKeys := map[string]bool{}
	for _, rawC := range anyList(dig(src, "spec", "template", "spec", "containers")) {
		c := mapOf(rawC)
		name := str(c, "name")
		srcImages[name] = str(c, "image")
		for _, rawE := range anyList(c["env"]) {
			if k := str(mapOf(rawE), "name"); k != "" {
				srcEnvKeys[name+":"+k] = true
			}
		}
	}
	dstEnvKeys := map[string]bool{}
	for _, rawC := range anyList(dig(dst, "spec", "template", "spec", "containers")) {
		c := mapOf(rawC)
		name := str(c, "name")
		dstImg := str(c, "image")
		srcImg := srcImages[name]
		changed := srcImg != "" && srcImg != dstImg
		if changed {
			diff.ChangedContainers++
		}
		diff.Containers = append(diff.Containers, PromotionContainerDiff{
			Container:   name,
			SourceImage: srcImg,
			TargetImage: dstImg,
			Changed:     changed,
		})
		for _, rawE := range anyList(c["env"]) {
			if k := str(mapOf(rawE), "name"); k != "" {
				dstEnvKeys[name+":"+k] = true
			}
		}
	}

	for k := range srcEnvKeys {
		if !dstEnvKeys[k] {
			diff.EnvKeysOnlySource = append(diff.EnvKeysOnlySource, k)
		}
	}
	for k := range dstEnvKeys {
		if !srcEnvKeys[k] {
			diff.EnvKeysOnlyTarget = append(diff.EnvKeysOnlyTarget, k)
		}
	}
	sort.Strings(diff.EnvKeysOnlySource)
	sort.Strings(diff.EnvKeysOnlyTarget)
	if len(diff.EnvKeysOnlySource) > 0 {
		diff.ConfigDiffNotes = append(diff.ConfigDiffNotes, fmt.Sprintf("源环境多出 %d 个环境变量键（晋级不会自动覆盖目标配置，请按需同步）", len(diff.EnvKeysOnlySource)))
	}
	if diff.SourceReplicas != diff.TargetReplicas {
		diff.ConfigDiffNotes = append(diff.ConfigDiffNotes, fmt.Sprintf("副本数保持目标环境设置（目标 %d，源 %d）", diff.TargetReplicas, diff.SourceReplicas))
	}
	return diff
}

func promotionPatchObject(diff PromotionDiff) (map[string]any, error) {
	var containers []any
	for _, c := range diff.Containers {
		if c.Changed && c.SourceImage != "" {
			containers = append(containers, map[string]any{
				"name":  c.Container,
				"image": c.SourceImage,
			})
		}
	}
	if len(containers) == 0 {
		return nil, fmt.Errorf("%w: target workload already runs the same container images", ErrInvalid)
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       diff.Kind,
		"metadata":   map[string]any{"name": diff.TargetName, "namespace": diff.TargetNamespace},
		"spec": map[string]any{
			"template": map[string]any{
				"spec": map[string]any{
					"containers": containers,
				},
			},
		},
	}, nil
}

// PlanPromotion previews promoting container images from source to target
// without altering target ConfigMaps, Secrets, or replicas.
func (s *Service) PlanPromotion(ctx context.Context, user hosts.User, raw PromotionInput) (PromotionDiff, Plan, []map[string]any, error) {
	diff, err := s.ComparePromotion(ctx, user, raw)
	if err != nil {
		return PromotionDiff{}, Plan{}, nil, err
	}
	obj, err := promotionPatchObject(diff)
	if err != nil {
		return diff, Plan{}, nil, err
	}
	objects := []map[string]any{obj}
	plan, err := s.Plan(ctx, user, diff.TargetClusterID, objects)
	return diff, plan, objects, err
}

// ApplyPromotion applies a confirmed image-only promotion via Strategic Merge Patch.
func (s *Service) ApplyPromotion(ctx context.Context, user hosts.User, raw PromotionInput) ([]Result, error) {
	diff, err := s.ComparePromotion(ctx, user, raw)
	if err != nil {
		return nil, err
	}
	obj, err := promotionPatchObject(diff)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, user, diff.TargetClusterID, ApplyInput{
		Objects:   []map[string]any{obj},
		Digest:    raw.Digest,
		Confirmed: raw.Confirmed,
		TakeOver:  raw.TakeOver,
		Action:    "k8s.promote",
		Merge:     true,
	})
}
