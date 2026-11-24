package trial

import (
	"strings"
	"testing"
)

func TestRenderHostGuardScriptLinuxAllKinds(t *testing.T) {
	kinds := []HostGuardKind{HostGuardFirewall, HostGuardSSH, HostGuardNetwork, HostGuardAgentConfig}
	for _, kind := range kinds {
		script, err := RenderHostGuardScript(HostGuardSpec{
			ID:            "guard-001",
			Kind:          kind,
			OS:            "linux",
			TimeoutSecond: 120,
		})
		if err != nil {
			t.Fatalf("kind %s failed: %v", kind, err)
		}
		if !strings.HasPrefix(script, "#!/bin/sh\n") {
			t.Fatalf("kind %s missing sh shebang", kind)
		}
		for _, want := range []string{"arm)", "confirm)", "revert)", "status)", `TIMEOUT="120"`} {
			if !strings.Contains(script, want) {
				t.Fatalf("kind %s script missing %q", kind, want)
			}
		}
	}
}

func TestRenderHostGuardScriptWindowsAllKinds(t *testing.T) {
	kinds := []HostGuardKind{HostGuardFirewall, HostGuardSSH, HostGuardNetwork, HostGuardAgentConfig}
	for _, kind := range kinds {
		script, err := RenderHostGuardScript(HostGuardSpec{
			ID:            "win-guard-001",
			Kind:          kind,
			OS:            "windows",
			TimeoutSecond: 90,
		})
		if err != nil {
			t.Fatalf("windows kind %s failed: %v", kind, err)
		}
		for _, want := range []string{`param([ValidateSet("arm","confirm","revert","status")]`, "$Timeout  = 90", "Restore-Snapshot"} {
			if !strings.Contains(script, want) {
				t.Fatalf("windows kind %s script missing %q", kind, want)
			}
		}
	}
}

func TestHostGuardValidationRejectsInjection(t *testing.T) {
	bad := []HostGuardSpec{
		{ID: "bad;rm -rf /", Kind: HostGuardFirewall, OS: "linux"},
		{ID: "valid-01", Kind: HostGuardSSH, OS: "linux", TargetPath: "/etc/ssh/sshd_config; id"},
		{ID: "valid-02", Kind: HostGuardAgentConfig, OS: "linux", ServiceName: "agent;reboot"},
		{ID: "valid-03", Kind: HostGuardFirewall, OS: "linux", TimeoutSecond: 10},
		{ID: "valid-04", Kind: HostGuardFirewall, OS: "linux", TimeoutSecond: 9999},
		{ID: "valid-05", Kind: HostGuardNetwork, OS: "linux", TargetPath: "relative/path"},
	}
	for _, spec := range bad {
		if _, err := RenderHostGuardScript(spec); err == nil {
			t.Fatalf("expected validation error for %+v", spec)
		}
	}
}
