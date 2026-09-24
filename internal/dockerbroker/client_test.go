package dockerbroker

import (
	"context"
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
