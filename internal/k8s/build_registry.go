package k8s

import (
	"context"
	"fmt"
	"net/url"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The optional in-cluster registry (design KA2 / decision 3): off by
// default; an administrator installs it for clusters without a registry of
// their own. It is the plain Distribution registry, reachable on every node
// at localhost:30500 (containerd pulls from localhost over plain HTTP).

const registryName = "sp-registry"

var imageRegistry = monitorImage{"docker.io", "library/registry:2.8.3"}

// RegistryFootprint is what the registry takes, shown before installing.
const (
	registryStorage  = "10Gi"
	registryMemoryMB = 128
)

// RegistryStatus is the optional registry's state.
type RegistryStatus struct {
	// State: missing | installing | ready | broken.
	State   string `json:"state"`
	Address string `json:"address"`
	// Storage is the volume ("" when it keeps images on the pod: no default
	// storage class, so they go with the pod).
	Storage  string `json:"storage,omitempty"`
	MemoryMB int    `json:"memoryMb"`
	Problem  string `json:"problem,omitempty"`
}

func (s *Service) registryStatus(ctx context.Context, client *Client) RegistryStatus {
	status := RegistryStatus{State: "missing", Address: fmt.Sprintf("localhost:%d", RegistryNodePort), MemoryMB: registryMemoryMB}
	var deployment map[string]any
	if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + BuildNamespace + "/deployments/" + registryName}, &deployment); err != nil {
		return status
	}
	var claim map[string]any
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + BuildNamespace + "/persistentvolumeclaims/" + registryName}, &claim) == nil {
		status.Storage = str(claim, "spec", "resources", "requests", "storage")
	}
	if intOf(dig(deployment, "status", "availableReplicas"), 0) >= 1 {
		status.State = "ready"
		return status
	}
	status.State = "installing"
	var pods list
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + BuildNamespace + "/pods", Query: url.Values{"labelSelector": {"app=" + registryName}}}, &pods) == nil {
		for _, diagnosis := range Diagnose(map[string]any{"kind": "Deployment"}, pods.Items, nil) {
			status.State, status.Problem = "broken", diagnosis.Zh
			break
		}
	}
	return status
}

// registryObjects are the registry's objects; persistent keeps images on a
// claim of the default storage class.
func registryObjects(persistent bool, mirror int) []map[string]any {
	labels := map[string]any{"app.kubernetes.io/managed-by": "server-panel", "app": registryName}
	meta := func() map[string]any {
		return map[string]any{"name": registryName, "namespace": BuildNamespace, "labels": labels}
	}
	volume := map[string]any{"name": "data", "emptyDir": map[string]any{}}
	objects := []map[string]any{buildNamespaceObject()}
	if persistent {
		volume = map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": registryName}}
		objects = append(objects, map[string]any{
			"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": meta(),
			"spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": registryStorage}}},
		})
	}
	objects = append(objects,
		map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment", "metadata": meta(),
			"spec": map[string]any{
				"replicas": 1, "strategy": map[string]any{"type": "Recreate"},
				"selector": map[string]any{"matchLabels": map[string]any{"app": registryName}},
				"template": map[string]any{
					"metadata": map[string]any{"labels": labels},
					"spec": map[string]any{
						"automountServiceAccountToken": false,
						"containers": []any{map[string]any{
							"name": "registry", "image": imageRegistry.at(mirror),
							"env":             []any{map[string]any{"name": "REGISTRY_STORAGE_DELETE_ENABLED", "value": "true"}},
							"ports":           []any{map[string]any{"containerPort": 5000, "name": "http"}},
							"volumeMounts":    []any{map[string]any{"name": "data", "mountPath": "/var/lib/registry"}},
							"readinessProbe":  map[string]any{"httpGet": map[string]any{"path": "/v2/", "port": 5000}, "periodSeconds": 10},
							"resources":       map[string]any{"limits": map[string]any{"memory": fmt.Sprintf("%dMi", registryMemoryMB*2)}, "requests": map[string]any{"cpu": "50m", "memory": fmt.Sprintf("%dMi", registryMemoryMB)}},
							"securityContext": map[string]any{"allowPrivilegeEscalation": false},
						}},
						"volumes": []any{volume},
					},
				},
			},
		},
		map[string]any{
			"apiVersion": "v1", "kind": "Service", "metadata": meta(),
			"spec": map[string]any{
				"type": "NodePort", "selector": map[string]any{"app": registryName},
				"ports": []any{map[string]any{"name": "http", "port": 5000, "targetPort": 5000, "nodePort": RegistryNodePort}},
			},
		},
	)
	return objects
}

// SetRegistry installs (true) or removes (false) the in-cluster registry.
// Removing it deletes the images it holds.
func (s *Service) SetRegistry(ctx context.Context, user hosts.User, clusterID string, install bool) (RegistryStatus, error) {
	cluster, client, err := s.adminCluster(ctx, user, clusterID)
	if err != nil {
		return RegistryStatus{}, err
	}
	settings := s.Store.buildSettings(ctx, clusterID)
	mirror := 0
	if settings.Direct {
		mirror = 99
	}
	if install {
		persistent := false
		var classes list
		if client.Do(ctx, Request{Path: "/apis/storage.k8s.io/v1/storageclasses"}, &classes) == nil {
			for _, item := range classes.Items {
				if str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true" {
					persistent = true
				}
			}
		}
		for _, object := range registryObjects(persistent, mirror) {
			if _, err := applyObject(ctx, client, nil, object, false, true); err != nil {
				return RegistryStatus{}, fmt.Errorf("%s %s: %w", str(object, "kind"), str(object, "metadata", "name"), translate(err))
			}
		}
		s.audit(ctx, user, "k8s.build.registry.install", cluster, "success", fmt.Sprintf("persistent=%v", persistent))
		return s.registryStatus(ctx, client), nil
	}
	for _, path := range []string{
		"/api/v1/namespaces/" + BuildNamespace + "/services/" + registryName,
		"/apis/apps/v1/namespaces/" + BuildNamespace + "/deployments/" + registryName,
		"/api/v1/namespaces/" + BuildNamespace + "/persistentvolumeclaims/" + registryName,
	} {
		if err := client.Do(ctx, Request{Method: "DELETE", Path: path, Query: url.Values{"propagationPolicy": {"Background"}}}, nil); err != nil && !IsStatus(err, 404) {
			return RegistryStatus{}, translate(err)
		}
	}
	s.audit(ctx, user, "k8s.build.registry.remove", cluster, "success", "")
	return s.registryStatus(ctx, client), nil
}
