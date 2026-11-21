package aitools

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestWorkspaceBackends(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := ai.EnsureExtensionSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	service := ai.NewService(db, ai.Config{})
	service.SetExtensionsReady(true)
	var calls []string
	deps := &Deps{AI: service}
	deps.workspaceHost = func(string) error { return nil }
	deps.clientExec = func(_ context.Context, userID, deviceID, op string, _, out any) error {
		calls = append(calls, userID+"/"+deviceID+"/"+op)
		if result, ok := out.(*map[string]string); ok {
			*result = map[string]string{"ok": "yes"}
		}
		return nil
	}
	host, err := service.SaveWorkspace(ctx, ai.Workspace{UserID: "u1", HostID: "h1", Root: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}
	local, err := service.SaveWorkspace(ctx, ai.Workspace{UserID: "u1", Backend: ai.WorkspaceOnClient, DeviceID: "device-0001", Root: `D:\code\shop`})
	if err != nil {
		t.Fatal(err)
	}

	// Tools without a client form refuse a workspace on the computer…
	if _, err := deps.workspace(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"workspaceId": local.ID}}); !errors.Is(err, errClientWorkspaceTool) {
		t.Fatalf("host tool on a client workspace = %v", err)
	}
	// …and the "last used" pick never lands on one.
	picked, err := deps.workspace(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}})
	if err != nil || picked.ws.ID != host.ID {
		t.Fatalf("default pick = %+v, %v", picked.ws, err)
	}
	// A client-aware tool reaches the device of the workspace, as its user.
	w, err := deps.anyWorkspace(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"workspaceId": local.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err := backendOf(w.ws).op(ctx, deps, w, "client.info", nil, &out); err != nil || out["ok"] != "yes" {
		t.Fatalf("op = %v, %v", out, err)
	}
	if len(calls) != 1 || calls[0] != "u1/device-0001/client.info" {
		t.Fatalf("calls = %v", calls)
	}
	// Scripts and host writes never go to Windows.
	if _, _, err := deps.runInWorkspace(ctx, w, "echo hi\n", 0); !errors.Is(err, errClientWorkspaceTool) {
		t.Fatalf("script on client = %v", err)
	}
	if err := deps.putFile(ctx, w, `D:\code\shop\a.txt`, []byte("x")); !errors.Is(err, errClientWorkspaceTool) {
		t.Fatalf("put on client = %v", err)
	}
	// Read-only accounts get no workspace on their computer.
	if _, err := deps.anyWorkspace(ctx, ai.LocalCall{UserID: "u1", Role: "readonly", Arguments: map[string]any{"workspaceId": local.ID}}); err == nil {
		t.Fatal("a read-only account opened a client workspace")
	}
	// Another user's workspace is not found.
	if _, err := deps.anyWorkspace(ctx, ai.LocalCall{UserID: "u2", Role: "admin", Arguments: map[string]any{"workspaceId": local.ID}}); err == nil {
		t.Fatal("another user reached the workspace")
	}
	// Host workspaces have no native operations.
	hw := workspaceCall{ws: host, call: ai.LocalCall{UserID: "u1"}}
	if err := backendOf(host).op(ctx, deps, hw, "client.info", nil, nil); !errors.Is(err, errHostWorkspaceOp) {
		t.Fatalf("op on host = %v", err)
	}
}
