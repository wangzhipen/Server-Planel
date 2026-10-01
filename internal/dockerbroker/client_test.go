package dockerbroker

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestClientOnlyFallsBackWhenSocketIsAbsent(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.sock")
	_, handled := Request(context.Background(), missing, protocol.DockerRequest{Action: "status"})
	if handled {
		t.Fatal("absent broker socket must permit read-only legacy probe")
	}
	regularFile := filepath.Join(t.TempDir(), "not-a-socket")
	if err := os.WriteFile(regularFile, []byte("not socket"), 0600); err != nil {
		t.Fatal(err)
	}
	response, handled := Request(context.Background(), regularFile, protocol.DockerRequest{Action: "status"})
	if !handled || response.Error == "" {
		t.Fatalf("existing non-socket path should fail closed: %+v handled=%v", response, handled)
	}
}

func TestClientPreservesOnlyKnownSafePolicyRejection(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(protocol.DockerResponse{Error: "Path-based Compose is restricted to acceptance fixtures; use a managed Compose project request"})
	}))
	server.Listener = listener
	server.Start()
	defer server.Close()

	response, handled := Request(context.Background(), socket, protocol.DockerRequest{Action: "compose_up", ComposeFile: "/home/ubuntu/.local/share/server-panel/compose/apps/compose.yml", Confirm: true})
	if !handled || response.Error != "Path-based Compose is restricted to acceptance fixtures; use a managed Compose project request" {
		t.Fatalf("safe policy rejection was lost: response=%+v handled=%v", response, handled)
	}
}
