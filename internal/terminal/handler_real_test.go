//go:build integration

package terminal

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

func TestRealWebShellWSSRoundTrip(t *testing.T) {
	host := os.Getenv("V4_SSH_HOST")
	username := os.Getenv("V4_SSH_USER")
	password := os.Getenv("V4_SSH_PASSWORD")
	fingerprint := os.Getenv("V4_SSH_FINGERPRINT")
	if host == "" || username == "" || password == "" || fingerprint == "" {
		t.Skip("set V4_SSH_HOST, V4_SSH_USER, V4_SSH_PASSWORD and V4_SSH_FINGERPRINT for real WebShell validation")
	}
	port, err := strconv.Atoi(os.Getenv("V4_SSH_PORT"))
	if err != nil || port == 0 {
		port = 22
	}
	credentialResolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = credentialResolver.Store("credential-1", username, password, ""); err != nil {
		t.Fatal(err)
	}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Address: host, SSHPort: port, ConnectionMode: "direct", CredentialID: "credential-1", Enabled: true}), nil)
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	session, _, err := authService.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = authService.SetSelectedHost(context.Background(), session.Token, "host-1"); err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Auth: authService, Service: &Service{Direct: remote.NewDirectResolver(access, credentialResolver), SSH: remote.NewSSHClient(remote.SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second}), HostKey: remote.NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): fingerprint})}, Connections: NewConnectionCounter(), HeartbeatInterval: 25 * time.Millisecond}
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	wsURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	wsURL.Scheme = "wss"
	wsURL.Path = "/"
	wsURL.RawQuery = "hostId=host-1&cols=120&rows=40"
	header := http.Header{}
	header.Add("Cookie", sessionCookie+"="+session.Token)
	dial := func() *websocket.Conn {
		ws, response, dialErr := (&websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}).Dial(wsURL.String(), header)
		if dialErr != nil {
			if response != nil {
				t.Fatalf("WebShell WSS connection failed: status=%d", response.StatusCode)
			}
			t.Fatalf("WebShell WSS connection failed: %v", dialErr)
		}
		return ws
	}
	ws := dial()
	defer ws.Close()
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "printf 'V4-WS-CHECK \\344\\270\\255\\346\\226\\207\\n'\n"}); err != nil {
		t.Fatal(err)
	}
	awaitOutput(t, ws, "V4-WS-CHECK")
	if err = ws.WriteJSON(map[string]any{"type": "resize", "cols": 100, "rows": 32}); err != nil {
		t.Fatal(err)
	}
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "sleep 10\n"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "\u0003printf 'V4-CTRL-C\\n'\n"}); err != nil {
		t.Fatal(err)
	}
	awaitOutput(t, ws, "V4-CTRL-C")
	second := dial()
	if err = second.WriteJSON(map[string]any{"type": "input", "data": "printf 'V4-SECOND-SESSION\\n'\n"}); err != nil {
		t.Fatal(err)
	}
	awaitOutput(t, second, "V4-SECOND-SESSION")
	if err = second.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ws.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		handler.Connections.mu.Lock()
		count := len(handler.Connections.clients)
		handler.Connections.mu.Unlock()
		if count == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	handler.Connections.mu.Lock()
	count := len(handler.Connections.clients)
	handler.Connections.mu.Unlock()
	if count != 0 {
		t.Fatalf("closed browser sessions leaked: %d", count)
	}
	ws = dial()
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "printf 'V4-RECONNECTED\\n'\n"}); err != nil {
		t.Fatal(err)
	}
	awaitOutput(t, ws, "V4-RECONNECTED")
	// The production default is verified separately; a short test interval proves the live Ping/Pong path.
	time.Sleep(100 * time.Millisecond)
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "printf 'V4-HEARTBEAT\\n'\n"}); err != nil {
		t.Fatal(err)
	}
	awaitOutput(t, ws, "V4-HEARTBEAT")
}

func awaitOutput(t *testing.T, ws *websocket.Conn, marker string) {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(12 * time.Second))
	for {
		_, payload, readErr := ws.ReadMessage()
		if readErr != nil {
			t.Fatalf("WebShell did not return PTY output for %s", marker)
		}
		var message struct {
			Data string `json:"data"`
		}
		if json.Unmarshal(payload, &message) == nil && strings.Contains(message.Data, marker) {
			return
		}
	}
}
