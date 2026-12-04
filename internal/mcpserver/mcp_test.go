package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	_ "modernc.org/sqlite"
)

func testService(t *testing.T) *ai.Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	service := ai.NewService(db, ai.Config{ResolveUser: func(context.Context, string) (string, error) { return "admin", nil }})
	if err := service.Ready(); err != nil {
		t.Fatal(err)
	}
	service.SetLocalTools(func(context.Context, string, string, string, string) []ai.LocalTool {
		return []ai.LocalTool{
			{Name: "host_metrics", ReadOnly: true, Description: "metrics", Parameters: map[string]any{"type": "object", "properties": map[string]any{"hostId": map[string]any{"type": "string"}}}, Run: func(_ context.Context, call ai.LocalCall) (any, error) {
				return map[string]any{"cpu": 12.5, "host": call.HostID}, nil
			}},
			{Name: "host_service_action", Risk: "L2", Description: "restart", Run: func(context.Context, ai.LocalCall) (any, error) { return "restarted", nil }},
			{Name: "host_exec", Risk: "L2", Description: "shell", Parameters: map[string]any{"type": "object", "properties": map[string]any{"hostId": map[string]any{"type": "string"}, "command": map[string]any{"type": "string"}}}, NeedsConfirm: func(arguments map[string]any) bool { return arguments["command"] != "df -h" }, RiskFor: func(arguments map[string]any) string {
				if strings.HasPrefix(arguments["command"].(string), "rm -rf") {
					return "L3"
				}
				return "L2"
			}, Run: func(_ context.Context, call ai.LocalCall) (any, error) {
				return "ran " + call.Arguments["command"].(string), nil
			}},
		}
	})
	return service
}

func rpcCall(t *testing.T, url, token, body string) map[string]any {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var decoded map[string]any
	_ = json.NewDecoder(response.Body).Decode(&decoded)
	return decoded
}

