package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	_ "modernc.org/sqlite"
)

func TestHostLogAuditSummaryAndVerify(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	services := NewTestServices()
	services.Database = db
	server := NewServer(services)
	service := server.services.LogAudit
	if service == nil {
		t.Fatal("log audit is not wired")
	}
	at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	if _, err = service.Ingest(context.Background(), "host-1", []protocol.LogSourceState{{Source: "journald", Epoch: "e1"}}, []protocol.LogEvent{
		{Source: "journald", Seq: 1, Kind: "login_failure", Time: at, Actor: "root", Origin: "198.51.100.4", Outcome: "failure"},
		{Source: "journald", Seq: 2, Kind: "login_success", Time: at, Actor: "deploy", Origin: "203.0.113.2", Outcome: "success"},
	}); err != nil {
		t.Fatal(err)
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response
	}
	response := call(http.MethodGet, "/api/v8/hosts/host-1/log-audit")
	if response.Code != http.StatusOK {
		t.Fatalf("summary %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Supported bool `json:"supported"`
		Summary   struct {
			LoginFailure  int `json:"loginFailure"`
			LoginSuccess  int `json:"loginSuccess"`
			FailedOrigins []struct {
				Value string `json:"value"`
			} `json:"failedOrigins"`
		} `json:"summary"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Supported || body.Summary.LoginFailure != 1 || body.Summary.LoginSuccess != 1 || len(body.Summary.FailedOrigins) != 1 {
		t.Fatalf("summary body: %s", response.Body.String())
	}
	response = call(http.MethodPost, "/api/v8/hosts/host-1/log-audit/verify")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"intact":true`) {
		t.Fatalf("verify %d: %s", response.Code, response.Body.String())
	}
	response = call(http.MethodGet, "/api/v8/log-audit/events?hostId=host-1&kind=login_failure")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"total":1`) {
		t.Fatalf("events %d: %s", response.Code, response.Body.String())
	}
	if response = call(http.MethodGet, "/api/v8/hosts/other/log-audit"); response.Code == http.StatusOK && strings.Contains(response.Body.String(), "loginFailure\":1") {
		t.Fatal("another host's events leaked")
	}
}

func TestAgentLogsRequiresAnAuthenticatedAgent(t *testing.T) {
	db, _ := sql.Open("sqlite", ":memory:")
	defer db.Close()
	services := NewTestServices()
	services.Database = db
	server := NewServer(services)
	payload, _ := json.Marshal(protocol.LogsRequest{Envelope: protocol.Envelope{ProtocolVersion: protocol.Version, AgentID: "a", HostID: "host-1", AgentVersion: "v", Timestamp: time.Now().Format(time.RFC3339)}, Sources: []protocol.LogSourceState{{Source: "journald", Epoch: "e"}}})
	request := httptest.NewRequest(http.MethodPost, "/agent/v8/logs", strings.NewReader(string(payload)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Agent forged")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatalf("a forged Agent was accepted: %s", response.Body.String())
	}
}

func TestAuditTimelineTraceAndEventDetail(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	services := NewTestServices()
	services.Database = db
	server := NewServer(services)
	service := server.services.LogAudit
	ctx := context.Background()
	sent := time.Now().UTC().Add(-2 * time.Minute)
	if err = service.RecordDispatch(ctx, logaudit.Dispatch{CommandID: "cmd-1", HostID: "host-1", UserID: "admin", TraceID: "req-trace-1", Purpose: "operations", Summary: "exec root: useradd backup", SentAt: sent}); err != nil {
		t.Fatal(err)
	}
	at := sent.Add(2 * time.Second).Format(time.RFC3339Nano)
	if _, err = service.Ingest(ctx, "host-1", []protocol.LogSourceState{{Source: "journald", Epoch: "e1"}}, []protocol.LogEvent{
		{Source: "journald", Seq: 1, Kind: "account_created", Time: at, Actor: "root", Target: "backup", Outcome: "success", Message: "new user: name=backup"},
		{Source: "journald", Seq: 2, Kind: "login_failure", Time: at, Actor: "root", Origin: "198.51.100.4", Outcome: "failure"},
	}); err != nil {
		t.Fatal(err)
	}
	session, _, err := services.Auth.Login(ctx, "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) map[string]any {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	timeline := get("/api/v8/audit/timeline?layer=host&since=1d")
	items, _ := timeline["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("timeline items: %v", timeline)
	}
	var created map[string]any
	for _, raw := range items {
		item := raw.(map[string]any)
		host := item["host"].(map[string]any)
		if host["kind"] == "account_created" {
			created = item
		}
	}
	attribution, _ := created["attribution"].(map[string]any)
	if attribution["kind"] != "panel" || attribution["traceId"] != "req-trace-1" {
		t.Fatalf("account creation not attributed to the panel command: %v", created)
	}
	trace := get("/api/v8/audit/trace/req-trace-1")
	if dispatches, _ := trace["dispatches"].([]any); len(dispatches) != 1 {
		t.Fatalf("trace dispatches: %v", trace)
	}
	if events, _ := trace["hostEvents"].([]any); len(events) != 1 {
		t.Fatalf("trace host events: %v", trace)
	}
	id := created["host"].(map[string]any)["id"].(string)
	detail := get("/api/v8/log-audit/events/" + id)
	if dispatch, _ := detail["dispatch"].(map[string]any); dispatch["commandId"] != "cmd-1" {
		t.Fatalf("event detail: %v", detail)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v8/audit/trace/req-unknown", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("an unknown request answered %d", response.Code)
	}
}
