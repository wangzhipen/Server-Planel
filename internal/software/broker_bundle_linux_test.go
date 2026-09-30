//go:build linux

package software

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrokerReleaseRejectsWritableParentsAndSymlinks(t *testing.T) {
	if err := protectedBrokerFile("/etc/passwd"); err != nil {
		t.Fatalf("protected regular file rejected: %v", err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "broker")
	if err := os.WriteFile(file, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := protectedBrokerFile(file); err == nil {
		t.Fatal("release beneath writable temporary root accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Fatal(err)
	}
	if err := protectedBrokerFile(link); err == nil {
		t.Fatal("symlink release accepted")
	}
}
