package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestLineDiff(t *testing.T) {
	diff := lineDiff("a\nb\nc\nd\ne\nf\ng\nh\n", "a\nb\nc\nd\nE\nf\ng\nh\n")
	if !strings.Contains(diff, "- e\n+ E\n") || strings.Contains(diff, "  a\n") {
		t.Fatalf("diff:\n%s", diff)
	}
	if created := lineDiff("", "x\ny\n"); created != "+ x\n+ y\n" {
		t.Fatalf("create diff %q", created)
	}
}

func TestSecretDiffNamesKeysNotValues(t *testing.T) {
	before := map[string]any{"kind": "Secret", "metadata": map[string]any{"name": "db"}, "data": map[string]any{"password": "b2xk", "user": "dQ=="}}
	after := map[string]any{"kind": "Secret", "metadata": map[string]any{"name": "db"}, "data": map[string]any{"password": "bmV3", "user": "dQ=="}}
	diff, keys := diffObjects(before, after)
	if strings.Join(keys, ",") != "password" || strings.Contains(diff, "bmV3") || strings.Contains(diff, "b2xk") {
		t.Fatalf("keys=%v diff=%q", keys, diff)
	}
}

func TestConflictFields(t *testing.T) {
	err := &StatusError{Code: 409, Message: "Apply failed with 1 conflict: conflict with \"kubectl-edit\" using apps/v1:\n- .spec.replicas"}
	if fields := conflictFields(err); len(fields) != 2 || fields[1] != ".spec.replicas" {
		t.Fatalf("fields=%v", fields)
	}
}

