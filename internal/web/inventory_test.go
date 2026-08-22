package web

import (
	"context"
	"crypto/sha256"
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
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	_ "modernc.org/sqlite"
)

func TestInventoryAPIUsesHostAccessResolver(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(
		hosts.Host{ID: "allowed", Name: "Linux", OS: "linux", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "denied", Name: "Other", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "direct", Name: "Direct", OS: "linux", ConnectionMode: "direct", Enabled: true},
	), map[string][]string{"member": {"allowed", "direct"}})
	items := inventory.NewMemoryStore()
	service := inventory.NewService(items)
	if err := service.Replace(context.Background(), "allowed", []inventory.Item{{Category: "system", Key: "hostname", Value: "linux-lab", UpdatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'online',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	identity, _ := json.Marshal(protocol.Identity{OS: "linux", Capabilities: []string{"inventory"}})
	if _, err = database.Exec(`INSERT INTO agents (agent_id,host_id,credential_hash,version,last_heartbeat_at,status,identity_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?)`, "agent-allowed", "allowed", "", "v5", now, "online", identity, now, now); err != nil {
		t.Fatal(err)
	}
	authService := auth.NewService(store, time.Hour)
	session, _, err := authService.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(Services{Auth: authService, Hosts: access, Agents: agent.NewRepository(database), Inventory: service})
	request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/allowed/inventory", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "linux-lab") {
		t.Fatalf("allowed inventory=%d %s", response.Code, response.Body.String())
	}
	denied := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/denied/inventory", nil)
	denied.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	deniedResponse := httptest.NewRecorder()
	server.ServeHTTP(deniedResponse, denied)
	if deniedResponse.Code != http.StatusForbidden {
		t.Fatalf("denied inventory=%d %s", deniedResponse.Code, deniedResponse.Body.String())
	}
	page := httptest.NewRequest(http.MethodGet, "/hosts/allowed/overview", nil)
	page.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	pageResponse := httptest.NewRecorder()
	server.ServeHTTP(pageResponse, page)
	if pageResponse.Code != http.StatusOK || strings.Count(pageResponse.Body.String(), "/static/js/inventory-runtime.js") != 1 {
		t.Fatalf("inventory overview page=%d scriptCount=%d", pageResponse.Code, strings.Count(pageResponse.Body.String(), "/static/js/inventory-runtime.js"))
	}
	directPage := httptest.NewRequest(http.MethodGet, "/hosts/direct/overview", nil)
	directPage.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	directResponse := httptest.NewRecorder()
	server.ServeHTTP(directResponse, directPage)
	if directResponse.Code != http.StatusOK || strings.Contains(directResponse.Body.String(), "/static/js/inventory-runtime.js") {
		t.Fatalf("direct host must not render Linux inventory page=%d", directResponse.Code)
	}
	if _, err = database.Exec(`UPDATE agents SET identity_json=? WHERE agent_id=?`, `{}`, "agent-allowed"); err != nil {
		t.Fatal(err)
	}
	legacyPage := httptest.NewRequest(http.MethodGet, "/hosts/allowed/overview", nil)
	legacyPage.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	legacyResponse := httptest.NewRecorder()
	server.ServeHTTP(legacyResponse, legacyPage)
	if legacyResponse.Code != http.StatusOK || strings.Contains(legacyResponse.Body.String(), "/static/js/inventory-runtime.js") {
		t.Fatalf("legacy Agent without inventory capability must not render overview script=%d", legacyResponse.Code)
	}
}

func TestAgentInventoryEndpointAuthenticatesAndStoresSnapshot(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'online',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("agent-credential"))
	credentialHash := base64.RawURLEncoding.EncodeToString(hash[:])
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = database.Exec(`INSERT INTO agents (agent_id,host_id,credential_hash,version,last_heartbeat_at,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "agent-1", "allowed", credentialHash, "v5", now, "online", now, now); err != nil {
		t.Fatal(err)
	}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "allowed", ConnectionMode: "agent", Enabled: true}), nil)
	service := inventory.NewService(inventory.NewMemoryStore())
	auditStore := &webAuditStore{}
	server := NewServer(Services{Hosts: access, Agents: agent.NewRepository(database), Audit: audit.NewService(auditStore), Inventory: service})
	identity, _ := json.Marshal(protocol.Identity{OS: "linux", Capabilities: []string{"inventory"}})
	if _, err = database.Exec(`UPDATE agents SET identity_json=? WHERE agent_id=?`, identity, "agent-1"); err != nil {
		t.Fatal(err)
	}
	payload := protocol.InventoryRequest{Envelope: protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "v5", AgentID: "agent-1", HostID: "allowed", Timestamp: now}, Inventory: []protocol.InventoryItem{{Category: "system", Key: "hostname", Value: "linux-agent"}}}
	body, _ := json.Marshal(payload)
	request := httptest.NewRequest(http.MethodPost, "/agent/v4/inventory", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Agent agent-credential")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"accepted":1`) {
		t.Fatalf("agent inventory=%d %s", response.Code, response.Body.String())
	}
	items, err := service.List(context.Background(), "allowed")
	if err != nil || len(items) != 1 || items[0].Value != "linux-agent" {
		t.Fatalf("stored inventory=%#v err=%v", items, err)
	}
	if len(auditStore.events) != 1 || auditStore.events[0].Action != "host.inventory.discover" || auditStore.events[0].Target != "source=agent" {
		t.Fatalf("discovery audit=%#v", auditStore.events)
	}
	request = httptest.NewRequest(http.MethodPost, "/agent/v4/inventory", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Agent agent-credential")
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || len(auditStore.events) != 2 || auditStore.events[1].Action != "host.inventory.refresh" {
		t.Fatalf("refresh audit response=%d audits=%#v", response.Code, auditStore.events)
	}
	if _, err = database.Exec(`UPDATE agents SET identity_json=? WHERE agent_id=?`, `{}`, "agent-1"); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/agent/v4/inventory", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Agent agent-credential")
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("missing capability response=%d %s", response.Code, response.Body.String())
	}
}
