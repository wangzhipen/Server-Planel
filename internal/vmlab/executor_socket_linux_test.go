//go:build linux

package vmlab

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareExecutorSocketRemovesOnlyAnOwnedStaleSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "executor.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := prepareExecutorSocket(path); err != nil {
		t.Fatalf("prepare stale socket: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("stale socket still exists: %v", err)
	}
}

func TestPrepareExecutorSocketPreservesLiveAndNonSocketPaths(t *testing.T) {
	root := t.TempDir()
	activePath := filepath.Join(root, "active.sock")
	listener, err := net.Listen("unix", activePath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := prepareExecutorSocket(activePath); err == nil {
		t.Fatal("active socket was accepted as stale")
	}
	if info, err := os.Lstat(activePath); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("active socket was removed or replaced: info=%v err=%v", info, err)
	}

	filePath := filepath.Join(root, "regular-file")
	if err := os.WriteFile(filePath, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareExecutorSocket(filePath); err == nil {
		t.Fatal("regular file was accepted as an executor socket")
	}
	if contents, err := os.ReadFile(filePath); err != nil || string(contents) != "keep" {
		t.Fatalf("non-socket path changed: contents=%q err=%v", contents, err)
	}
}
