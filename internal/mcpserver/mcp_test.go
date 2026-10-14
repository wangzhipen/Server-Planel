package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
	service := ai.NewService(db, ai.Config{})
	if err := service.Ready(); err != nil {
		t.Fatal(err)
	}
	service.SetLocalTools(func(context.Context, string, string, string, string) []ai.LocalTool {
		return []ai.LocalTool{
			{Name: "host_metrics", ReadOnly: true, Description: "metrics", Parameters: map[string]any{"type": "object"}, Run: func(_ context.Context, call ai.LocalCall) (any, error) {
				return map[string]any{"cpu": 12.5, "host": call.HostID}, nil
			}},
			{Name: "host_service_action", Risk: "L2", Description: "restart", Run: func(context.Context, ai.LocalCall) (any, error) { return "restarted", nil }},
			{Name: "host_exec", Risk: "L2", Description: "shell", NeedsConfirm: func(arguments map[string]any) bool { return arguments["command"] != "df -h" }, RiskFor: func(arguments map[string]any) string {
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
	if strings.Join(names, ",") != "host_metrics,host_exec" {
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
	refused := rpcCall(t, server.URL, operateToken, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"host_exec","arguments":{"command":"rm -rf /srv"}}}`)
	if refused["result"].(map[string]any)["isError"] != true {
		t.Fatalf("L3 is never run over MCP: %v", refused)
	}

	// The panel's client talks to the panel's server like any MCP server.
	client := &Client{AI: service}
	view, err := client.Save(context.Background(), External{Name: "self", URL: server.URL, Enabled: true, Headers: map[string]string{"Authorization": "Bearer " + readToken}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tested, err := client.Test(context.Background(), view.ID)
	if err != nil || tested.ServerName != "server-panel" || len(tested.ToolNames) != 2 {
		t.Fatalf("test = %+v err=%v", tested, err)
	}
	external := client.Tools(context.Background(), "admin")
	if len(external) != 0 {
		// host_metrics has readOnlyHint=true and is the only read-only tool.
		if len(external) != 1 || !external[0].ReadOnly {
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
