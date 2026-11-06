package agentclient

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestFileClipboardPreservesAllowedRootsBeforeNativeWrite(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "owned.txt")
	os.WriteFile(allowed, []byte("clipboard"), 0600)
	outside := filepath.Join(t.TempDir(), "denied.txt")
	os.WriteFile(outside, []byte("denied"), 0600)
	operations := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	calls := 0
	operations.clipboardFiles = func(ctx context.Context, action string, paths []string) ([]string, error) {
		calls++
		if action != "write" || len(paths) != 1 || paths[0] != allowed {
			t.Fatalf("native call %s %v", action, paths)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing deadline")
		}
		return nil, nil
	}
	if _, err := operations.fileClipboard(protocol.FileRequest{Action: "clipboard.write", Paths: []string{outside}}); err == nil || calls != 0 {
		t.Fatalf("outside root write %v calls=%d", err, calls)
	}
	if _, err := operations.fileClipboard(protocol.FileRequest{Action: "clipboard.write", Paths: []string{allowed, outside}}); err == nil || calls != 0 {
		t.Fatalf("partial clipboard write %v calls=%d", err, calls)
	}
	entries, err := operations.fileClipboard(protocol.FileRequest{Action: "clipboard.write", Paths: []string{allowed}})
	if err != nil || calls != 1 || len(entries) != 1 || entries[0].Size != 9 {
		t.Fatalf("write entries=%v error=%v calls=%d", entries, err, calls)
	}
}

func TestFileClipboardReadCannotDisclosePathsOutsidePolicy(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private.txt")
	os.WriteFile(outside, []byte("private"), 0600)
	operations := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	operations.clipboardFiles = func(context.Context, string, []string) ([]string, error) { return []string{outside}, nil }
	if entries, err := operations.fileClipboard(protocol.FileRequest{Action: "clipboard.read"}); err == nil || len(entries) != 0 {
		t.Fatalf("private path disclosed: %v %v", entries, err)
	}
	operations.clipboardFiles = func(context.Context, string, []string) ([]string, error) { return []string{}, nil }
	entries, err := operations.fileClipboard(protocol.FileRequest{Action: "clipboard.read"})
	if err != nil || len(entries) != 0 {
		t.Fatalf("empty clipboard: %v %v", entries, err)
	}
	if _, err := operations.fileClipboard(protocol.FileRequest{Action: "clipboard.read", Paths: []string{root}}); err == nil {
		t.Fatal("read accepted caller paths")
	}
}
