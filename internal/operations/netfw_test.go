package operations

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestParsePortSpec(t *testing.T) {
	cases := map[string][3]any{"8080:tcp": {8080, 8080, "tcp"}, "443": {443, 443, "tcp"}, "8000-8100:udp": {8000, 8100, "udp"}}
	for input, want := range cases {
		low, high, proto, ok := ParsePortSpec(input)
		if !ok || low != want[0] || high != want[1] || proto != want[2] {
			t.Fatalf("%s: %d %d %s %v", input, low, high, proto, ok)
		}
	}
	for _, bad := range []string{"", "0", "70000", "80:icmp", "90-80", "80;id", "a"} {
		if _, _, _, ok := ParsePortSpec(bad); ok {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestNetworkToolValidationAndCommands(t *testing.T) {
	valid := []protocol.OperationRequest{
		{Area: "network", Action: "ping", Domain: "example.com"},
		{Area: "network", Action: "traceroute", Domain: "10.0.0.1"},
		{Area: "network", Action: "lookup", Domain: "example.com"},
		{Area: "network", Action: "tcp_check", Domain: "db.internal", Port: 5432},
		{Area: "network", Action: "http_check", Domain: "example.com", Scope: "https"},
		{Area: "network", Action: "ping", Domain: "2001:db8::1"},
	}
	for _, request := range valid {
		command, err := CommandFor("linux", request)
		if err != nil || !strings.Contains(command, request.Domain) {
			t.Fatalf("%#v: %q %v", request, command, err)
		}
	}
	invalid := []protocol.OperationRequest{
		{Area: "network", Action: "ping", Domain: "example.com;id"},
		{Area: "network", Action: "ping", Domain: "-c1"},
		{Area: "network", Action: "ping", Domain: ""},
		{Area: "network", Action: "tcp_check", Domain: "example.com"},
		{Area: "network", Action: "http_check", Domain: "example.com", Scope: "ftp"},
		{Area: "network", Action: "status", Domain: "example.com"},
		{Area: "network", Action: "ping", Domain: "$(id)"},
	}
	for _, request := range invalid {
		if _, err := CommandFor("linux", request); err == nil {
			t.Fatalf("%#v must be rejected", request)
		}
	}
	command, _ := CommandFor("linux", protocol.OperationRequest{Area: "network", Action: "tcp_check", Domain: "db", Port: 5432})
	if !strings.Contains(command, "nc -z -w 5 'db' 5432") || !strings.Contains(command, "/dev/tcp/''db''/5432") {
		t.Fatalf("tcp command = %s", command)
	}
}

func TestFirewallOperations(t *testing.T) {
	if IsMutatingOperation(protocol.OperationRequest{Area: "firewall", Action: "status"}) || !IsMutatingOperation(protocol.OperationRequest{Area: "firewall", Action: "open"}) {
		t.Fatal("firewall mutation classification")
	}
	if _, err := CommandFor("linux", protocol.OperationRequest{Area: "firewall", Action: "open", Name: "8080:tcp"}); err == nil {
		t.Fatal("opening a port requires confirmation")
	}
	command, err := CommandFor("linux", protocol.OperationRequest{Area: "firewall", Action: "open", Name: "8000-8100:udp", Confirm: true})
	if err != nil || !strings.Contains(command, "--add-port=8000-8100/udp") || !strings.Contains(command, "ufw allow 8000:8100/udp") || !strings.Contains(command, "--dport 8000:8100") {
		t.Fatalf("open = %q %v", command, err)
	}
	command, err = CommandFor("linux", protocol.OperationRequest{Area: "firewall", Action: "close", Name: "443", Confirm: true})
	if err != nil || !strings.Contains(command, "--remove-port=443/tcp") || !strings.Contains(command, "ufw delete allow 443/tcp") {
		t.Fatalf("close = %q %v", command, err)
	}
	if _, err = CommandFor("linux", protocol.OperationRequest{Area: "firewall", Action: "open", Name: "80;reboot", Confirm: true}); err == nil {
		t.Fatal("invalid port spec must be rejected")
	}
	if status, err := CommandFor("linux", protocol.OperationRequest{Area: "firewall", Action: "status"}); err != nil || !strings.Contains(status, "firewall-cmd --list-all") {
		t.Fatalf("status = %q %v", status, err)
	}
}

func TestWindowsFirewallAndServicesCommands(t *testing.T) {
	status, err := WindowsFirewallCommand(protocol.OperationRequest{Area: "firewall", Action: "status"})
	if err != nil || !strings.Contains(status, "backend=windows-firewall") || !strings.Contains(status, "[system rules]") {
		t.Fatalf("win fw status = %q %v", status, err)
	}
	block, err := WindowsFirewallCommand(protocol.OperationRequest{Area: "firewall", Action: "block", Name: "3389:tcp", Scope: "inbound", Domain: "10.0.0.0/8", Confirm: true})
	if err != nil || !strings.Contains(block, "-Action Block") || !strings.Contains(block, "-RemoteAddress '10.0.0.0/8'") {
		t.Fatalf("win fw block = %q %v", block, err)
	}
	toggle, err := WindowsFirewallCommand(protocol.OperationRequest{Area: "firewall", Action: "toggle", Name: "RemoteDesktop-UserMode-In-TCP", Scope: "disable", Confirm: true})
	if err != nil || !strings.Contains(toggle, "Disable-NetFirewallRule -Name 'RemoteDesktop-UserMode-In-TCP'") {
		t.Fatalf("win fw toggle = %q %v", toggle, err)
	}
	if !IsMutatingOperation(protocol.OperationRequest{Area: "firewall", Action: "toggle"}) || !IsMutatingOperation(protocol.OperationRequest{Area: "firewall", Action: "block"}) {
		t.Fatal("windows firewall block/toggle must be mutating")
	}
	if cmd := WindowsServiceActionCommand("manual", "'Spooler'"); !strings.Contains(cmd, "-StartupType Manual") {
		t.Fatalf("manual = %q", cmd)
	}
	if cmd := WindowsServiceActionCommand("delayed", "'Spooler'"); !strings.Contains(cmd, "delayed-auto") {
		t.Fatalf("delayed = %q", cmd)
	}
}
