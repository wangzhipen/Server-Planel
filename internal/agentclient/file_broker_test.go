package agentclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestFileRequestsRunInBrokerExceptTemporaryDirectories(t *testing.T) {
	root := t.TempDir()
	policy := fileaccess.Policy{AllowedRoots: []string{root, "/tmp"}}
	agent := NewOperations(policy)
	broker := NewOperations(policy)
	var mu sync.Mutex
	relayed := []string{}
	agent.UseFileBroker(func(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
		var request protocol.FileRequest
		_ = json.Unmarshal(frame.Payload, &request)
		mu.Lock()
		relayed = append(relayed, frame.Type+":"+request.Action)
		mu.Unlock()
		broker.ServeBrokerFile(frame, send)
		return true
	})
	agent.fileSessions["s"] = struct{}{}
	var last protocol.TunnelFrame
	call := func(request protocol.FileRequest) map[string]any {
		agent.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "s", Payload: payload(request)}, func(frame protocol.TunnelFrame) error { last = frame; return nil })
		result := map[string]any{}
		_ = json.Unmarshal(last.Payload, &result)
		return result
	}
	target := filepath.Join(root, "site", "index.html")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	content := []byte("<h1>uploaded through the broker</h1>")
	data, _ := json.Marshal(content)
	if result := call(protocol.FileRequest{Action: "upload.begin", Path: target, Size: int64(len(content))}); result["success"] != true {
		t.Fatalf("begin: %v %s", result, last.Error)
	}
	if result := call(protocol.FileRequest{Action: "upload.chunk", Data: data}); result["success"] != true {
		t.Fatalf("chunk: %v %s", result, last.Error)
	}
	if result := call(protocol.FileRequest{Action: "upload.finalize"}); result["success"] != true {
		t.Fatalf("finalize: %v %s", result, last.Error)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != string(content) {
		t.Fatalf("uploaded content = %q, %v", got, err)
	}
	mu.Lock()
	if len(relayed) != 3 || relayed[0] != "data:upload.begin" || relayed[2] != "data:upload.finalize" {
		t.Fatalf("relayed frames = %v", relayed)
	}
	relayed = relayed[:0]
	mu.Unlock()
	call(protocol.FileRequest{Action: "capabilities"})
	mu.Lock()
	if len(relayed) != 0 {
		t.Fatalf("capabilities must stay local, relayed %v", relayed)
	}
	mu.Unlock()
	call(protocol.FileRequest{Action: "list", Path: "/tmp"})
	mu.Lock()
	defer mu.Unlock()
	if len(relayed) != 1 {
		t.Fatalf("/tmp must go through the broker, relayed %v", relayed)
	}
}