func TestSingleNodeStorageChecks(t *testing.T) {
	claim := map[string]any{"spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}}}
	shared := map[string]any{"spec": map[string]any{"accessModes": []any{"ReadWriteMany"}}}
	if !singleNode(claim) || singleNode(shared) {
		t.Fatal("access modes")
	}
	deploy := decode(t, `{"kind":"Deployment","spec":{"template":{"spec":{"volumes":[{"name":"d","persistentVolumeClaim":{"claimName":"data"}},{"name":"t","emptyDir":{}}]}}}}`)
	if names := claimNames(deploy); len(names) != 1 || names[0] != "data" {
		t.Fatalf("claims=%v", names)
	}
}

func TestPlanAndApplyThroughThePipeline(t *testing.T) {
	service, api, _ := newTestService(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	reader := hosts.User{ID: "u-ro", Role: RoleReadOnly}
	object := decode(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"default"},"spec":{"replicas":2,"template":{"spec":{"containers":[{"name":"web","image":"nginx:1.27"}]}}}}`)
	ctx := context.Background()

	blocked, err := service.Plan(ctx, reader, "c1", []map[string]any{object})
	if err != nil || !blocked.Blocked || len(blocked.Decision.Denials) != 1 {
		t.Fatalf("readonly plan=%+v err=%v", blocked, err)
	}
	if _, err := service.Apply(ctx, reader, "c1", ApplyInput{Objects: []map[string]any{object}}); !errors.Is(err, ErrDenied) {
		t.Fatalf("readonly apply err=%v", err)
	}

	plan, err := service.Plan(ctx, admin, "c1", []map[string]any{object})
	if err != nil || plan.Blocked || len(plan.Objects) != 1 || plan.Objects[0].Action != "update" {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	if diff := plan.Objects[0].Diff; !strings.Contains(diff, "- ") || !strings.Contains(diff, "nginx:1.27") || strings.Contains(diff, "readyReplicas") {
		t.Fatalf("diff:\n%s", diff)
	}
	changed := decode(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"default"},"spec":{"replicas":1}}`)
	if _, err := service.Apply(ctx, admin, "c1", ApplyInput{Objects: []map[string]any{changed}, Digest: plan.Digest}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a different change than the previewed one must be refused: %v", err)
	}
	results, err := service.Apply(ctx, admin, "c1", ApplyInput{Objects: []map[string]any{object}, Digest: plan.Digest})
	if err != nil || len(results) != 1 || results[0].Error != "" {
		t.Fatalf("results=%+v err=%v", results, err)
	}
	api.mu.Lock()
	applied := len(api.applied)
	api.kubectlOwnsReplicas = true
	api.mu.Unlock()
	if applied != 1 {
		t.Fatalf("applied %d times", applied)
	}

	conflicted, err := service.Plan(ctx, admin, "c1", []map[string]any{object})
	if err != nil || len(conflicted.Objects[0].Conflicts) == 0 {
		t.Fatalf("conflict plan=%+v err=%v", conflicted, err)
	}
	if _, err := service.Apply(ctx, admin, "c1", ApplyInput{Objects: []map[string]any{object}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("taking over fields needs consent: %v", err)
	}
	if _, err := service.Apply(ctx, admin, "c1", ApplyInput{Objects: []map[string]any{object}, TakeOver: true}); err != nil {
		t.Fatalf("take over: %v", err)
	}
}

func TestParseYAML(t *testing.T) {
	objects, err := ParseYAML("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\ndata:\n  port: \"80\"\n---\n# comment only\n---\napiVersion: v1\nkind: List\nitems:\n- apiVersion: v1\n  kind: Service\n  metadata:\n    name: b\n  spec:\n    ports:\n    - port: 80\n")
	if err != nil || len(objects) != 2 || objects[1]["kind"] != "Service" {
		t.Fatalf("objects=%v err=%v", objects, err)
	}
	ports := dig(objects[1], "spec", "ports").([]any)
	if port, ok := ports[0].(map[string]any)["port"].(float64); !ok || port != 80 {
		t.Fatalf("numbers must decode like JSON: %#v", ports[0])
	}
	if _, err := ParseYAML("kind: Pod\n"); err == nil {
		t.Fatal("apiVersion is required")
	}
	if _, err := ParseYAML("a: [1, 2\n"); err == nil {
		t.Fatal("invalid YAML must fail")
	}
}

func TestActScalePreview(t *testing.T) {
	service, _, _ := newTestService(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	result, err := service.Act(context.Background(), admin, "c1", ActionInput{Target: Target{Resource: "deployments", Namespace: "default", Name: "web"}, Action: "scale", Replicas: 2, Preview: true})
	if err != nil || result.Plan == nil || !strings.Contains(result.Plan.Objects[0].Diff, "replicas: 2") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if _, err := service.Act(context.Background(), admin, "c1", ActionInput{Target: Target{Resource: "deployments", Namespace: "default", Name: "web"}, Action: "image", Container: "web", Image: "nginx;rm -rf /"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe image: %v", err)
	}
}

func TestPlanRefusesThePlaceholder(t *testing.T) {
	service, _, _ := newTestService(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	secret := decode(t, `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"db","namespace":"default"},"data":{"password":"[REDACTED]"}}`)
	if _, err := service.Plan(context.Background(), admin, "c1", []map[string]any{secret}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), ".data.password") {
		t.Fatalf("err=%v", err)
	}
}

func TestTerminalBridge(t *testing.T) {
	service, _, _ := newTestService(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	reader := hosts.User{ID: "u-ro", Role: RoleReadOnly}
	if _, err := service.OpenTerminal(context.Background(), reader, "c1", TerminalInput{Namespace: "default", Pod: "web-1"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("readonly terminal: %v", err)
	}
	terminal, err := service.OpenTerminal(context.Background(), admin, "c1", TerminalInput{Namespace: "default", Pod: "web-1", Container: "app"})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	if err := terminal.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	output, done, _, err := terminal.Read()
	if err != nil || done || string(output) != "ls\r" {
		t.Fatalf("output=%q done=%v err=%v", output, done, err)
	}
	_ = terminal.Resize(120, 40)
	output, _, _, _ = terminal.Read()
	if !strings.Contains(string(output), `"Width":120`) {
		t.Fatalf("resize: %q", output)
	}
	_ = terminal.Write([]byte("exit\r"))
	_, done, message, _ := terminal.Read()
	if !done || message != "exit 3" {
		t.Fatalf("done=%v message=%q", done, message)
	}
}
