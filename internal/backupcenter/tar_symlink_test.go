package backupcenter

import (
	"archive/tar"
	"errors"
	"strings"
	"testing"
)

// Acceptance 2026-11-23 (bug 35): a backup of /tmp holds a link to an
// absolute path (another service's socket); the archive is intact.
func TestTarHeaderAbsoluteLink(t *testing.T) {
	link := &tar.Header{Name: "tmp/agent.sock", Typeflag: tar.TypeSymlink, Linkname: "/usr/local/share/agent/agent.sock"}
	if err := validateTarHeader(link); err != nil {
		t.Fatalf("absolute link refused: %v", err)
	}
	escape := &tar.Header{Name: "../etc/passwd", Typeflag: tar.TypeReg}
	err := validateTarHeader(escape)
	if !errors.Is(err, ErrUnsafePath) || !strings.Contains(err.Error(), "../etc/passwd") {
		t.Fatalf("escaping name: %v", err)
	}
	if err := validateTarHeader(&tar.Header{Name: "tmp/fifo", Typeflag: tar.TypeFifo}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("fifo: %v", err)
	}
}
