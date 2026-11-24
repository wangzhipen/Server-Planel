package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

type compareHosts struct{}

func (compareHosts) AuthorizeHost(user hosts.User, id string) (hosts.Host, error) {
	switch id {
	case "h1":
		return hosts.Host{ID: "h1", Name: "web01"}, nil
	case "h2":
		return hosts.Host{ID: "h2", Name: "web02"}, nil
	}
	return hosts.Host{}, hosts.ErrDenied
}

func TestHostCompareAndAlignPlan(t *testing.T) {
	ctx := context.Background()
	store := inventory.NewMemoryStore()
	service := inventory.NewService(store)
	// web01 lacks redis and has cron disabled; web02 has both. web01 also
	// listens on an extra port.
	if err := store.Replace(ctx, "h1", []inventory.Item{
		{Category: "software", Key: "nginx", Value: `{"installed":true,"version":"1.24"}`},
		{Category: inventory.StateCategory, Key: "config", Value: `{"/etc/nginx/nginx.conf":"aaa 10 2026-11-01T00:00:00Z","/etc/hosts":"h1 9 2026-11-01T00:00:00Z"}`},
		{Category: inventory.StateCategory, Key: "listen", Value: `{"tcp:0.0.0.0:80":"nginx","tcp:0.0.0.0:8080":"python3"}`},
		{Category: inventory.StateCategory, Key: "unit", Value: `{"nginx.service":"enabled running","cron.service":"disabled"}`},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Replace(ctx, "h2", []inventory.Item{
		{Category: "software", Key: "nginx", Value: `{"installed":true,"version":"1.24"}`},
		{Category: "software", Key: "redis", Value: `{"installed":true,"version":"7.2"}`},
		{Category: inventory.StateCategory, Key: "config", Value: `{"/etc/nginx/nginx.conf":"aaa 10 2026-11-01T00:00:00Z","/etc/hosts":"h2 9 2026-11-01T00:00:00Z"}`},
		{Category: inventory.StateCategory, Key: "listen", Value: `{"tcp:0.0.0.0:80":"nginx"}`},
		{Category: inventory.StateCategory, Key: "unit", Value: `{"nginx.service":"enabled running","cron.service":"enabled running"}`},
	}); err != nil {
		t.Fatal(err)
	}
	var planned aiops.PlanInput
	handler := &AssetChangesHandler{Inventory: service, Hosts: compareHosts{}, Plan: func(_ context.Context, actor hosts.User, input aiops.PlanInput) (aiops.Plan, error) {
		planned = input
		return aiops.Plan{PlanID: "p1", State: aiops.WaitingConfirmation}, nil
	}}
	call := changeCaller(handler)
	code, body := call("readonly", http.MethodGet, "/api/v8/hosts/h1/compare?with=h2", "")
	if code != http.StatusOK {
		t.Fatalf("compare: %d %v", code, body)
	}
	kinds := map[string]string{}
	for _, raw := range body["differences"].([]any) {
		item := raw.(map[string]any)
		kinds[item["category"].(string)+" "+item["key"].(string)] = item["kind"].(string)
	}
	want := map[string]string{"software redis": "only_other", "listen tcp:0.0.0.0:8080": "only_this", "unit cron.service": "different"}
	if len(kinds) != len(want) {
		t.Fatalf("differences = %v", kinds)
	}
	for key, kind := range want {
		if kinds[key] != kind {
			t.Fatalf("%s = %q (all %v)", key, kinds[key], kinds)
		}
	}
	if body["alignable"] != float64(2) || body["withName"] != "web02" {
		t.Fatalf("summary = %v", body)
	}
	if code, _ := call("readonly", http.MethodGet, "/api/v8/hosts/h1/compare?with=h3", ""); code != http.StatusForbidden {
		t.Fatalf("a host the user cannot see: %d", code)
	}
	if code, _ := call("readonly", http.MethodGet, "/api/v8/hosts/h1/compare?with=h1", ""); code != http.StatusBadRequest {
		t.Fatalf("itself: %d", code)
	}
	if code, _ := call("readonly", http.MethodPost, "/api/v8/hosts/h1/align-plan", `{"from":"h2"}`); code != http.StatusForbidden {
		t.Fatalf("read-only plan: %d", code)
	}
	if code, _ := call("operator", http.MethodPost, "/api/v8/hosts/h1/align-plan", `{"from":"h2"}`); code != http.StatusForbidden {
		t.Fatalf("operator plan: %d", code)
	}
	code, body = call("admin", http.MethodPost, "/api/v8/hosts/h1/align-plan", `{"from":"h2"}`)
	if code != http.StatusCreated {
		t.Fatalf("plan: %d %v", code, body)
	}
	if len(planned.Steps) != 2 || planned.Steps[0].Tool != "software.install" || planned.Steps[1].Tool != "service.enable" || planned.Steps[0].TargetHostID != "h1" || planned.Goal.HostIDs[0] != "h1" {
		t.Fatalf("planned = %+v", planned)
	}
	if code, _ := call("admin", http.MethodPost, "/api/v8/hosts/h1/align-plan", `{"from":"h2","keys":["listen\u0000tcp:0.0.0.0:8080"]}`); code != http.StatusBadRequest {
		t.Fatalf("nothing to align: %d", code)
	}
}
