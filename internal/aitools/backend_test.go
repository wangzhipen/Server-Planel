package aitools

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func backendService(t *testing.T) *ai.Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := ai.EnsureExtensionSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	service := ai.NewService(db, ai.Config{})
	service.SetExtensionsReady(true)
	return service
}

func TestWorkspaceBackends(t *testing.T) {
	ctx := context.Background()
	service := backendService(t)
	var calls []string
	deps := &Deps{AI: service}
	deps.workspaceHost = func(string) error { return nil }
	deps.clientExec = func(_ context.Context, userID, deviceID, op string, args, out any) error {
		calls = append(calls, userID+"/"+deviceID+"/"+op)
		encoded, _ := json.Marshal(map[string]any{"output": "hi\n", "exitCode": 0})
		if out != nil {
			_ = json.Unmarshal(encoded, out)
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
	// The "last used" pick never lands on a folder on a computer…
	picked, err := deps.workspace(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}})
	if err != nil || picked.ws.ID != host.ID {
		t.Fatalf("default pick = %+v, %v", picked.ws, err)
	}
	// Inside a run without a host, only the conversation's own workspaces
	// (found in acceptance, r422).
	if _, err := deps.workspace(ai.WithRunWorkspaces(ctx, []ai.Workspace{}), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}}); err == nil {
		t.Fatal("a run without workspaces picked one")
	}
	if _, err := deps.workspace(ai.WithRunWorkspaces(ctx, nil), ai.LocalCall{UserID: "u1", Role: "admin", HostID: "h1"}); !errors.Is(err, ai.ErrWorkspaceNotFound) {
		t.Fatal("a host alone must not pick another conversation's project", err)
	}
	if inRun, err := deps.workspace(ai.WithRunWorkspaces(ctx, []ai.Workspace{host}), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}}); err != nil || inRun.ws.ID != host.ID {
		t.Fatalf("the run's own workspace: %+v %v", inRun.ws, err)
	}
	// …unless the conversation works in it.
	picked, err = deps.workspace(ai.WithActiveWorkspace(ctx, local.ID), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}})
	if err != nil || picked.ws.ID != local.ID || picked.ws.Root != "/d/code/shop" || picked.winRoot != `D:\code\shop` {
		t.Fatalf("active pick = %+v %s, %v", picked.ws, picked.winRoot, err)
	}
	w, err := deps.workspace(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"workspaceId": local.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if output, _, err := deps.runInWorkspace(ctx, w, "echo hi\n", 0); err != nil || output != "hi" {
		t.Fatalf("script on client = %q, %v", output, err)
	}
	if err := deps.putFile(ctx, w, "/d/code/shop/a.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "u1/device-0001/ws.sh,u1/device-0001/ws.put" {
		t.Fatalf("calls = %v", calls)
	}
	// Host-only tools refuse it.
	if _, err := deps.hostWorkspace(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"workspaceId": local.ID}}); !errors.Is(err, errClientWorkspaceTool) {
		t.Fatalf("host tool on a client workspace = %v", err)
	}
	// Read-only accounts get no workspace on their computer.
	if _, err := deps.workspace(ctx, ai.LocalCall{UserID: "u1", Role: "readonly", Arguments: map[string]any{"workspaceId": local.ID}}); err == nil {
		t.Fatal("a read-only account opened a client workspace")
	}
	// Another user's workspace is not found.
	if _, err := deps.workspace(ctx, ai.LocalCall{UserID: "u2", Role: "admin", Arguments: map[string]any{"workspaceId": local.ID}}); err == nil {
		t.Fatal("another user reached the workspace")
	}
	// Host workspaces have no native operations.
	hw := workspaceCall{ws: host, call: ai.LocalCall{UserID: "u1"}}
	if err := backendOf(host).op(ctx, deps, hw, "client.info", nil, nil); !errors.Is(err, errHostWorkspaceOp) {
		t.Fatalf("op on host = %v", err)
	}
	// Opening a local folder needs the client.
	if _, err := deps.wsOpen(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"root": `D:\code\shop`}}); !errors.Is(err, errNoClientDevice) {
		t.Fatalf("open without a client = %v", err)
	}
}

