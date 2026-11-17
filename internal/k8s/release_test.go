package k8s

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// mergePatch applies an RFC 7386 JSON merge patch (the fake API server's
// side of patchAs).
func mergePatch(target, patch map[string]any) {
	for key, value := range patch {
		if value == nil {
			delete(target, key)
			continue
		}
		if nested, ok := value.(map[string]any); ok {
			current, _ := target[key].(map[string]any)
			if current == nil {
				current = map[string]any{}
			}
			mergePatch(current, nested)
			target[key] = current
			continue
		}
		target[key] = value
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

const (
	shopDeployment = "/apis/apps/v1/namespaces/shop/deployments/web"
	shopService    = "/api/v1/namespaces/shop/services/web"
	shopIngress    = "/apis/networking.k8s.io/v1/namespaces/shop/ingresses/web"
)

// releaseCluster seeds a Deployment behind a Service and an ingress-nginx
// Ingress.
func releaseCluster(t *testing.T) (*Service, *memoryStore, *testClock) {
	service, api, _ := newTestService(t)
	memory := newMemoryStore()
	api.mu.Lock()
	api.memory = memory
	api.mu.Unlock()
	clock := &testClock{now: time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)}
	service.Now = clock.Now
	memory.objects[shopDeployment] = decode(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop","generation":1},
		"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"metadata":{"labels":{"app":"web","tier":"front"}},"spec":{"containers":[{"name":"web","image":"shop:1.0","resources":{"limits":{"cpu":"1","memory":"256Mi"}}}]}}},
		"status":{"observedGeneration":1,"replicas":2,"readyReplicas":2,"updatedReplicas":2,"availableReplicas":2}}`)
	memory.objects[shopService] = decode(t, `{"apiVersion":"v1","kind":"Service","metadata":{"name":"web","namespace":"shop"},"spec":{"selector":{"app":"web"},"ports":[{"name":"http","port":80,"targetPort":8080}]}}`)
	memory.objects[shopIngress] = decode(t, `{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"web","namespace":"shop","annotations":{"cert-manager.io/cluster-issuer":"le","nginx.ingress.kubernetes.io/proxy-body-size":"10m"}},
		"spec":{"ingressClassName":"nginx","tls":[{"hosts":["shop.test"],"secretName":"shop-tls"}],"rules":[{"host":"shop.test","http":{"paths":[{"path":"/","pathType":"Prefix","backend":{"service":{"name":"web","port":{"number":80}}}}]}}]}}`)
	memory.objects["/apis/networking.k8s.io/v1/ingressclasses/nginx"] = decode(t, `{"metadata":{"name":"nginx"},"spec":{"controller":"k8s.io/ingress-nginx"}}`)
	return service, memory, clock
}

func setObject(memory *memoryStore, path string, change func(map[string]any)) {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	if object := memory.objects[path]; object != nil {
		change(object)
	}
}

func startRelease(t *testing.T, service *Service, input ReleaseInput) Release {
	t.Helper()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	input.Preview = true
	preview, err := service.StartRelease(context.Background(), admin, "c1", input)
	if err != nil || preview.Plan == nil || preview.Plan.Blocked {
		t.Fatalf("preview %+v err=%v", preview, err)
	}
	input.Preview, input.Digest, input.ID = false, preview.Plan.Digest, preview.ID
	for _, need := range preview.Plan.Decision.Confirmations {
		input.Confirmed = append(input.Confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	started, err := service.StartRelease(context.Background(), admin, "c1", input)
	if err != nil || started.Release == nil {
		t.Fatalf("start %+v err=%v", started, err)
	}
	return *started.Release
}

func addPod(memory *memoryStore, name string, labels map[string]any, restarts int) {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	memory.objects["/api/v1/namespaces/shop/pods/"+name] = map[string]any{"metadata": map[string]any{"name": name, "namespace": "shop", "labels": labels},
		"status": map[string]any{"containerStatuses": []any{map[string]any{"name": "web", "restartCount": float64(restarts)}}}}
}

func TestCanaryReleaseSwitchesBackWhenTheNewVersionRestarts(t *testing.T) {
	service, memory, clock := releaseCluster(t)
	ctx := context.Background()
	options, err := service.ReleaseOptions(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", "shop", "web")
	if err != nil || !options.Canary || options.Controller != ControllerNginx || options.Service != "web" || len(options.Hosts) != 1 {
		t.Fatalf("options %+v err=%v", options, err)
	}
	release := startRelease(t, service, ReleaseInput{Namespace: "shop", Name: "web", Container: "web", Image: "shop:2.0", Strategy: StrategyCanary, Weights: []int{10, 50}, StepMinutes: 5})
	if fmt.Sprint(release.Weights) != "[10 50 100]" || release.State != ReleasePreparing {
		t.Fatalf("release %+v", release)
	}
	next := memory.get("/apis/apps/v1/namespaces/shop/deployments/web-sp-next")
	containers := anyList(dig(next, "spec", "template", "spec", "containers"))
	if len(containers) != 1 || str(mapOf(containers[0]), "image") != "shop:2.0" || intOf(dig(next, "spec", "replicas"), 0) != 1 {
		t.Fatalf("next deployment %+v", next)
	}
	labels := mapOf(dig(next, "spec", "template", "metadata", "labels"))
	if labels["app"] != nil || labels[ReleaseLabel] != release.ID || labels["tier"] != "front" {
		t.Fatalf("the new pods must not carry the labels the old Service selects: %v", labels)
	}
	canary := memory.get("/apis/networking.k8s.io/v1/namespaces/shop/ingresses/web-sp-route")
	if str(canary, "metadata", "annotations", nginxCanary) != "true" || str(canary, "metadata", "annotations", nginxWeight) != "0" ||
		str(canary, "metadata", "annotations", "cert-manager.io/cluster-issuer") != "" || str(canary, "metadata", "annotations", "nginx.ingress.kubernetes.io/proxy-body-size") != "10m" {
		t.Fatalf("canary ingress %+v", canary)
	}
	if _, err := service.StartRelease(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", ReleaseInput{Namespace: "shop", Name: "web", Container: "web", Image: "shop:3.0", Strategy: StrategyCanary, Preview: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second release of the same workload: %v", err)
	}

	// Not ready yet: nothing moves.
	service.TickReleases(ctx)
	if got, _ := service.Store.release(ctx, release.ID); got.State != ReleasePreparing {
		t.Fatalf("state %s", got.State)
	}
	setObject(memory, "/apis/apps/v1/namespaces/shop/deployments/web-sp-next", func(o map[string]any) {
		o["status"] = map[string]any{"readyReplicas": 1.0}
	})
	addPod(memory, "web-a", map[string]any{"app": "web"}, 0)
	addPod(memory, "web-b", map[string]any{"app": "web"}, 0)
	addPod(memory, "web-next", map[string]any{ReleaseLabel: release.ID}, 0)
	service.TickReleases(ctx)
	got, _ := service.Store.release(ctx, release.ID)
	if got.State != ReleaseWatching || got.Weight != 10 || str(memory.get("/apis/networking.k8s.io/v1/namespaces/shop/ingresses/web-sp-route"), "metadata", "annotations", nginxWeight) != "10" {
		t.Fatalf("after ready %+v", got)
	}
	// Two readings set the restart counters; then the new pod restarts
	// four times while the old ones do not.
	clock.Add(30 * time.Second)
	service.TickReleases(ctx)
	clock.Add(30 * time.Second)
	addPod(memory, "web-next", map[string]any{ReleaseLabel: release.ID}, 4)
	service.TickReleases(ctx)
	got, _ = service.Store.release(ctx, release.ID)
	if got.State != ReleaseReverted || got.DecidedBy != "system" || !strings.Contains(got.Reason, "新版本重启") {
		t.Fatalf("after restarts %+v (verdict %+v)", got, got.Verdict)
	}
	if memory.get("/apis/networking.k8s.io/v1/namespaces/shop/ingresses/web-sp-route") != nil {
		t.Fatal("the canary route must go")
	}
	if memory.get("/apis/apps/v1/namespaces/shop/deployments/web-sp-next") == nil {
		t.Fatal("the new pods are kept for a look")
	}
	// A day later the leftovers are removed.
	clock.Add(25 * time.Hour)
	service.TickReleases(ctx)
	got, _ = service.Store.release(ctx, release.ID)
	if !got.Cleaned || memory.get("/apis/apps/v1/namespaces/shop/deployments/web-sp-next") != nil || memory.get("/api/v1/namespaces/shop/services/web-sp-next") != nil {
		t.Fatalf("cleanup %+v", got)
	}
}

func TestBlueGreenReleaseIsPromotedAfterASteadyStep(t *testing.T) {
	service, memory, clock := releaseCluster(t)
	ctx := context.Background()
	release := startRelease(t, service, ReleaseInput{Namespace: "shop", Name: "web", Container: "web", Image: "shop:2.0", Strategy: StrategyBlueGreen, StepMinutes: 3})
	if fmt.Sprint(release.Weights) != "[100]" || memory.get("/apis/networking.k8s.io/v1/namespaces/shop/ingresses/web-sp-route") != nil {
		t.Fatalf("blue-green needs no route %+v", release)
	}
	if intOf(dig(memory.get("/apis/apps/v1/namespaces/shop/deployments/web-sp-next"), "spec", "replicas"), 0) != 2 {
		t.Fatal("blue-green starts the new version at full size")
	}
	setObject(memory, "/apis/apps/v1/namespaces/shop/deployments/web-sp-next", func(o map[string]any) {
		o["status"] = map[string]any{"readyReplicas": 2.0}
	})
	service.TickReleases(ctx)
	selector := mapOf(dig(memory.get(shopService), "spec", "selector"))
	if selector["app"] != nil || selector[ReleaseLabel] != release.ID {
		t.Fatalf("the Service must point at the new pods: %v", selector)
	}
	for range 7 {
		clock.Add(30 * time.Second)
		service.TickReleases(ctx)
	}
	got, _ := service.Store.release(ctx, release.ID)
	if got.State != ReleasePromoting {
		t.Fatalf("after a steady step %+v (verdict %+v)", got, got.Verdict)
	}
	// Promotion updates the workload's image through the pipeline; the
	// fake stores the patch, and the controller rolls it out.
	service.TickReleases(ctx)
	stable := memory.get(shopDeployment)
	if !strings.Contains(fmt.Sprint(stable), "shop:2.0") {
		t.Fatalf("workload not updated: %v", stable)
	}
	memory.objects[shopDeployment] = decode(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop","generation":2},
		"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"metadata":{"labels":{"app":"web"}},"spec":{"containers":[{"name":"web","image":"shop:2.0"}]}}},
		"status":{"observedGeneration":2,"replicas":2,"readyReplicas":2,"updatedReplicas":2,"availableReplicas":2}}`)
	service.TickReleases(ctx)
	got, _ = service.Store.release(ctx, release.ID)
	selector = mapOf(dig(memory.get(shopService), "spec", "selector"))
	if got.State != ReleasePromoted || selector["app"] != "web" || selector[ReleaseLabel] != nil || memory.get("/apis/apps/v1/namespaces/shop/deployments/web-sp-next") != nil {
		t.Fatalf("promoted %+v selector %v", got, selector)
	}
}

