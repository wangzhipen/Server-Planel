package aitools

import (
	"context"
	"encoding/json"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"net/url"
	"strings"
	"testing"
)

func TestPanelTaskBoundToActorAndHost(t *testing.T) {
	ctx := context.Background()
	count := 0
	d := Deps{PanelAPI: func(_ context.Context, user, method, path string, q url.Values, body []byte) (int, []byte, error) {
		if user != "u" || method != "GET" || path != "/api/v8/tasks/t" {
			t.Fatal(path)
		}
		count++
		status := "success"
		if count == 1 {
			status = "running"
		}
		raw, _ := json.Marshal(map[string]any{"success": true, "task": map[string]any{"status": status, "userId": "u", "hostId": "h", "id": "t"}})
		return 200, raw, nil
	}}
	r := resolvedCall{hostID: "h"}
	input := map[string]any{"taskId": "t"}
	if d.followTask(ctx, "u", r, input) != "success" || count != 2 {
		t.Fatal(count)
	}
	r.hostID = "other"
	if d.followTask(ctx, "u", r, input) != "" {
		t.Fatal("wrong host")
	}
	for _, id := range []string{"../t", "/t", "t?x=1"} {
		if d.followTask(ctx, "u", r, map[string]any{"taskId": id}) != "" {
			t.Fatal(id)
		}
	}
	if count != 3 {
		t.Fatal(count)
	}
}

func TestPanelBusinessReadback(t *testing.T) {
	sum := strings.Repeat("a", 64)
	for _, c := range []struct {
		op, path, read       string
		body, payload, state map[string]any
	}{
		{"database.create", "/db/databases", "/db/databases", map[string]any{"database": "app"}, nil, map[string]any{"response": map[string]any{"success": true, "databases": []any{map[string]any{"name": "app"}}}}},
		{"database.backup.create", "/db/backup", "/db/backups", nil, map[string]any{"backup": map[string]any{"ID": "b", "SHA256": sum}}, map[string]any{"backups": []any{map[string]any{"ID": "b", "SHA256": sum}}}},
		{"users.groups.set", "/user/groups", "/user/groups", map[string]any{"groupIds": []any{"g"}}, nil, map[string]any{"grants": []any{map[string]any{"groupId": "g", "level": "operate"}}}},
		{"docker.action", "/docker", "/docker", map[string]any{"containerId": "c", "action": "start"}, nil, map[string]any{"containers": []any{map[string]any{"containerId": "c", "status": "running"}}}},
		{"siteSsl.renew", "/renew", "/api/v8/site-ssl/certs", nil, map[string]any{"cert": map[string]any{"id": "c", "domain": "test.invalid", "hostId": "h", "notAfter": "2030-01-01"}}, map[string]any{"certs": []any{map[string]any{"id": "c", "domain": "test.invalid", "hostId": "h", "notAfter": "2030-01-01", "state": "active"}}}},
	} {
		t.Run(c.op, func(t *testing.T) {
			d := Deps{PanelAPI: func(_ context.Context, user, method, path string, q url.Values, b []byte) (int, []byte, error) {
				if path != c.read || method != "GET" || user != "u" {
					t.Fatal(path)
				}
				raw, _ := json.Marshal(c.state)
				return 200, raw, nil
			}}
			r := resolvedCall{operation: apiOperation{Name: c.op}, path: c.path, body: c.body}
			c.state["success"] = true
			if name, ok := d.checkPanelState(context.Background(), "u", r, c.payload); !ok || name == "" {
				t.Fatal(name)
			}
			c.state = map[string]any{"success": true}
			if _, ok := d.checkPanelState(context.Background(), "u", r, c.payload); ok {
				t.Fatal("empty response verified")
			}
		})
	}
}

func TestPanelProcessReuse(t *testing.T) {
	d := Deps{PanelAPI: func(_ context.Context, user, method, path string, q url.Values, b []byte) (int, []byte, error) {
		if path != "/api/v8/hosts/h/processes/42" || method != "GET" {
			t.Fatal(path)
		}
		return 200, []byte(`{"success":true,"process":{"pid":42,"name":"worker","started":"new"}}`), nil
	}}
	call := ai.LocalCall{UserID: "u", Arguments: map[string]any{}}
	target := resolvedCall{hostID: "h", body: map[string]any{"pid": 42, "name": "worker"}}
	if value, err := d.checkProcessIdentity(context.Background(), call, target); err != nil || value != "new" {
		t.Fatal(value, err)
	}
	call.Arguments[processStartedKey] = "old"
	if _, err := d.checkProcessIdentity(context.Background(), call, target); err == nil {
		t.Fatal("reused PID accepted")
	}
}
