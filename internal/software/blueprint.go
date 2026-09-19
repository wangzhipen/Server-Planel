package software

import (
	"errors"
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
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	Version      string          `json:"version"`
	Status       BlueprintStatus `json:"status"`
	Components   []string        `json:"components"`
	Dependencies []string        `json:"dependencies"`
	Requirements []string        `json:"requirements"`
	Offline      bool            `json:"offline"`
	Manifest     map[string]any  `json:"manifest"`
}

var blueprints = []Blueprint{
	{ID: "lnmp", Name: "LNMP", Kind: "web_stack", Version: "stable", Status: BlueprintInstallable, Components: []string{"nginx", "php", "mysql"}, Requirements: []string{"linux", "systemd"}, Manifest: map[string]any{"healthChecks": []string{"service.active", "http"}}},
	{ID: "lamp", Name: "LAMP", Kind: "web_stack", Version: "stable", Status: BlueprintInstallable, Components: []string{"apache", "php", "mysql"}, Requirements: []string{"linux", "systemd"}, Manifest: map[string]any{"healthChecks": []string{"service.active", "http"}}},
	{ID: "kubernetes-single-1.30.1", Name: "Kubernetes 单节点", Kind: "kubernetes", Version: "1.30.1", Status: BlueprintCatalogOnly, Components: []string{"kubelet", "kubeadm", "kubectl", "containerd"}, Dependencies: []string{"containerd"}, Requirements: []string{"linux", "systemd", "2 CPU", "2GB RAM", "swap disabled"}, Offline: true, Manifest: map[string]any{"goldenAcceptance": true, "delivery": "offline-artifact"}},
}

func ListBlueprints() []Blueprint {
	result := make([]Blueprint, len(blueprints))
	copy(result, blueprints)
	for i := range result {
		result[i].Components = append([]string(nil), result[i].Components...)
		result[i].Dependencies = append([]string(nil), result[i].Dependencies...)
		result[i].Requirements = append([]string(nil), result[i].Requirements...)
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
