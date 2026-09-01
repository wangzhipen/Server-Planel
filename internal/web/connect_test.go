package web

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func TestCredentialAPIStoresSecretsServerSideAndReturnsReferenceOnly(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	auditStore := &webAuditStore{}
	services := Services{Auth: auth.NewService(store, time.Hour), Credentials: resolver, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil), Audit: audit.NewService(auditStore)}
	session, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/credentials", strings.NewReader(`{"username":"root","password":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), "secret") {
		t.Fatalf("credential response=%d %s", response.Code, response.Body.String())
	}
	var body struct {
		Credential credentials.Public `json:"credential"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Credential.ID == "" {
		t.Fatalf("credential body=%s err=%v", response.Body.String(), err)
	}
	secret, err := resolver.Resolve(body.Credential.ID)
	if err != nil || secret.Password != "secret" || secret.Username != "root" {
		t.Fatalf("server-side secret=%#v err=%v", secret, err)
	}
	publicRequest := httptest.NewRequest(http.MethodGet, "/api/v8/credentials", nil)
	publicRequest.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	publicResponse := httptest.NewRecorder()
	NewServer(services).ServeHTTP(publicResponse, publicRequest)
	if publicResponse.Code != http.StatusOK || !strings.Contains(publicResponse.Body.String(), body.Credential.ID) || strings.Contains(publicResponse.Body.String(), "secret") {
		t.Fatalf("public credential response=%d %s", publicResponse.Code, publicResponse.Body.String())
	}
	if len(auditStore.events) != 1 || auditStore.events[0].Action != "credential.create" || auditStore.events[0].Target != "managed-value" || auditStore.events[0].Message != "stored" {
		t.Fatalf("credential audit=%#v", auditStore.events)
	}
	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/v4/credentials/"+body.Credential.ID, nil)
	deleteRequest.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	deleteResponse := httptest.NewRecorder()
	NewServer(services).ServeHTTP(deleteResponse, deleteRequest)
	if deleteResponse.Code != http.StatusOK || strings.Contains(deleteResponse.Body.String(), "secret") {
		t.Fatalf("credential delete response=%d %s", deleteResponse.Code, deleteResponse.Body.String())
	}
	if _, err := resolver.Resolve(body.Credential.ID); err == nil {
		t.Fatal("deleted credential still resolves")
	}
	if len(auditStore.events) != 2 || auditStore.events[1].Action != "credential.delete" || auditStore.events[1].Target != "managed-value" {
		t.Fatalf("credential delete audit=%#v", auditStore.events)
	}
}

func TestV8CredentialLifecyclePassesGatewayPolicy(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	services := Services{Auth: auth.NewService(store, time.Hour), Credentials: resolver, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil)}
	session, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	request := httptest.NewRequest(http.MethodPost, "/api/v8/credentials", strings.NewReader(`{"username":"v8-root","password":"v8-secret"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), "v8-secret") {
		t.Fatalf("v8 create response=%d %s", response.Code, response.Body.String())
	}
	var body struct {
		Credential struct {
			ID string `json:"id"`
		} `json:"credential"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Credential.ID == "" {
		t.Fatalf("v8 credential body=%s err=%v", response.Body.String(), err)
	}
	request = httptest.NewRequest(http.MethodPatch, "/api/v8/credentials/"+body.Credential.ID, strings.NewReader(`{"username":"v8-root","privateKey":"v8-private"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "v8-private") {
		t.Fatalf("v8 update response=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodDelete, "/api/v8/credentials/"+body.Credential.ID, nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "v8-private") {
		t.Fatalf("v8 delete response=%d %s", response.Code, response.Body.String())
	}
}

func TestServersPageUsesLiveConnectRuntimeControls(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/servers", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, "data-v4-connect") || !strings.Contains(body, `data-host-id="host-1"`) || !strings.Contains(body, "/static/js/production-connect-runtime.js") || !strings.Contains(body, "/static/generated/v8-hosts-api.js") || !strings.Contains(body, "/static/js/v8-hosts-runtime.js") {
		t.Fatalf("connect page=%d %s", response.Code, body)
	}
	if strings.Contains(body, `id="btnTestConn" type="button" disabled`) || strings.Contains(body, `id="btnSaveConn" type="button" disabled`) {
		t.Fatalf("connect actions remain disabled: %s", body)
	}
	for _, marker := range []string{"sshDesktopPort", "sshMonitorBackend", "agentMetricCpu", "agentMetricMemory", "agentMetricDisk", "agentMetricNetwork", "agentMetricUptime", "agentRemoteUser", "agentRemotePassword"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("Connect control %q is missing", marker)
		}
	}
}

func TestAgentStatusAPIIsHostScoped(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	identity, _ := json.Marshal(protocol.Identity{Hostname: "linux-test", OS: "linux"})
	if _, err = database.Exec(`INSERT INTO agents (agent_id,host_id,version,last_heartbeat_at,status,identity_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "agent-1", "host-1", "v4", now, "online", identity, now, now); err != nil {
		t.Fatal(err)
	}
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Linux", Address: "192.0.2.1", ConnectionMode: "agent", Enabled: true}, hosts.Host{ID: "host-2", Name: "Other", Address: "192.0.2.2", ConnectionMode: "agent", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member": {"host-1"}}), Agents: agent.NewRepository(database)}
	session, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-1/agent", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "linux-test") {
		t.Fatalf("agent status=%d %s", response.Code, response.Body.String())
	}
	denied := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-2/agent", nil)
	denied.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	deniedResponse := httptest.NewRecorder()
	NewServer(services).ServeHTTP(deniedResponse, denied)
	if deniedResponse.Code != http.StatusForbidden {
		t.Fatalf("denied agent status=%d", deniedResponse.Code)
	}
}
