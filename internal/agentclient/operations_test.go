package agentclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestOperationsFileLifecycleUsesBoundedProtocolAndCanonicalPaths(t *testing.T) {
	root := t.TempDir()
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 16)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "mkdir", Path: "nested"})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "list", Path: root})}, send)
	var listed protocol.TunnelFrame
	for len(frames) > 0 {
		listed = <-frames
	}
	var entries []protocol.FileEntry
	if err := json.Unmarshal(listed.Payload, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != filepath.Join(root, "nested") {
		t.Fatalf("entries=%#v", entries)
	}

	data := []byte("hello 世界")
	sum := sha256.Sum256(data)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.begin", Path: "copy.txt", Size: int64(len(data))})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 0, Data: mustJSON(data)})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.finalize", Checksum: hex.EncodeToString(sum[:])})}, send)
	got, err := os.ReadFile(filepath.Join(root, "copy.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("got %q", got)
	}
}

func TestOperationsFileUploadRejectsOutOfOrderAndOversizedChunks(t *testing.T) {
	root := t.TempDir()
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	defer op.Handle(ctx, protocol.TunnelFrame{Type: "close", SessionID: "file-1"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.begin", Path: "copy.txt", Size: 4})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 1, Sequence: 0, Data: mustJSON([]byte("test"))})}, send)
	<-frames // opened
	<-frames // upload.begin acknowledgement
	response := <-frames
	var result map[string]string
	if err := json.Unmarshal(response.Payload, &result); err != nil || result["error"] != "upload offset is invalid" {
		t.Fatalf("out of order result=%s err=%v", response.Payload, err)
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 0, Sequence: 0, Data: mustJSON(make([]byte, 64*1024+1))})}, send)
	response = <-frames
	if err := json.Unmarshal(response.Payload, &result); err != nil || result["error"] != "upload chunk exceeds protocol limit" {
		t.Fatalf("oversized result=%s err=%v", response.Payload, err)
	}
}

func payload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

func TestOperationsIgnoreServerControlFrames(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	for _, frameType := range []string{"error", "closed", "opened", "pong"} {
		called := false
		op.Handle(context.Background(), protocol.TunnelFrame{Type: frameType, SessionID: "closed-session"}, func(protocol.TunnelFrame) error {
			called = true
			return nil
		})
		if called {
			t.Fatalf("server control frame %q generated a response", frameType)
		}
	}
}

func TestFixedOperationCommandRejectsArbitraryNamesAndRequiresConfirmation(t *testing.T) {
	if _, _, err := fixedOperationCommand(protocol.OperationRequest{Area: "services", Action: "status", Name: "sshd;rm -rf /"}); err == nil {
		t.Fatal("unsafe service name must be rejected")
	}
	if _, _, err := fixedOperationCommand(protocol.OperationRequest{Area: "processes", Action: "terminate", PID: 1}); err == nil {
		t.Fatal("process termination must require confirmation")
	}
	if command, args, err := fixedOperationCommand(protocol.OperationRequest{Area: "ports", Action: "list"}); err != nil || command == "" || len(args) == 0 {
		t.Fatalf("fixed port command = %q %#v, %v", command, args, err)
	}
}
