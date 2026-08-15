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
	handler := &Handler{Auth: authService, Service: &Service{Direct: remote.NewDirectResolver(access, credentialResolver), SSH: remote.NewSSHClient(remote.SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second}), HostKey: remote.NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): fingerprint})}, Connections: NewConnectionCounter()}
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
	ws, response, err := (&websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}).Dial(wsURL.String(), header)
	if err != nil {
		if response != nil {
			t.Fatalf("WebShell WSS connection failed: status=%d", response.StatusCode)
		}
		t.Fatalf("WebShell WSS connection failed: %v", err)
	}
	defer ws.Close()
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "printf 'V4-WS-CHECK\\n'\n"}); err != nil {
		t.Fatal(err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		_, payload, readErr := ws.ReadMessage()
		if readErr != nil {
			t.Fatal("WebShell did not return PTY output")
		}
		var message struct {
			Data string `json:"data"`
		}
		if json.Unmarshal(payload, &message) == nil && strings.Contains(message.Data, "V4-WS-CHECK") {
			return
		}
	}
}
