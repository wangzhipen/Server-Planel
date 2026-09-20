package software

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type BlueprintStatus string

const (
	BlueprintInstallable BlueprintStatus = "INSTALLABLE"
	BlueprintCatalogOnly BlueprintStatus = "CATALOG_ONLY"
	BlueprintBlocked     BlueprintStatus = "BLOCKED"
	BlueprintUnsupported BlueprintStatus = "UNSUPPORTED"
)

type Blueprint struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	Kind           string               `json:"kind"`
	Version        string               `json:"version"`
	Status         BlueprintStatus      `json:"status"`
	Components     []string             `json:"components"`
	Dependencies   []string             `json:"dependencies"`
	Requirements   []string             `json:"requirements"`
	Offline        bool                 `json:"offline"`
	Manifest       map[string]any       `json:"manifest"`
	Variables      []BlueprintVariable  `json:"variables,omitempty"`
	ComponentSpecs []BlueprintComponent `json:"componentSpecs,omitempty"`
}

type BlueprintVariable struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Default  string `json:"default,omitempty"`
	Pattern  string `json:"pattern,omitempty"`
}

type BlueprintComponent struct {
	ID        string   `json:"id"`
	Version   string   `json:"version,omitempty"`
	Required  bool     `json:"required"`
	DependsOn []string `json:"dependsOn,omitempty"`
}

var blueprints = []Blueprint{
	{ID: "lnmp", Name: "LNMP", Kind: "web_stack", Version: "stable", Status: BlueprintInstallable, Components: []string{"nginx", "php", "mysql"}, Requirements: []string{"linux", "systemd"}, Manifest: map[string]any{"healthChecks": []string{"service.active", "http"}}},
	{ID: "lamp", Name: "LAMP", Kind: "web_stack", Version: "stable", Status: BlueprintInstallable, Components: []string{"apache", "php", "mysql"}, Requirements: []string{"linux", "systemd"}, Manifest: map[string]any{"healthChecks": []string{"service.active", "http"}}},
	{ID: "kubernetes-single-1.30.1", Name: "Kubernetes 单节点", Kind: "kubernetes", Version: "1.30.1", Status: BlueprintCatalogOnly, Components: []string{"kubelet", "kubeadm", "kubectl", "containerd"}, Dependencies: []string{"containerd"}, Requirements: []string{"linux", "systemd", "2 CPU", "2GB RAM", "swap disabled"}, Offline: true, Manifest: map[string]any{"goldenAcceptance": true, "delivery": "offline-artifact"}},
	{ID: "wordpress-standalone", Name: "WordPress 单机", Kind: "wordpress", Version: "1.0", Status: BlueprintCatalogOnly, Components: []string{"nginx", "php", "mariadb", "wordpress"}, Requirements: []string{"linux", "systemd", "database"}, Variables: []BlueprintVariable{{Name: "domain", Type: "string", Required: true, Pattern: `^[A-Za-z0-9.-]+$`}, {Name: "adminEmail", Type: "string", Required: true}}, Manifest: map[string]any{"healthChecks": []string{"http", "php", "database"}}},
	{ID: "cicd-basic", Name: "CI/CD 基础环境", Kind: "cicd", Version: "1.0", Status: BlueprintCatalogOnly, Components: []string{"git", "docker", "jenkins"}, Requirements: []string{"linux", "container-runtime"}, Manifest: map[string]any{"healthChecks": []string{"runtime", "web"}}},
	{ID: "microservice-basic", Name: "微服务基础环境", Kind: "microservice", Version: "1.0", Status: BlueprintCatalogOnly, Components: []string{"docker", "nginx", "postgresql", "redis"}, Requirements: []string{"linux", "container-runtime"}, Offline: true, Manifest: map[string]any{"healthChecks": []string{"proxy", "database", "cache"}}},
}

func ListBlueprints() []Blueprint {
	result := make([]Blueprint, len(blueprints))
	copy(result, blueprints)
	for i := range result {
		result[i].Components = append([]string(nil), result[i].Components...)
		result[i].Dependencies = append([]string(nil), result[i].Dependencies...)
		result[i].Requirements = append([]string(nil), result[i].Requirements...)
		result[i].Variables = append([]BlueprintVariable(nil), result[i].Variables...)
		result[i].ComponentSpecs = append([]BlueprintComponent(nil), result[i].ComponentSpecs...)
	}
	return result
}

func GetBlueprint(id, version string) (Blueprint, bool) {
	id, version = strings.TrimSpace(id), strings.TrimSpace(version)
	for _, item := range blueprints {
		if item.ID == id && (version == "" || item.Version == version) {
			return item, true
		}
	}
	return Blueprint{}, false
}

var ErrBlueprintUnavailable = errors.New("blueprint is not executable")

type KubernetesRuntimePlan struct {
	Version    string           `json:"version"`
	Runtime    string           `json:"runtime"`
	CNI        string           `json:"cni"`
	Components []string         `json:"components"`
	OCIImages  []string         `json:"ociImages"`
	Artifacts  []ArtifactRecord `json:"artifacts"`
	Status     Availability     `json:"status"`
	Reason     string           `json:"reason,omitempty"`
}

// KubernetesPlanFor deliberately returns CATALOG_ONLY until the versioned
// packages, OCI image bundle, CNI and node-ready verifier are registered.
func KubernetesPlanFor(version string) (KubernetesRuntimePlan, error) {
	if strings.TrimSpace(version) == "" {
		version = "1.30.1"
	}
	blueprint, ok := GetBlueprint("kubernetes-single-1.30.1", version)
	if !ok {
		return KubernetesRuntimePlan{}, ErrInvalidVersion
	}
	return KubernetesRuntimePlan{Version: blueprint.Version, Runtime: "containerd", CNI: "versioned-cni", Components: append([]string(nil), blueprint.Components...), OCIImages: []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler", "kube-proxy", "pause", "coredns"}, Status: AvailabilityCatalogOnly, Reason: "offline packages, OCI images and Node Ready verification are not registered"}, nil
}

// ResolveBlueprint returns a deterministic component order and refuses to
// turn a catalog-only entry into a fake successful deployment.
func ResolveBlueprint(id, version string) (Blueprint, []string, error) {
	blueprint, ok := GetBlueprint(id, version)
	if !ok {
		return Blueprint{}, nil, ErrUnsupportedSoftware
	}
	if blueprint.Status != BlueprintInstallable {
		return blueprint, nil, ErrBlueprintUnavailable
	}
	components := append([]string(nil), blueprint.Components...)
	sort.Strings(components)
	return blueprint, components, nil
}

func ValidateBlueprintVariables(blueprint Blueprint, values map[string]string) error {
	for _, variable := range blueprint.Variables {
		value := strings.TrimSpace(values[variable.Name])
		if value == "" {
			value = strings.TrimSpace(variable.Default)
		}
		if variable.Required && value == "" {
			return fmt.Errorf("blueprint variable %s is required", variable.Name)
		}
		if variable.Pattern != "" && value != "" {
			matched, err := regexp.MatchString(variable.Pattern, value)
			if err != nil || !matched {
				return fmt.Errorf("blueprint variable %s is invalid", variable.Name)
			}
		}
	}
	return nil
}
