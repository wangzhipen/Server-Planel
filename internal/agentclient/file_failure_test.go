package agentclient

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFileFailureGivesTheReason(t *testing.T) {
	dir := t.TempDir()
	_, err := os.Open(filepath.Join(dir, "missing.txt"))
	if got := fileFailure("read", err); got != "file read failed: not found" {
		t.Fatalf("missing file = %q", got)
	}
	if runtime.GOOS != "windows" {
		file, openErr := os.Open(dir)
		if openErr != nil {
			t.Fatal(openErr)
		}
		_, readErr := file.Read(make([]byte, 8))
		_ = file.Close()
		if got := fileFailure("read", readErr); got != "file read failed: is a directory" {
			t.Fatalf("directory = %q", got)
		}
	}
	if got := fileFailure("write", os.ErrPermission); got != "file write failed: permission denied" {
		t.Fatalf("permission = %q", got)
	}
	if got := fileFailure("write", nil); got != "file write failed" {
		t.Fatalf("no error = %q", got)
	}
}
