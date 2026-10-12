package agent

import "testing"

func TestServiceManagementPolicy(t *testing.T) {
	cases := map[string]string{
		"nginx": "managed", "php7.4-fpm": "managed", "php-fpm": "managed", "tomcat9": "managed",
		"postgresql-15": "managed", "mysqld.service": "managed", "crond": "managed",
		"sshd": "protected", "systemd-journald": "protected", "server-panel": "protected",
		"server-panel-agent-v8": "protected", "NetworkManager": "protected",
		"bluetooth": "view-only", "phpfpm": "view-only",
	}
	for name, want := range cases {
		if got := serviceManagementPolicy(name, "active"); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	if got := serviceManagementPolicy("nginx", "unavailable"); got != "view-only" {
		t.Errorf("unavailable services are view-only, got %s", got)
	}
	t.Setenv("PANEL_V8_MANAGED_SERVICES", "myapp*, worker")
	t.Setenv("PANEL_V8_PROTECTED_SERVICES", "nginx")
	if serviceManagementPolicy("myapp-api", "active") != "managed" || serviceManagementPolicy("worker", "active") != "managed" {
		t.Error("PANEL_V8_MANAGED_SERVICES must extend the managed list")
	}
	if serviceManagementPolicy("nginx", "active") != "protected" {
		t.Error("PANEL_V8_PROTECTED_SERVICES must win over the managed list")
	}
	capability := newServiceCapability("sshd", "active")
	if capability.CanRestart || capability.CanStop || capability.ManagementPolicy != "protected" {
		t.Errorf("protected services expose no lifecycle actions: %#v", capability)
	}
}
