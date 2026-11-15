package aitools

import "testing"

func TestDropSensitiveLines(t *testing.T) {
	output := "/etc/hosts:1:127.0.0.1 localhost\n/etc/shadow:1:root:$6$x\n/etc/server-panel.env:3:PANEL_CREDENTIAL_ENCRYPTION_KEY=x\n/root/.ssh/id_rsa\nC:/ProgramData/ServerPanel/agent.json:2:token\nC:/data/a.txt:1:ok"
	member := dropSensitiveLines(output, func() bool { return false })
	if member != "/etc/hosts:1:127.0.0.1 localhost\nC:/data/a.txt:1:ok" {
		t.Fatalf("member output %q", member)
	}
	manager := dropSensitiveLines(output, func() bool { return true })
	want := "/etc/hosts:1:127.0.0.1 localhost\n/etc/shadow:1:root:$6$x\n/root/.ssh/id_rsa\nC:/ProgramData/ServerPanel/agent.json:2:token\nC:/data/a.txt:1:ok"
	if manager != want {
		t.Fatalf("manager output %q", manager)
	}
}
