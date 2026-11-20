package web

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func checkStatus(result agentDiagnosis, key string) string {
	for _, check := range result.Checks {
		if check.Key == key {
			return check.Status
		}
	}
	return ""
}

func TestDiagnoseAgent(t *testing.T) {
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	linux := hosts.Host{ID: "h1", Address: "10.0.0.5", OS: "ubuntu", SSHPort: 22, Enabled: true}
	windows := hosts.Host{ID: "h2", Address: "10.0.0.6", OS: "Windows Server 2022", Enabled: true}

	t.Run("never registered", func(t *testing.T) {
		result := diagnoseAgent(linux, agent.Record{}, false, reachResult{Port: 22, Open: true}, "http://panel:8080", now)
		if checkStatus(result, "registered") != "fail" || !strings.Contains(result.Verdict, "not installed") {
			t.Fatalf("unexpected %+v", result)
		}
	})
	t.Run("online", func(t *testing.T) {
		record := agent.Record{AgentID: "a", Status: "online", LastHeartbeat: now.Add(-5 * time.Second), Version: "8.1"}
		result := diagnoseAgent(linux, record, true, reachResult{Port: 22, Open: true}, "", now)
		if checkStatus(result, "heartbeat") != "ok" || !strings.Contains(result.Verdict, "working") {
			t.Fatalf("unexpected %+v", result)
		}
	})
	t.Run("host up but agent silent", func(t *testing.T) {
		record := agent.Record{AgentID: "a", Status: "offline", LastHeartbeat: now.Add(-2 * time.Hour)}
		result := diagnoseAgent(linux, record, true, reachResult{Port: 22, Refused: true}, "http://panel:8080", now)
		if checkStatus(result, "heartbeat") != "fail" || checkStatus(result, "reach") != "ok" || !strings.Contains(result.Verdict, "machine is up") {
			t.Fatalf("unexpected %+v", result)
		}
		joined := ""
		for _, command := range result.Commands {
			joined += command.Command + "\n"
		}
		if !strings.Contains(joined, "systemctl restart server-panel-agent-v8") || !strings.Contains(joined, "curl -k -sS -o /dev/null -w '%{http_code}\\n' 'http://panel:8080/health'") {
			t.Fatalf("missing linux commands: %s", joined)
		}
	})
	t.Run("host unreachable", func(t *testing.T) {
		record := agent.Record{AgentID: "a", Status: "offline", LastHeartbeat: now.Add(-time.Hour)}
		result := diagnoseAgent(windows, record, true, reachResult{Port: 3389, TimedOut: true}, "http://panel:8080", now)
		if checkStatus(result, "reach") != "warn" || !strings.Contains(result.Verdict, "may be offline") {
			t.Fatalf("unexpected %+v", result)
		}
		if !strings.Contains(result.Commands[0].Command, "ServerPanelAgent") {
			t.Fatalf("expected windows commands: %+v", result.Commands)
		}
	})
	t.Run("dns failure", func(t *testing.T) {
		host := linux
		host.Address = "nowhere.invalid"
		result := diagnoseAgent(host, agent.Record{AgentID: "a", Status: "offline"}, true, reachResult{Port: 22, DNSFailed: true}, "", now)
		if checkStatus(result, "dns") != "fail" || checkStatus(result, "heartbeat") != "fail" {
			t.Fatalf("unexpected %+v", result)
		}
	})
}

func TestAgo(t *testing.T) {
	for duration, want := range map[time.Duration]string{30 * time.Second: "30s", 5 * time.Minute: "5m", 3 * time.Hour: "3h", 72 * time.Hour: "3d"} {
		if got := ago(duration); got != want {
			t.Fatalf("ago(%v)=%s want %s", duration, got, want)
		}
	}
}
