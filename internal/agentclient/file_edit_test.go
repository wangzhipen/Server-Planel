package agentclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestFileConcurrentEditorsRejectStaleRevisionAtExecutor(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "draft.txt")
	if err := os.WriteFile(path, []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	op.fileSessions["a"] = struct{}{}
	op.fileSessions["b"] = struct{}{}
	results := make(chan protocol.TunnelFrame, 2)
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: id, Payload: payload(protocol.FileRequest{Action: "write", Path: path, ExpectedRevision: fileaccess.Revision([]byte("initial")), Data: mustJSON([]byte(id))})}, func(frame protocol.TunnelFrame) error { results <- frame; return nil })
		}(id)
	}
	wg.Wait()
	conflicts, successes := 0, 0
	for i := 0; i < 2; i++ {
		result := <-results
		if strings.Contains(result.Error, "FILE_CONFLICT") {
			conflicts++
		} else if result.Type == "data" {
			successes++
		} else {
			t.Fatalf("unexpected result: %+v", result)
		}
	}
	if conflicts != 1 || successes != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	content, err := os.ReadFile(path)
	if err != nil || (string(content) != "a" && string(content) != "b") {
		t.Fatalf("content=%q err=%v", content, err)
	}
	if err = guardedLocalWrite(path, []byte("unversioned"), ""); err == nil {
		t.Fatal("unversioned request replaced existing file")
	}
}

func TestFilePermissionsAreScopedValidatedAndReadBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission behavior requires Unix")
	}
	root := t.TempDir()
	path := filepath.Join(root, "permissions.txt")
	if err := os.WriteFile(path, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	op.fileSessions["file"] = struct{}{}
	var result protocol.TunnelFrame
	request := func(path, mode string) {
		op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "file", Payload: payload(protocol.FileRequest{Action: "chmod", Path: path, Mode: mode})}, func(frame protocol.TunnelFrame) error { result = frame; return nil })
	}
	request(path, "640")
	var value struct {
		Mode    string `json:"mode"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(result.Payload, &value); err != nil || !value.Success || value.Mode != "640" {
		t.Fatalf("result=%s error=%s", result.Payload, result.Error)
	}
	for _, mode := range []string{"4755", "777;id", "u+x"} {
		request(path, mode)
		if result.Type != "error" {
			t.Fatalf("accepted mode %q", mode)
		}
	}
	request(filepath.Join(root, "..", "outside"), "600")
	if result.Type != "error" {
		t.Fatal("outside path accepted")
	}
	request(root, "000")
	if result.Type != "error" {
		t.Fatal("allowed root permission changed")
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "untouched" {
		t.Fatal("permission change altered file content")
	}
}

func TestNoReplaceMoveRetainsSourceAndTarget(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("no-replace primitive unsupported")
	}
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	if err := os.WriteFile(from, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("target"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(from, to); err == nil {
		t.Fatal("replaced existing target")
	}
	for name, expected := range map[string]string{from: "source", to: "target"} {
		content, err := os.ReadFile(name)
		if err != nil || string(content) != expected {
			t.Fatalf("%s changed", name)
		}
	}
}

func TestAgentDownloadRejectsTruncatedSourceInsteadOfFinalizing(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "changing.bin")
	if err := os.WriteFile(path, make([]byte, 128<<10), 0600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	op.fileSessions["file"] = struct{}{}
	changed, failed, finalized := false, false, false
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "file", Payload: payload(protocol.FileRequest{Action: "download", Path: path, Length: 64 << 10})}, func(frame protocol.TunnelFrame) error {
		if frame.Type == "error" {
			failed = true
			return nil
		}
		var message struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal(frame.Payload, &message); err != nil {
			t.Fatal(err)
		}
		if message.Action == "download.finalize" {
			finalized = true
		}
		if message.Action == "download.chunk" && !changed {
			changed = true
			if err := os.Truncate(path, 1); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})
	if !changed || !failed || finalized {
		t.Fatalf("changed=%v failed=%v finalized=%v", changed, failed, finalized)
	}
}

func TestAgentDownloadStopsWhenTheSessionCloses(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "big.bin")
	if err := os.WriteFile(path, make([]byte, 640<<10), 0600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	op.fileSessions["file"] = struct{}{}
	chunks := 0
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "file", Payload: payload(protocol.FileRequest{Action: "download", Path: path, Length: 64 << 10})}, func(protocol.TunnelFrame) error {
		chunks++
		if chunks == 2 {
			op.mu.Lock()
			delete(op.fileSessions, "file")
			op.mu.Unlock()
		}
		return nil
	})
	if chunks != 2 {
		t.Fatalf("sent %d frames, want the Agent to stop after the close", chunks)
	}
}

func TestAgentUploadCannotTruncateAnExistingTarget(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "existing.txt")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	result := op.uploadBegin("upload", path, protocol.FileRequest{Size: 5})
	value, ok := result.(map[string]string)
	if !ok || value["error"] == "" {
		t.Fatalf("existing target accepted: %#v", result)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "keep" {
		t.Fatal("existing data truncated")
	}
}

func TestCancelResumedUploadRetainsOriginalFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "existing.txt")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	result := op.uploadBegin("upload", path, protocol.FileRequest{Size: 5, Offset: 4})
	if value, ok := result.(map[string]any); !ok || value["success"] != true {
		t.Fatalf("resume=%#v", result)
	}
	op.uploadCancel("upload")
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "keep" {
		t.Fatal("cancel removed original resumed file")
	}
}