// TestClientWorkspaceTools runs the real workspace tools against a folder on
// this computer, the way the Windows client runs them: the scripts with Git
// Bash in the folder, whole files written natively.
func TestClientWorkspaceTools(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("workspaces on a computer are Windows folders")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no Git Bash")
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte("{\n  \"scripts\": {\n    \"build\": \"echo built\"\n  }\n}\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "src", "main.go"), []byte("package main\n\nfunc handleLogin() {}\n"), 0o644)
	ctx := ai.WithClientDevice(ai.WithRequestID(context.Background(), "run1"), "device-0001")
	deps := &Deps{AI: backendService(t)}
	deps.clientExec = func(ctx context.Context, userID, deviceID, op string, args, out any) error {
		encoded, _ := json.Marshal(args)
		var input struct {
			Root, Script, File, Data string
		}
		_ = json.Unmarshal(encoded, &input)
		if !strings.EqualFold(filepath.Clean(input.Root), filepath.Clean(dir)) {
			return errors.New("not the granted folder: " + input.Root)
		}
		switch op {
		case "ws.sh":
			command := exec.CommandContext(ctx, sh, "-s")
			command.Dir = input.Root
			command.Stdin = strings.NewReader(input.Script)
			output, err := command.CombinedOutput()
			code := 0
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			} else if err != nil {
				return err
			}
			result, _ := json.Marshal(map[string]any{"output": string(output), "exitCode": code})
			return json.Unmarshal(result, out)
		case "ws.put":
			data, _ := base64.StdEncoding.DecodeString(input.Data)
			file := windowsFromBash(input.File)
			_ = os.MkdirAll(filepath.Dir(file), 0o755)
			return os.WriteFile(file, data, 0o644)
		}
		return errors.New("unknown op " + op)
	}
	opened, err := deps.wsOpen(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"root": dir}})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ws := opened.(map[string]any)["workspace"].(ai.Workspace)
	if ws.Backend != ai.WorkspaceOnClient || ws.DeviceID != "device-0001" || !windowsRootPattern.MatchString(ws.Root) || ws.Owner != "" {
		t.Fatalf("workspace = %+v", ws)
	}
	read, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "src/main.go"}))
	if err != nil || !strings.Contains(read.(map[string]any)["content"].(string), "handleLogin") {
		t.Fatalf("read = %+v, %v", read, err)
	}
	if _, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "../outside.txt"})); err == nil {
		t.Fatal("read outside the folder")
	}
	if _, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/main.go", "old": "func handleLogin() {}", "new": "func handleLogin() { check() }"})); err != nil {
		t.Fatalf("edit: %v", err)
	}
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": "web/新页面.html", "content": "<h1>你好</h1>\n"})); err != nil {
		t.Fatalf("write: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "web", "新页面.html")); string(data) != "<h1>你好</h1>\n" {
		t.Fatalf("written = %q", data)
	}
	grep, err := deps.codeGrep(ctx, wsCall(ws, map[string]any{"pattern": "check"}))
	if err != nil || !strings.Contains(toJSON(grep), "src/main.go") {
		t.Fatalf("grep = %v, %v", toJSON(grep), err)
	}
	run, err := deps.runCommand(ctx, wsCall(ws, map[string]any{"command": "echo from-$((1+1))"}))
	if err != nil || !strings.Contains(toJSON(run), "from-2") {
		t.Fatalf("run = %v, %v", toJSON(run), err)
	}
	if _, err := deps.wsRevert(ctx, wsCall(ws, map[string]any{})); err != nil {
		t.Fatalf("revert: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "src", "main.go")); strings.Contains(string(data), "check()") {
		t.Fatalf("revert left %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "web", "新页面.html")); !os.IsNotExist(err) {
		t.Fatal("revert left the new file")
	}
	// Host-only tools say so.
	if _, err := deps.hostWorkspace(ctx, wsCall(ws, map[string]any{})); !errors.Is(err, errClientWorkspaceTool) {
		t.Fatalf("host-only = %v", err)
	}
}

func toJSON(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
