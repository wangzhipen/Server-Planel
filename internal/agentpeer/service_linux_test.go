//go:build linux

package agentpeer

import (
	"os"
	"testing"
)

func TestServicePeerExcludesTerminalChildrenAndSharedAccounts(t *testing.T) {
	for _, tc := range []struct {
		output string
		pid    int32
		allow  bool
	}{
		{"User=server-panel-v8-agent\nMainPID=1234\n", 1234, true},
		{"User=server-panel-v8-agent\nMainPID=1234\n", 1235, false},
		{"User=server-panel-v4-agent\nMainPID=1234\n", 1234, false},
		{"User=root\nMainPID=1234\n", 1234, false},
		{"User=server-panel-v8-agent\nMainPID=0\n", 0, false},
		{"User=server-panel-v8-agent\nMainPID=invalid\n", 1234, false},
	} {
		if matchesService(tc.output, tc.pid) != tc.allow {
			t.Fatalf("unexpected service authorization for PID %d", tc.pid)
		}
	}
}

func TestTrustedUnitsRequireARootOwnedPrivateFile(t *testing.T) {
	previous := TrustedUnitsFile
	defer func() { TrustedUnitsFile = previous }()
	TrustedUnitsFile = t.TempDir() + "/missing"
	if units := trustedUnits(); len(units) != 1 || units[0] != primaryUnit {
		t.Fatalf("missing file: %v", units)
	}
	path := t.TempDir() + "/trusted-units"
	if err := os.WriteFile(path, []byte("server-panel-agent-prod.service\n/bin/sh\nserver-panel-agent-x.service; rm\n"), 0o664); err != nil {
		t.Fatal(err)
	}
	// WriteFile is subject to the umask; set the group-writable mode explicitly.
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	TrustedUnitsFile = path
	if units := trustedUnits(); len(units) != 1 {
		t.Fatalf("group-writable file must be ignored: %v", units)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	units := trustedUnits()
	if os.Geteuid() == 0 {
		if len(units) != 2 || units[1] != "server-panel-agent-prod.service" {
			t.Fatalf("root-owned file: %v", units)
		}
	} else if len(units) != 1 {
		t.Fatalf("a file not owned by root must be ignored: %v", units)
	}
}