func TestServerScopesAndClientRoundTrip(t *testing.T) {
	service := testService(t)
	user := func(context.Context, string) (string, string, error) { return "admin", "admin", nil }
	server := httptest.NewServer(&Server{AI: service, User: user})
	defer server.Close()

	_, readToken, err := service.CreateMCPToken(context.Background(), "u1", "admin", "cursor", "read", 0)
	if err != nil {
		t.Fatal(err)
	}
	if response, _ := http.Post(server.URL, "application/json", strings.NewReader(`{}`)); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d", response.StatusCode)
	}
	listed := rpcCall(t, server.URL, readToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools := listed["result"].(map[string]any)["tools"].([]any)
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "host_metrics,host_exec,ai_agent_run,mcp_task_status,mcp_task_cancel,mcp_approval_status" {
		t.Fatalf("read scope lists %v", names)
	}
	denied := rpcCall(t, server.URL, readToken, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"host_exec","arguments":{"command":"systemctl restart nginx"}}}`)
	if denied["result"].(map[string]any)["isError"] != true {
		t.Fatalf("a change with a read token must fail: %v", denied)
	}

	_, operateToken, _ := service.CreateMCPToken(context.Background(), "u1", "admin", "agent", "operate", 0)
	ran := rpcCall(t, server.URL, operateToken, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"host_exec","arguments":{"command":"systemctl restart nginx"}}}`)
	if ran["result"].(map[string]any)["isError"] != false {
		t.Fatalf("operate token runs L2: %v", ran)
	}
	// L3 never runs straight away: it waits for an administrator.
	held3 := rpcCall(t, server.URL, operateToken, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"host_exec","arguments":{"command":"rm -rf /srv"}}}`)
	if data := held3["result"].(map[string]any)["structuredContent"].(map[string]any)["data"].(map[string]any); data["status"] != "pending_approval" || data["risk"] != "L3" {
		t.Fatalf("L3 must wait for approval: %v", held3)
	}

	// The panel's client talks to the panel's server like any MCP server.
	client := &Client{AI: service}
	view, err := client.Save(context.Background(), External{Name: "self", URL: server.URL, Enabled: true, Headers: map[string]string{"Authorization": "Bearer " + readToken}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tested, err := client.Test(context.Background(), view.ID)
	if err != nil || tested.ServerName != "server-panel" || len(tested.ToolNames) != 6 {
		t.Fatalf("test = %+v err=%v", tested, err)
	}
	external := client.Tools(context.Background(), "admin")
	if len(external) != 0 {
		// host_metrics, ai_agent_run and the three task/approval helpers are read-only.
		if len(external) != 5 || !external[0].ReadOnly {
			t.Fatalf("external tools = %+v", external)
		}
		result, err := external[0].Run(context.Background(), ai.LocalCall{Arguments: map[string]any{"hostId": "h1"}})
		if err != nil || !strings.Contains(result.(map[string]any)["text"].(string), "12.5") {
			t.Fatalf("external call = %v err=%v", result, err)
		}
	} else {
		t.Fatal("expected the read-only external tool")
	}
	if views := client.Servers(context.Background()); len(views) != 1 || len(views[0].Headers) != 1 || views[0].External.Headers != nil {
		t.Fatalf("header values must not reach the browser: %+v", views)
	}
}

func mustResult(t *testing.T, response map[string]any) map[string]any {
	t.Helper()
	result, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", response)
	}
	return result
}

// A token's policy narrows it: hosts, tools, addresses and rate; changes can
// wait for an administrator; slow calls run in the background; resources
// and prompts are listed; results share one shape.
func TestTokenPolicyApprovalTasksResourcesPrompts(t *testing.T) {
	service := testService(t)
	user := func(context.Context, string) (string, string, error) { return "admin", "admin", nil }
	panel := &Server{AI: service, User: user}
	server := httptest.NewServer(panel)
	defer server.Close()
	ctx := context.Background()

	// Hosts: a host-bound token loses fleet tools and other hosts.
	_, hostToken, err := service.CreateMCPToken(ctx, "u1", "admin", "web01 only", "operate", 0, ai.MCPTokenPolicy{Hosts: []string{"h1"}})
	if err != nil {
		t.Fatal(err)
	}
	listed := mustResult(t, rpcCall(t, server.URL, hostToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))["tools"].([]any)
	for _, tool := range listed {
		if tool.(map[string]any)["name"] == "host_service_action" {
			t.Fatal("a tool without hostId is listed for a host-bound token")
		}
	}
	other := mustResult(t, rpcCall(t, server.URL, hostToken, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"host_metrics","arguments":{"hostId":"h2"}}}`))
	if other["isError"] != true || !strings.Contains(other["content"].([]any)[0].(map[string]any)["text"].(string), "HOST_NOT_ALLOWED") {
		t.Fatalf("other host allowed: %v", other)
	}
	own := mustResult(t, rpcCall(t, server.URL, hostToken, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"host_metrics","arguments":{"hostId":"h1"}}}`))
	structured := own["structuredContent"].(map[string]any)
	if own["isError"] != false || structured["ok"] != true || structured["summary"] == "" || structured["data"].(map[string]any)["host"] != "h1" {
		t.Fatalf("own host: %v", own)
	}

	// Addresses: the test client comes from loopback.
	_, ipToken, _ := service.CreateMCPToken(ctx, "u1", "admin", "office", "read", 0, ai.MCPTokenPolicy{AllowedIPs: []string{"10.0.0.0/8"}})
	request, _ := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	request.Header.Set("Authorization", "Bearer "+ipToken)
	if response, _ := http.DefaultClient.Do(request); response.StatusCode != http.StatusForbidden {
		t.Fatalf("outside address: %d", response.StatusCode)
	}
	if _, _, err := service.CreateMCPToken(ctx, "u1", "admin", "bad", "read", 0, ai.MCPTokenPolicy{AllowedIPs: []string{"not-an-ip"}}); err == nil {
		t.Fatal("an unparseable address was accepted")
	}

	// Rate.
	_, slowToken, _ := service.CreateMCPToken(ctx, "u1", "admin", "slow", "read", 0, ai.MCPTokenPolicy{RatePerMinute: 2})
	for i := 0; i < 2; i++ {
		rpcCall(t, server.URL, slowToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	}
	if limited := rpcCall(t, server.URL, slowToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); limited["error"] == nil {
		t.Fatalf("rate limit not applied: %v", limited)
	}

	// Approval: the change waits, its administrator hears of it (a link to
	// the list, nothing that approves), then it runs once approved.
	var announced []string
	service.SetConfirmationHooks(ai.ConfirmationHooks{Notify: func(userID, title, text, link string) { announced = append(announced, userID+" "+link+" "+text) }})
	token, approvalToken, _ := service.CreateMCPToken(ctx, "u1", "admin", "careful", "operate", 0, ai.MCPTokenPolicy{Approval: true})
	held := mustResult(t, rpcCall(t, server.URL, approvalToken, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"host_exec","arguments":{"hostId":"h1","command":"systemctl restart nginx"}}}`))
	data := held["structuredContent"].(map[string]any)["data"].(map[string]any)
	if data["status"] != "pending_approval" {
		t.Fatalf("change was not held: %v", held)
	}
	approvalID := data["approvalId"].(string)
	if len(announced) != 1 || !strings.HasPrefix(announced[0], "u1 /mcp?tab=approvals ") || !strings.Contains(announced[0], "host_exec") || strings.Contains(announced[0], approvalID) {
		t.Fatalf("the waiting change was not announced as expected: %q", announced)
	}
	if _, err := service.DecideMCPApproval(ctx, approvalID, true, "admin"); err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	for i := 0; i < 50; i++ {
		status = mustResult(t, rpcCall(t, server.URL, approvalToken, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mcp_approval_status","arguments":{"approvalId":"`+approvalID+`"}}}`))["structuredContent"].(map[string]any)["data"].(map[string]any)
		if status["status"] == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// An approved change comes back with its check and undo facts (A6).
	result, _ := status["result"].(map[string]any)
	if status["status"] != "done" || !strings.Contains(fmt.Sprint(result["result"]), "ran systemctl restart nginx") || result["changeId"] == nil {
		t.Fatalf("approved change: %v", status)
	}
	if _, err := service.MCPApprovalFor(ctx, "another-token", approvalID); err == nil {
		t.Fatal("another token can read the approval")
	}
	_ = token

	// Async: start, then poll.
	started := mustResult(t, rpcCall(t, server.URL, hostToken, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"host_metrics","arguments":{"hostId":"h1","async":true}}}`))
	taskID := started["structuredContent"].(map[string]any)["data"].(map[string]any)["taskId"].(string)
	var task map[string]any
	for i := 0; i < 50; i++ {
		task = mustResult(t, rpcCall(t, server.URL, hostToken, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"mcp_task_status","arguments":{"taskId":"`+taskID+`"}}}`))["structuredContent"].(map[string]any)["data"].(map[string]any)
		if task["status"] != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if task["status"] != "done" {
		t.Fatalf("task: %v", task)
	}
	if foreign := mustResult(t, rpcCall(t, server.URL, approvalToken, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"mcp_task_status","arguments":{"taskId":"`+taskID+`"}}}`)); foreign["isError"] != true {
		t.Fatal("another token can read the task")
	}

	// Resources and prompts.
	resources := mustResult(t, rpcCall(t, server.URL, approvalToken, `{"jsonrpc":"2.0","id":7,"method":"resources/list"}`))["resources"].([]any)
	if len(resources) < 4 {
		t.Fatalf("resources: %v", resources)
	}
	prompts := mustResult(t, rpcCall(t, server.URL, approvalToken, `{"jsonrpc":"2.0","id":8,"method":"prompts/list"}`))["prompts"].([]any)
	if len(prompts) < 5 {
		t.Fatalf("prompts: %v", prompts)
	}
	prompt := mustResult(t, rpcCall(t, server.URL, approvalToken, `{"jsonrpc":"2.0","id":9,"method":"prompts/get","params":{"name":"disk_full","arguments":{"hostId":"h1"}}}`))
	text := prompt["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(text, "h1") {
		t.Fatalf("prompt: %v", prompt)
	}
}