func TestReleaseStepsAreChecked(t *testing.T) {
	for _, bad := range [][]int{{50, 10}, {0, 100}, {10, 20, 30, 40, 50, 100}, {120}} {
		if _, _, err := normalizeSteps(StrategyCanary, bad, 10); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
	if weights, minutes, err := normalizeSteps(StrategyCanary, nil, 0); err != nil || fmt.Sprint(weights) != "[10 50 100]" || minutes != 10 {
		t.Fatalf("defaults %v %d %v", weights, minutes, err)
	}
	if _, _, err := normalizeSteps(StrategyCanary, nil, 1); err == nil {
		t.Fatal("one-minute steps are too short to judge")
	}
	if canaryReplicas(4, 10) != 1 || canaryReplicas(4, 50) != 2 || canaryReplicas(3, 100) != 3 {
		t.Fatal("canary replicas")
	}
}

func TestTraefikReleaseRoutesThroughAWeightedService(t *testing.T) {
	release := Release{ID: "rl1", Namespace: "shop", Workload: "web", Service: "web"}
	target := releaseTarget{TraefikGroup: "traefik.io", Service: map[string]any{"spec": map[string]any{"ports": []any{map[string]any{"name": "http", "port": 8080.0}}}},
		Ingress: map[string]any{"spec": map[string]any{"tls": []any{map[string]any{"secretName": "shop-tls"}}, "rules": []any{map[string]any{"host": "shop.test", "http": map[string]any{"paths": []any{
			map[string]any{"path": "/", "pathType": "Prefix", "backend": map[string]any{"service": map[string]any{"name": "web", "port": map[string]any{"name": "http"}}}},
			map[string]any{"path": "/api", "pathType": "Prefix", "backend": map[string]any{"service": map[string]any{"name": "other", "port": map[string]any{"number": 80.0}}}},
		}}}}}},
		Middlewares: []any{map[string]any{"name": "redirect", "namespace": "shop"}}}
	objects := traefikObjects(release, target, 10)
	if len(objects) != 3 || str(objects[0], "kind") != "TraefikService" || str(objects[2], "spec", "tls", "secretName") != "shop-tls" {
		t.Fatalf("objects %+v", objects)
	}
	services := anyList(dig(objects[0], "spec", "weighted", "services"))
	if intOf(mapOf(services[0])["weight"], 0) != 90 || intOf(mapOf(services[1])["weight"], 0) != 10 || intOf(mapOf(services[1])["port"], 0) != 8080 || str(mapOf(services[1]), "name") != "web-sp-next" {
		t.Fatalf("weights %+v", services)
	}
	routes := anyList(dig(objects[1], "spec", "routes"))
	if len(routes) != 1 || str(mapOf(routes[0]), "match") != "Host(`shop.test`)" || len(anyList(mapOf(routes[0])["middlewares"])) != 1 {
		t.Fatalf("routes %+v", routes)
	}
}
