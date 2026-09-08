package terminal

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

func TestWebShellRejectsUnauthorizedHostBeforeSSH(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	session, _, err := authService.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	if err = authService.SetSelectedHost(context.Background(), session.Token, "host-a"); err != nil {
		t.Fatal(err)
	}
	credentialsResolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	if err != nil {
		t.Fatal(err)
	}
	direct := remote.NewDirectResolver(hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Address: "192.0.2.10", SSHPort: 22, ConnectionMode: "direct", Enabled: true}), nil), credentialsResolver)
	handler := &Handler{Auth: authService, Service: &Service{Direct: direct, SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: acceptAnyHostKey}, Connections: NewConnectionCounter()}
	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL, _ := url.Parse(server.URL)
	wsURL.Scheme = "ws"
	wsURL.RawQuery = "hostId=host-a"
	headers := http.Header{}
	headers.Add("Cookie", sessionCookie+"="+session.Token)
	_, response, err := websocket.DefaultDialer.Dial(wsURL.String(), headers)
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("WebSocket denial = response:%v err:%v", response, err)
	}
}

func TestWebShellRejectsHostIDThatDiffersFromSessionSelection(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	session, _, err := authService.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	if err = authService.SetSelectedHost(context.Background(), session.Token, "host-a"); err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Auth: authService, Service: &Service{}, Connections: NewConnectionCounter()}
	request := httptest.NewRequest(http.MethodGet, "/ws/v4/terminal?hostId=host-b", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("different selected host = %d", response.Code)
	}
}

func TestV8WebShellUsesExplicitAuthorizedHostContext(t *testing.T) {
	if got, err := resolveHostID("/ws/v8/terminal", "", "host-a"); err != nil || got != "host-a" {
		t.Fatalf("v8 host context = %q, %v", got, err)
	}
	if _, err := resolveHostID("/ws/v8/terminal", "host-a", ""); err == nil {
		t.Fatal("expected missing V8 host id to be rejected")
	}
}

func TestWebShellHeartbeatDefaultsToTwentyFiveSeconds(t *testing.T) {
	if got := (&Handler{}).heartbeatInterval(); got != 25*time.Second {
		t.Fatalf("heartbeat interval = %v", got)
	}
}

func acceptAnyHostKey(string, net.Addr, ssh.PublicKey) error { return nil }
