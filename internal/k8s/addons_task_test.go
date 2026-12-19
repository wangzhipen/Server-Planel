package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// addonCluster is a cluster whose Deployments become available as soon as
// they are applied.
func addonCluster(t *testing.T) (*Service, *memoryStore) {
	t.Helper()
	saved := waitForPoll
	waitForPoll = 10 * time.Millisecond
	t.Cleanup(func() { waitForPoll = saved })
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.applied = func(_ *memoryStore, _ string, object map[string]any) {
		if str(object, "kind") == "Deployment" {
			replicas := intOf(dig(object, "spec", "replicas"), 1)
			object["status"] = map[string]any{"availableReplicas": replicas}
		}
		if str(object, "kind") == "Job" {
			object["status"] = map[string]any{"succeeded": 1}
		}
	}
	return service, api.memory
}

func addonObjectsIn(memory *memoryStore, addon string) []string {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	out := []string{}
	for path, object := range memory.objects {
		if str(object, "metadata", "labels", AddonLabel) == addon {
			out = append(out, path)
		}
	}
	return out
}

func TestStartAddonChecksWhoAndWhat(t *testing.T) {
	service, memory := addonCluster(t)
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	if _, err := service.StartAddon(ctx, hosts.User{ID: "u-op", Role: "operator"}, "c1", AddonParams{Addon: "traefik"}); !errors.Is(err, ErrDenied) {
		t.Errorf("only administrators install add-ons: %v", err)
	}
	if _, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "istio"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown add-on: %v", err)
	}
	if _, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "cert-manager", Email: "not-an-email"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad email: %v", err)
	}
	if _, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "traefik", Remove: true}); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing what is not there: %v", err)
	}
	if _, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "traefik", Upgrade: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("upgrading what is not there: %v", err)
	}
	// K3s' own Traefik in kube-system belongs to K3s, not the panel.
	memory.objects["/api/v1/namespaces/kube-system/services/traefik"] = map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "traefik", "namespace": "kube-system", "labels": map[string]any{"app.kubernetes.io/name": "traefik"}}}
	if _, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "traefik"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a second Traefik must not be installed: %v", err)
	}
	if _, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "traefik", Remove: true}); !errors.Is(err, ErrDenied) {
		t.Errorf("K3s' own Traefik must not be removed by the panel: %v", err)
	}
}

func TestInstallingAndRemovingTraefik(t *testing.T) {
	service, memory := addonCluster(t)
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	task, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "traefik"})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("install %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	addon, _ := addonByID("traefik")
	objects, _ := addonObjects(addon, 0)
	installed := addonObjectsIn(memory, "traefik")
	if len(installed) != len(objects) {
		t.Fatalf("%d objects in the manifest, %d installed and labelled", len(objects), len(installed))
	}
	namespace := memory.get("/api/v1/namespaces/traefik")
	if str(namespace, "metadata", "labels", AddonVersionLabel) != addon.Version {
		t.Fatalf("the namespace records the version: %v", namespace)
	}
	cluster, _ := service.Cluster(ctx, admin, "c1")
	client, _ := service.client(ctx, cluster)
	if status := service.addonStatus(ctx, client, "c1", addon); status.State != "ready" || status.Installed != addon.Version || status.Upgradable {
		t.Fatalf("status=%+v", status)
	}

	remove, err := service.StartAddon(ctx, admin, "c1", AddonParams{Addon: "traefik", Remove: true})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, remove.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("remove %s: %s", done.State, done.Error)
	}
	if left := addonObjectsIn(memory, "traefik"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestCertManagerGetsAnIssuerForTheDefaultIngressClass(t *testing.T) {
	service, memory := addonCluster(t)
	memory.objects["/apis/networking.k8s.io/v1/ingressclasses/nginx"] = map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "IngressClass", "metadata": map[string]any{"name": "nginx"}}
	memory.objects["/apis/networking.k8s.io/v1/ingressclasses/traefik"] = map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "IngressClass", "metadata": map[string]any{"name": "traefik", "annotations": map[string]any{"ingressclass.kubernetes.io/is-default-class": "true"}}}
	task, err := service.StartAddon(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", AddonParams{Addon: "cert-manager", Email: "ops@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("install %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	var issuer map[string]any
	for path, object := range memory.objects {
		if strings.HasSuffix(path, "/clusterissuers/"+IssuerName) {
			issuer = object
		}
	}
	if str(issuer, "spec", "acme", "email") != "ops@example.com" {
		t.Fatalf("issuer=%v", issuer)
	}
	solvers := anyList(dig(issuer, "spec", "acme", "solvers"))
	if len(solvers) != 1 || str(solvers[0].(map[string]any), "http01", "ingress", "ingressClassName") != "traefik" {
		t.Fatalf("the issuer answers challenges through the default class: %v", solvers)
	}
}
