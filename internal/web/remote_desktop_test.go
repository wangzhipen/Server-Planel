package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	_ "modernc.org/sqlite"
)

func TestRemoteDesktopConnectCreatesBoundInMemorySessionAndClosesIt(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	identity, err := json.Marshal(protocol.Identity{RemoteDesktop: protocol.RemoteDesktop{Supported: true, PreferredProtocol: "vnc", AvailableProtocols: []string{"vnc"}}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = database.Exec(`INSERT INTO agents (agent_id,host_id,version,last_heartbeat_at,status,identity_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "agent-1", "host-1", "test", now, "online", identity, now, now); err != nil {
		t.Fatal(err)
	}
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	hostResolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), nil)
	remoteDesktop := remote.NewRemoteDesktopService(hostResolver, agent.NewRepository(database))
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hostResolver, Agents: agent.NewRepository(database), RemoteDesktop: remoteDesktop, StaticDir: filepath.Join("web", "static")}
	login, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/remote-desktop/connect", strings.NewReader(`{"hostId":"host-1","protocol":"vnc","credential":{"password":"test-only-secret"}}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: login.Token})
	response := httptest.NewRecorder()
	server := NewServer(services)
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "test-only-secret") {
		t.Fatalf("connect response=%d %s", response.Code, response.Body.String())
	}
	var result struct {
		Protocol remote.DesktopProtocol `json:"protocol"`
		URL      string                 `json:"url"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(result.URL)
	if err != nil || result.Protocol != remote.ProtocolVNC || parsed.Query().Get("desktopSessionId") == "" || strings.Contains(result.URL, "credential") {
		t.Fatalf("connect result=%#v url=%q err=%v", result, result.URL, err)
	}
	desktopID := parsed.Query().Get("desktopSessionId")
	session, err := remoteDesktop.Get("admin-1", desktopID)
	if err != nil || session.Credential.Password != "test-only-secret" || session.HostID != "host-1" {
		t.Fatalf("desktop session=%#v err=%v", session, err)
	}
	closeRequest := httptest.NewRequest(http.MethodDelete, "/api/v4/remote-desktop/sessions/"+url.PathEscape(desktopID), nil)
	closeRequest.AddCookie(&http.Cookie{Name: sessionCookie, Value: login.Token})
	closeResponse := httptest.NewRecorder()
	server.ServeHTTP(closeResponse, closeRequest)
	if closeResponse.Code != http.StatusNoContent {
		t.Fatalf("close response=%d %s", closeResponse.Code, closeResponse.Body.String())
	}
	if _, err = remoteDesktop.Get("admin-1", desktopID); err == nil {
		t.Fatal("closed desktop session remained available")
	}
}

func TestRemoteDesktopProductionRuntimeUsesCredentialFieldsAndRejectsRDPWithoutRenderer(t *testing.T) {
	template, err := os.ReadFile("remote_desktop_production.go")
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "js", "desktop-runtime.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"data-v4-desktop", "data-host-id=\"{{.Selected.ID}}\"", "data-desktop-rdp-username", "data-desktop-rdp-password", "data-desktop-rdp-domain", "data-desktop-advanced", ".desktop-frame{display:block;height:clamp(340px, calc(100vh - 260px), 960px)", ".desktop-screen{display:block;width:100%;height:100%"} {
		if !strings.Contains(string(template), marker) {
			t.Fatalf("remote desktop template missing %q", marker)
		}
	}
	for _, marker := range []string{"if (preferred !== 'vnc' && available.includes('vnc')) return 'vnc'", "if (selected === 'rdp')", "RDP 浏览器渲染器尚未配置，连接已安全拒绝", "desktopSessionId", "method: 'DELETE'"} {
		if !strings.Contains(string(runtime), marker) {
			t.Fatalf("remote desktop runtime missing %q", marker)
		}
	}
}
