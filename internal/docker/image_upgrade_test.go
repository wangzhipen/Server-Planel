package docker

import (
	"strings"
	"testing"
)

func TestBuildContainerUpgradeScriptValidatesAndIncludesRollback(t *testing.T) {
	if _, err := BuildContainerUpgradeScript(ContainerUpgradePlanInput{
		Container:   "bad;rm -rf /",
		TargetImage: "nginx:1.27",
	}); err == nil {
		t.Fatal("expected shell metacharacter container name to be rejected")
	}
	if _, err := BuildContainerUpgradeScript(ContainerUpgradePlanInput{
		Container:   "web",
		TargetImage: "nginx:1.27",
		HealthURL:   "file:///etc/passwd",
	}); err == nil {
		t.Fatal("expected non-http health URL to be rejected")
	}

	script, err := BuildContainerUpgradeScript(ContainerUpgradePlanInput{
		Container:     "web-app",
		TargetImage:   "nginx:1.27-alpine",
		HealthURL:     "http://127.0.0.1:8080/health",
		HealthSeconds: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"docker pull", "web-app-rollback-bak", "__UPGRADE_ROLLED_BACK__", "__UPGRADE_OK__", "http://127.0.0.1:8080/health"} {
		if !strings.Contains(script, want) {
			t.Fatalf("upgrade script missing %q", want)
		}
	}
}
