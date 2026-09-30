//go:build linux

package vmlab

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenValidatedSerialPTYTemporarilyTransfersAndRestoresOwnership(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to reproduce the constrained executor's CAP_CHOWN behavior")
	}
	if os.Getenv("VMLAB_REQUIRE_CHOWN_ONLY") == "1" {
		status, err := os.ReadFile("/proc/self/status")
		if err != nil {
			t.Fatalf("read process capability status: %v", err)
		}
		for _, name := range []string{"CapEff", "CapPrm", "CapBnd"} {
			found := ""
			for _, line := range strings.Split(string(status), "\n") {
				if strings.HasPrefix(line, name+":") {
					found = strings.TrimSpace(strings.TrimPrefix(line, name+":"))
					break
				}
			}
			if found != "0000000000000001" {
				t.Fatalf("expected only CAP_CHOWN in %s, got %q", name, found)
			}
		}
	}
	if path := os.Getenv("VMLAB_PTY_TEST_PATH"); path != "" {
		testOpenExistingSerialPTY(t, path)
		return
	}

	masterFD, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open PTY master: %v", err)
	}
	defer unix.Close(masterFD)
	if err := unix.IoctlSetPointerInt(masterFD, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("unlock PTY: %v", err)
	}
	ptyNumber, err := unix.IoctlGetInt(masterFD, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("get PTY number: %v", err)
	}
	path := fmt.Sprintf("/dev/pts/%d", ptyNumber)
	pathFD, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Skipf("open PTY slave path: %v", err)
	}
	defer unix.Close(pathFD)

	var original unix.Stat_t
	if err := unix.Fstat(pathFD, &original); err != nil {
		t.Fatalf("stat PTY slave: %v", err)
	}
	if original.Mode&unix.S_IFMT != unix.S_IFCHR {
		t.Fatalf("PTY slave is not a character device: mode %#o", original.Mode)
	}
	// Reproduce libvirt/QEMU assigning the slave to a different unprivileged
	// owner. The executor runs as root but has CAP_CHOWN and no DAC override.
	otherUID := uint32(65534)
	if otherUID == original.Uid {
		otherUID = 65533
	}
	if err := unix.Fchownat(pathFD, "", int(otherUID), int(original.Gid), unix.AT_EMPTY_PATH); err != nil {
		t.Skipf("set up QEMU-owned PTY fixture: %v", err)
	}
	defer func() {
		if err := unix.Fchownat(pathFD, "", int(original.Uid), int(original.Gid), unix.AT_EMPTY_PATH); err != nil {
			t.Errorf("restore PTY fixture owner: %v", err)
		}
	}()

	file, err := openValidatedSerialPTY(path)
	if err != nil {
		t.Fatalf("open validated serial PTY: %v", err)
	}
	if file == nil {
		t.Fatal("open validated serial PTY returned a nil file")
	}
	defer file.Close()

	var after unix.Stat_t
	if err := unix.Fstat(pathFD, &after); err != nil {
		t.Fatalf("stat PTY after open: %v", err)
	}
	if after.Dev != original.Dev || after.Ino != original.Ino {
		t.Fatalf("PTY inode changed: before %d:%d, after %d:%d", original.Dev, original.Ino, after.Dev, after.Ino)
	}
	if after.Uid != otherUID || after.Gid != original.Gid {
		t.Fatalf("PTY owner was not restored: got %d:%d, want %d:%d", after.Uid, after.Gid, otherUID, original.Gid)
	}
}

func testOpenExistingSerialPTY(t *testing.T, path string) {
	t.Helper()
	if !validSerialConsolePath(path) {
		t.Fatalf("test PTY path is not a valid libvirt console path")
	}
	pathFD, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatalf("open PTY path descriptor: %v", err)
	}
	defer unix.Close(pathFD)
	var before unix.Stat_t
	if err := unix.Fstat(pathFD, &before); err != nil {
		t.Fatalf("stat PTY before console open: %v", err)
	}
	file, err := openValidatedSerialPTY(path)
	if err != nil {
		t.Fatalf("open existing libvirt serial PTY: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Errorf("close serial PTY: %v", err)
	}
	var after unix.Stat_t
	if err := unix.Fstat(pathFD, &after); err != nil {
		t.Fatalf("stat PTY after console open: %v", err)
	}
	if after.Dev != before.Dev || after.Ino != before.Ino || after.Uid != before.Uid || after.Gid != before.Gid || after.Mode != before.Mode {
		t.Fatalf("PTY identity or ownership changed: before=%d:%d %d:%d %#o after=%d:%d %d:%d %#o", before.Dev, before.Ino, before.Uid, before.Gid, before.Mode, after.Dev, after.Ino, after.Uid, after.Gid, after.Mode)
	}
}

func TestOpenValidatedSerialPTYRejectsNonLibvirtPaths(t *testing.T) {
	for _, path := range []string{"/dev/null", "/tmp/pts/1", "/dev/pts/1/../2"} {
		if file, err := openValidatedSerialPTY(path); err == nil {
			if file != nil {
				_ = file.Close()
			}
			t.Errorf("openValidatedSerialPTY(%q) unexpectedly succeeded", path)
		}
	}
}

func TestLibvirtBackendOpenConsoleAgainstConfiguredVM(t *testing.T) {
	instanceID := os.Getenv("VMLAB_OPEN_CONSOLE_INSTANCE_ID")
	dataRoot := os.Getenv("VMLAB_OPEN_CONSOLE_DATA_ROOT")
	if instanceID == "" || dataRoot == "" {
		t.Skip("set VMLAB_OPEN_CONSOLE_INSTANCE_ID and VMLAB_OPEN_CONSOLE_DATA_ROOT for isolated-host verification")
	}
	stream, err := NewLibvirtBackend(dataRoot, nil).OpenConsole(t.Context(), instanceID)
	if err != nil {
		t.Fatalf("open configured VM serial console: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Errorf("close configured VM serial console: %v", err)
	}
}
