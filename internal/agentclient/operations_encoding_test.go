package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// A file in another encoding comes back with its raw bytes; UTF-8 text does
// not carry them.
func TestFileReadSendsRawBytesForOtherEncodings(t *testing.T) {
	root := t.TempDir()
	gbk := []byte{0xc4, 0xe3, 0xba, 0xc3} // 你好 in GBK
	if err := os.WriteFile(filepath.Join(root, "gbk.txt"), gbk, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "utf8.txt"), []byte("你好"), 0o600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "f", Purpose: "file"}, send)
	read := func(name string) map[string]any {
		op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "f", Payload: payload(protocol.FileRequest{Action: "read", Path: name, Length: 256})}, send)
		var result map[string]any
		frame := <-frames
		if err := json.Unmarshal(frame.Payload, &result); err != nil {
			t.Fatalf("%s: %s", name, frame.Payload)
		}
		return result
	}
	for len(frames) > 0 {
		<-frames
	}
	result := read("gbk.txt")
	var raw []byte
	encoded, _ := json.Marshal(result["raw"])
	if err := json.Unmarshal(encoded, &raw); err != nil || !bytes.Equal(raw, gbk) {
		t.Fatalf("raw %v %v", result["raw"], err)
	}
	if _, ok := read("utf8.txt")["raw"]; ok {
		t.Fatal("UTF-8 text carried raw bytes")
	}
}
