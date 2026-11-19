package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestRelayRebindOnlyAfterHostDeletion(t *testing.T) {
	for _, state := range []string{"deleted", "enabled", "disabled"} {
		t.Run(state, func(t *testing.T) {
			calls := 0
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["previousAgentId"] == "old-agent" && body["previousHostId"] == "old-host" {
					if state != "deleted" {
						t.Error("existing host was replaced")
					}
					w.Write([]byte(`{"relayCredential":"new-secret"}`))
					return
				}
				w.WriteHeader(http.StatusConflict)
				w.Write([]byte(`{"error":"DUPLICATE_DEVICE_IDENTITY","previousAgentId":"old-agent","previousHostId":"old-host"}`))
			}))
			defer relay.Close()
			repo := hosts.NewMemoryRepository()
			if state != "deleted" {
				repo = hosts.NewMemoryRepository(hosts.Host{ID: "old-host", Enabled: state == "enabled"})
			}
			services := NewTestServices()
			services.Hosts = hosts.NewAccessResolver(repo, nil)
			panel := NewServer(services)
			value, err := panel.requestRelayRegistration(context.Background(), relay.URL, []byte(`{"agentId":"new-agent","hostId":"new-host","machineId":"machine"}`), true)
			if state == "deleted" {
				if err != nil || value != "new-secret" || calls != 2 {
					t.Fatalf("rebind %q %v calls=%d", value, err, calls)
				}
			} else if err == nil || calls != 1 {
				t.Fatalf("existing host bypassed %v calls=%d", err, calls)
			}
		})
	}
}

func TestWindowsInstallCommandPropagatesInstallerFailure(t *testing.T) {
	t.Setenv("PANEL_V4_WINDOWS_AGENT_URI", "http://panel.example/agent.exe")
	t.Setenv("PANEL_V4_WINDOWS_AGENT_SHA256", strings.Repeat("a", 64))
	command := NewServer(NewTestServices()).windowsInstallCommand(httptest.NewRequest("GET", "http://panel.example/", nil), "token", "host-id", "agent-id")
	for _, required := range []string{"$ErrorActionPreference='Stop'", "if ($LASTEXITCODE -ne 0)", "finally { Remove-Item -LiteralPath", "-HostId 'host-id'", "-AgentId 'agent-id'"} {
		if !strings.Contains(command, required) {
			t.Fatalf("missing %q", required)
		}
	}
}

// Pasted into PowerShell 7 or a non-administrator window the command must
// say what to do instead of failing inside a closing elevated window, and
// Windows PowerShell 5.1 must parse the bootstrap in any code page.
func TestWindowsInstallCommandWorksInEveryPowerShell(t *testing.T) {
	t.Setenv("PANEL_V4_WINDOWS_AGENT_URI", "http://panel.example/agent.exe")
	t.Setenv("PANEL_V4_WINDOWS_AGENT_SHA256", strings.Repeat("a", 64))
	t.Chdir("../..")
	command := NewServer(NewTestServices()).windowsInstallCommand(httptest.NewRequest("GET", "http://panel.example/", nil), "token", "", "")
	for _, required := range []string{"IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)", "SecurityProtocolType]::Tls12", "$PSVersionTable.PSVersion.Major -ge 6", "Get-FileHash -Algorithm SHA256 -LiteralPath $p", "& powershell.exe -NoProfile"} {
		if !strings.Contains(command, required) {
			t.Fatalf("missing %q in %s", required, command)
		}
	}
	body, err := os.ReadFile("deploy/agent/install-windows.ps1")
	if err != nil {
		t.Fatal(err)
	}
	for index, char := range string(body) {
		if char > 0x7e || (char < 0x20 && char != '\n' && char != '\r' && char != '\t') {
			t.Fatalf("install-windows.ps1 has a non-ASCII character at byte %d", index)
		}
	}
}
