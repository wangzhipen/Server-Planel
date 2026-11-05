package mcpserver

import (
	"context"
	"encoding/json"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRepairMCPResourceHonorsTokenHostScope(t *testing.T) {
	s := testService(t)
	_, err := s.SaveReport(context.Background(), ai.Report{ID: "fixture-report", HostID: "outside-host", Kind: "inspection", Title: "outside", Content: "OUTSIDE_SCOPE_FIXTURE"})
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := s.CreateMCPToken(context.Background(), "u1", "fixture", "restricted", "read", time.Hour, ai.MCPTokenPolicy{Hosts: []string{"allowed-host"}, Tools: []string{"host_metrics"}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(&Server{AI: s, User: func(context.Context, string) (string, string, error) { return "fixture", "admin", nil }})
	defer server.Close()
	reply := rpcCall(t, server.URL, secret, `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"panel://reports/fixture-report"}}`)
	raw, _ := json.Marshal(reply)
	if strings.Contains(string(raw), "OUTSIDE_SCOPE_FIXTURE") {
		t.Error("host/tool restricted MCP token read another host's report through resources/read")
	}
}
func TestRepairMCPTaskCapacityDoesNotOrphanRunningTasks(t *testing.T) {
	store := &taskStore{items: map[string]*task{}}
	canceled := 0
	for i := 0; i <= maxTasks; i++ {
		id := string(rune(1000 + i))
		store.items[id] = &task{id: id, status: "running", stop: func() { canceled++ }}
	}
	store.prune()
	if len(store.items) < maxTasks+1 && canceled == 0 {
		t.Errorf("running tasks removed from registry without cancellation: retained=%d original=%d", len(store.items), maxTasks+1)
	}
}
func TestRepairExternalMCPRedirectDoesNotForwardCustomSecret(t *testing.T) {
	captured := make(chan string, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured <- r.Header.Get("X-Api-Key")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
	}))
	defer origin.Close()
	c := &Client{}
	_, _ = c.rpc(context.Background(), External{ID: "redirect", URL: origin.URL, Headers: map[string]string{"X-Api-Key": "fixture-only"}}, "tools/list", nil)
	select {
	case value := <-captured:
		if value != "" {
			t.Error("custom credential header forwarded to another origin")
		}
	default:
	}
}
func TestRepairExternalMCPRejectsMismatchedResponseID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":999999,"result":{"wrong":true}}`))
	}))
	defer server.Close()
	c := &Client{}
	_, err := c.rpc(context.Background(), External{ID: "wrong-id", URL: server.URL}, "tools/list", nil)
	if err == nil {
		t.Error("JSON response ID did not match request ID but result was accepted")
	}
}
func TestRepairExternalMCPToolNamesRemainDistinct(t *testing.T) {
	s := testService(t)
	c := &Client{AI: s}
	server := External{ID: "fixture", Name: "fixture", URL: "http://127.0.0.1:1", Enabled: true}
	if err := c.store(context.Background(), []External{server}); err != nil {
		t.Fatal(err)
	}
	readOnly := true
	a, b := remoteTool{Name: "search-files"}, remoteTool{Name: "search_files"}
	a.Annotations.ReadOnlyHint = &readOnly
	b.Annotations.ReadOnlyHint = &readOnly
	c.listings = map[string]listing{"fixture": {at: time.Now(), tools: []remoteTool{a, b}}}
	tools := c.Tools(context.Background(), "admin")
	if len(tools) != 2 {
		t.Fatalf("tools=%d", len(tools))
	}
	if tools[0].Name == tools[1].Name {
		t.Error("two different external tool names have the same AI tool identity")
	}
}
func TestRepairDisabledExternalMCPStopsPreviouslyListedTool(t *testing.T) {
	called := make(chan struct{}, 3)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		if m.Method == "tools/call" {
			called <- struct{}{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"content": []any{}}})
	}))
	defer remote.Close()
	s := testService(t)
	c := &Client{AI: s}
	server := External{ID: "fixture", Name: "fixture", URL: remote.URL, Enabled: true}
	if err := c.store(context.Background(), []External{server}); err != nil {
		t.Fatal(err)
	}
	readOnly := true
	tool := remoteTool{Name: "read_fixture"}
	tool.Annotations.ReadOnlyHint = &readOnly
	c.listings = map[string]listing{"fixture": {at: time.Now(), tools: []remoteTool{tool}}}
	tools := c.Tools(context.Background(), "admin")
	server.Enabled = false
	if _, err := c.Save(context.Background(), server, nil); err != nil {
		t.Fatal(err)
	}
	_, _ = tools[0].Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin"})
	if len(called) > 0 {
		t.Error("tool advertised before disable still reached disabled external MCP")
	}
}

func TestRepairMCPFullCapacityRefusesBeforeStarting(t *testing.T) {
	store := &taskStore{items: map[string]*task{}}
	for i := 0; i < maxTasks; i++ {
		id := string(rune(1000 + i))
		store.items[id] = &task{id: id, status: "running"}
	}
	item := store.start("fixture", "fixture", func(context.Context) (any, error) { t.Error("over-capacity task ran"); return nil, nil })
	if item != nil || len(store.items) != maxTasks {
		t.Fatal("running task admission was not bounded")
	}
}
