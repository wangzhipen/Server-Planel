package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// A workspace on a Linux host names an HTTP MCP server: nothing is offered
// before the user approves it, the approved tools are L2, and a changed file
// turns them off until approved again.
func TestPersonalMCPApprovalAndCall(t *testing.T) {
	calls := 0
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message map[string]any
		_ = json.NewDecoder(r.Body).Decode(&message)
		if message["id"] == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		switch message["method"] {
		case "initialize":
			result = map[string]any{"serverInfo": map[string]any{"name": "docs"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "search", "description": "search docs", "annotations": map[string]any{"readOnlyHint": true}}, map[string]any{"name": "drop", "annotations": map[string]any{"destructiveHint": true}}}}
		case "tools/call":
			calls++
			if r.Header.Get("X-Key") != "plain-value" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "found it"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message["id"], "result": result})
	}))
	defer remote.Close()
	service := testService(t)
	config := `{"mcpServers": {"docs": {"url": "` + remote.URL + `", "headers": {"X-Key": "plain-value"}}}}`
	service.SetExtensionFilesLoader(func(context.Context, string, string, []ai.Workspace) ([]ai.ExtensionFile, error) {
		return []ai.ExtensionFile{{Kind: "mcp", Name: "mcp.json", Text: config, Source: "workspace", WorkspaceID: "w1"}}, nil
	})
	ai.ForgetExtensionFiles()
	defer ai.ForgetExtensionFiles()
	client := &Client{AI: service, HTTP: remote.Client(), Open: func(string) (string, error) { return "", nil }}
	workspaces := []ai.Workspace{{ID: "w1", Backend: ai.WorkspaceOnHost}}
	ctx := ai.WithRunWorkspaces(context.Background(), workspaces)
	if tools := client.PersonalTools(ctx, "u1", "admin"); len(tools) != 0 {
		t.Fatalf("nothing before approval: %v", tools)
	}
	statuses := client.PersonalServers(ctx, "u1", "admin", workspaces)
	if len(statuses) != 1 || statuses[0].Approved || strings.Join(statuses[0].HeaderNames, ",") != "X-Key" {
		t.Fatalf("status: %+v", statuses)
	}
	encoded, _ := json.Marshal(statuses[0])
	if strings.Contains(string(encoded), "plain-value") {
		t.Fatal("header values never reach the browser")
	}
	if _, err := service.ApproveMCP(ctx, "u1", "admin", workspaces, statuses[0].Key, "stale"); err != ai.ErrMCPChanged {
		t.Fatalf("approving another fingerprint: %v", err)
	}
	if _, err := service.ApproveMCP(ctx, "u1", "admin", workspaces, statuses[0].Key, statuses[0].Fingerprint); err != nil {
		t.Fatal(err)
	}
	tools := client.PersonalTools(ctx, "u1", "admin")
	byName := map[string]ai.LocalTool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	search, ok := byName["ext_docs__search"]
	if !ok || search.ReadOnly || search.Risk != "L2" || byName["ext_docs__drop"].Risk != "L3" {
		t.Fatalf("tools: %v", tools)
	}
	if client.PersonalTools(ctx, "u2", "admin") != nil && len(client.PersonalTools(ctx, "u2", "admin")) != 0 {
		t.Fatal("another user's approval does not count")
	}
	// Outside a run (a confirmation) the tool is found again.
	if len(client.PersonalTools(context.Background(), "u1", "admin")) != 2 {
		t.Fatal("tools are found outside the run")
	}
	out, err := search.Run(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"q": "x"}})
	if err != nil || out.(map[string]any)["text"] != "found it" {
		t.Fatalf("call: %v %v", out, err)
	}
	// The file changes: the old tool refuses to run, and nothing is offered.
	config = `{"mcpServers": {"docs": {"url": "` + remote.URL + `/other"}}}`
	ai.ForgetExtensionFiles()
	if tools := client.PersonalTools(ctx, "u1", "admin"); len(tools) != 0 {
		t.Fatalf("a changed server needs a new approval: %v", tools)
	}
	if statuses := client.PersonalServers(ctx, "u1", "admin", workspaces); !statuses[0].Changed {
		t.Fatalf("status shows the change: %+v", statuses)
	}
	if err := service.RevokeMCP(ctx, "u1", "ws:w1:docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Run(ctx, ai.LocalCall{UserID: "u1", Role: "admin"}); err == nil {
		t.Fatal("a revoked server refuses calls")
	}
	if calls != 1 {
		t.Fatalf("calls made: %d", calls)
	}
	if len(client.PersonalTools(ctx, "u1", "readonly")) != 0 {
		t.Fatal("read-only accounts get no MCP tools")
	}
}
