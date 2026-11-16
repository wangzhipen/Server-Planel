package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
)

func blueprintServer(t *testing.T, facts blueprint.Facts) (*Server, *blueprint.Runner) {
	t.Helper()
	services := NewTestServices()
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "viewer-1", Username: "viewer", Role: auth.RoleReadOnly, Password: "viewer-password", Enabled: true})
	services.Auth = auth.NewService(store, 0)
	runner := &blueprint.Runner{Catalog: blueprint.Builtin(), Store: blueprint.NewMemoryStore(), Wait: time.Millisecond,
		Facts: func(context.Context, string, string, blueprint.Values) (blueprint.Facts, error) { return facts, nil }}
	services.Blueprints = runner
	return NewServer(services), runner
}

func okFacts() blueprint.Facts {
	return blueprint.Facts{Online: true, AccessFull: true, Admin: true, Linux: true, Supported: true, Nginx: "installed", Installed: map[string]bool{"nginx": true}, DiskFreeMB: 9000, Resolves: true}
}

func TestBlueprintRoutesThroughTheGateway(t *testing.T) {
	server, runner := blueprintServer(t, okFacts())
	ctx := context.Background()
	call := func(user, method, path, body string) (int, map[string]any) {
		status, raw, err := server.CallAPIVia(ctx, "test", user, method, path, nil, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return status, out
	}
	if status, out := call("viewer-1", http.MethodGet, "/api/v8/blueprints", ""); status != 200 || len(out["blueprints"].([]any)) != 7 {
		t.Fatalf("list: %d %v", status, out)
	}
	// A read-only account sees the plan, and cannot run it.
	// (The viewer has no host here: the gateway lets the plan through and the
	// handler's host check answers.)
	if status, out := call("viewer-1", http.MethodPost, "/api/v8/blueprints/static-site/plan", `{"hostId":"host-1","values":{"domain":"a.example.com"}}`); status != http.StatusForbidden || out["message"] != "host access denied" {
		t.Fatalf("read-only plan: %d %v", status, out)
	}
	if status, _ := call("viewer-1", http.MethodPost, "/api/v8/blueprints/static-site/run", `{"hostId":"host-1","values":{"domain":"a.example.com"},"confirm":true}`); status != http.StatusForbidden {
		t.Fatalf("read-only run: %d", status)
	}
	// Missing parameters come back together; a run needs its confirmation.
	if status, out := call("admin-1", http.MethodPost, "/api/v8/blueprints/project-app/plan", `{"hostId":"host-1","values":{}}`); status != 200 || len(out["missing"].([]any)) != 5 {
		t.Fatalf("missing: %d %v", status, out)
	}
	if status, _ := call("admin-1", http.MethodPost, "/api/v8/blueprints/static-site/run", `{"hostId":"host-1","values":{"domain":"a.example.com"}}`); status != http.StatusBadRequest {
		t.Fatalf("unconfirmed run: %d", status)
	}
	if status, out := call("admin-1", http.MethodPost, "/api/v8/blueprints/static-site/run", `{"hostId":"host-1","values":{"domain":"bad domain"},"confirm":true}`); status != http.StatusBadRequest || out["problems"] == nil {
		t.Fatalf("invalid run: %d %v", status, out)
	}
	if status, _ := call("admin-1", http.MethodPost, "/api/v8/blueprints/nope/plan", `{"hostId":"host-1","values":{}}`); status != http.StatusNotFound {
		t.Fatalf("unknown blueprint: %d", status)
	}

	// A real run: the site step reaches the host operation route through
	// the gateway (no Agent in the test, so it fails) and the run stops.
	status, out := call("admin-1", http.MethodPost, "/api/v8/blueprints/static-site/run", `{"hostId":"host-1","values":{"domain":"a.example.com"},"confirm":true}`)
	if status != 200 || out["taskId"] == "" {
		t.Fatalf("run: %d %v", status, out)
	}
	runID := out["run"].(map[string]any)["id"].(string)
	runner.Drain()
	status, out = call("admin-1", http.MethodGet, "/api/v8/blueprints/runs/"+runID, "")
	run := out["run"].(map[string]any)
	if status != 200 || run["status"] != blueprint.RunFailed {
		t.Fatalf("detail: %d %v", status, out)
	}
	if tasks := server.services.TaskCenter; tasks != nil {
		task, err := tasks.Get(ctx, "admin-1", "admin", "blueprint-"+runID)
		if err != nil || task.Status != "failed" {
			t.Fatalf("task center: %+v %v", task, err)
		}
	}
	items, err := blueprintItems(ctx, runner, func(id string) string { return id }, time.Now())
	if err != nil || len(items) != 1 || items[0].Kind != duty.KindBlueprintStuck {
		t.Fatalf("duty: %+v %v", items, err)
	}
	// Someone else's run is not theirs to see.
	if status, _ := call("viewer-1", http.MethodGet, "/api/v8/blueprints/runs/"+runID, ""); status != http.StatusNotFound {
		t.Fatalf("other user's run: %d", status)
	}
	if status, _ := call("admin-1", http.MethodPost, "/api/v8/blueprints/runs/"+runID+"/undo", `{}`); status != http.StatusBadRequest {
		t.Fatalf("unconfirmed undo: %d", status)
	}
}

func TestBlueprintBlockedRunChangesNothing(t *testing.T) {
	facts := okFacts()
	facts.AccessFull = false
	server, runner := blueprintServer(t, facts)
	status, raw, _ := server.CallAPIVia(context.Background(), "test", "admin-1", http.MethodPost, "/api/v8/blueprints/static-site/run", nil, []byte(`{"hostId":"host-1","values":{"domain":"a.example.com"},"confirm":true}`))
	if status != http.StatusConflict || !strings.Contains(string(raw), "操作权限") {
		t.Fatalf("%d %s", status, raw)
	}
	if runs, _ := runner.Store.List(context.Background(), blueprint.Filter{}); len(runs) != 0 {
		t.Fatalf("a blocked run was saved: %v", runs)
	}
}

func TestListeningPorts(t *testing.T) {
	output := `Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port Process
udp   UNCONN 0      0      127.0.0.53%lo:53      0.0.0.0:*     users:(("systemd-resolve",pid=1,fd=13))
tcp   LISTEN 0      511    0.0.0.0:80            0.0.0.0:*     users:(("nginx",pid=10,fd=6))
tcp   LISTEN 0      511    [::]:443              [::]:*        users:(("nginx",pid=10,fd=7))
tcp   LISTEN 0      4096   127.0.0.1:3000        0.0.0.0:*     users:(("node",pid=99,fd=20))`
	ports := listeningPorts(output)
	if ports[80] != "nginx" || ports[443] != "nginx" || ports[3000] != "node" || ports[53] != "" {
		t.Fatalf("%v", ports)
	}
}
