//go:build linux

package agentpeer

import "testing"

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
