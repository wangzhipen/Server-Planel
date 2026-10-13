package agent

import "testing"

func TestServiceManagementPolicy(t *testing.T) {
	cases := map[string]string{
		"nginx": "managed", "php7.4-fpm": "managed", "tomcat9": "managed", "crond": "managed",
		"bluetooth": "managed", "xrdp": "managed", "my-worker": "managed",
		"sshd": "protected", "systemd-journald": "protected", "server-panel": "protected",
		"server-panel-agent-v8": "protected", "NetworkManager": "protected",
	}
	for name, want := range cases {
		if got := serviceManagementPolicy(name, "active"); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	if got := serviceManagementPolicy("nginx", "inactive"); got != "managed" {
		t.Errorf("stopped services must be startable, got %s", got)
	}
	if got := serviceManagementPolicy("nginx", "unavailable"); got != "view-only" {
		t.Errorf("unavailable services are view-only, got %s", got)
	}
	t.Setenv("PANEL_V8_PROTECTED_SERVICES", "nginx")
	if serviceManagementPolicy("nginx", "active") != "protected" {
		t.Error("PANEL_V8_PROTECTED_SERVICES must extend the protected set")
	}
	capability := newServiceCapability("sshd", "active")
	if capability.CanRestart || capability.CanStop || capability.ManagementPolicy != "protected" {
		t.Errorf("protected services expose no lifecycle actions: %#v", capability)
	}
}

func TestStrictServicePolicyKeepsAllowlist(t *testing.T) {
	t.Setenv("PANEL_V8_SERVICE_POLICY", "strict")
	if got := serviceManagementPolicy("bluetooth", "active"); got != "view-only" {
		t.Errorf("strict policy keeps unlisted services view-only, got %s", got)
	}
	t.Setenv("PANEL_V8_MANAGED_SERVICES", "myapp*, worker")
	if serviceManagementPolicy("myapp-api", "active") != "managed" || serviceManagementPolicy("worker", "active") != "managed" {
		t.Error("PANEL_V8_MANAGED_SERVICES must extend the strict allowlist")
	}
}
