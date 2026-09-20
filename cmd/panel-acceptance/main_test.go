package main

import (
	"strings"
	"testing"
)

func TestMarkerCommandKeepsRoleAndTimestampFieldsSeparate(t *testing.T) {
	command := markerCommand("PANEL_NODE")
	if strings.Count(command, "role=PANEL_NODE") != 1 {
		t.Fatalf("marker command role field = %q", command)
	}
	if strings.Contains(command, "timestamp=PANEL_NODE") {
		t.Fatalf("marker command copied role into timestamp: %q", command)
	}
	if !strings.Contains(command, "timestamp=%s") || !strings.Contains(command, "date -u +%Y-%m-%dT%H:%M:%SZ") {
		t.Fatalf("marker command does not format UTC timestamp: %q", command)
	}
}

func TestValidateRemotePathKeepsTransfersInsideAcceptanceRoot(t *testing.T) {
	valid, err := validateRemotePath("/tmp/server-panel-acceptance/probe.txt")
	if err != nil || valid != "/tmp/server-panel-acceptance/probe.txt" {
		t.Fatalf("valid acceptance path = %q, %v", valid, err)
	}
	for _, candidate := range []string{
		"/etc/passwd",
		"/tmp/server-panel-acceptance/../etc/passwd",
		"/tmp/server-panel-acceptance//../../etc/passwd",
		"/tmp/server-panel-acceptance",
		"relative.txt",
	} {
		if _, err := validateRemotePath(candidate); err == nil {
			t.Fatalf("remote path %q unexpectedly accepted", candidate)
		}
	}
}

func TestRuntimeCommandUsesUnitMainPIDWithoutDumpingProcessSecrets(t *testing.T) {
	for _, expected := range []string{
		"systemctl show \"$svc\" -p MainPID",
		"/-/ready",
		"/api/v1/targets?state=active",
		"/api/v1/query?query=up",
		"sqlite_fd_matches",
		"/tmp/server-panel-acceptance",
	} {
		if !strings.Contains(runtimeCommand, expected) {
			t.Fatalf("runtime command missing %q", expected)
		}
	}
	if !strings.Contains(fileSmokeCommand, "symlink_escape=REJECTED") || !strings.Contains(fileSmokeCommand, "cleanup=TRAP") {
		t.Fatalf("file smoke command does not prove cleanup and symlink escape handling")
	}
	for _, forbidden := range []string{"/proc/$pid/cmdline", "/proc/$pid/environ", "shadow", "PRIVATE KEY"} {
		if strings.Contains(runtimeCommand, forbidden) {
			t.Fatalf("runtime command would expose forbidden source %q", forbidden)
		}
	}
}
