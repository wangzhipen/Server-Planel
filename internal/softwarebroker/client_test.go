package softwarebroker

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestMissingSocketAndUnexpectedFileCannotReportInstallable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.sock")
	r := protocol.SoftwareRequest{Operation: "preflight", Software: "supervisor", Version: "system"}
	response, handled := Request(context.Background(), path, r)
	if handled || response.Success {
		t.Fatalf("missing socket: %+v handled=%v", response, handled)
	}
	if err := os.WriteFile(path, []byte("unexpected"), 0600); err != nil {
		t.Fatal(err)
	}
	response, handled = Request(context.Background(), path, r)
	if !handled || response.Success || response.Error == "" {
		t.Fatalf("unexpected file: %+v handled=%v", response, handled)
	}
}
