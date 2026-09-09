package software

import (
	"strings"
	"testing"
)

func TestNginxArtifactCommandIsPinnedAndVerifiesRuntime(t *testing.T) {
	artifact, err := (ArtifactResolver{}).ResolveForHost(nil, "ubuntu 24.04", "nginx", "1.20.1")
	if err != nil {
		t.Fatal(err)
	}
	command, err := artifactCommand("install", "nginx", "1.20.1", artifact)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{
		"sha256sum -c",
		"https://nginx.org/download/nginx-1.20.1.tar.gz",
		"make install",
		"systemctl enable --now 'nginx'",
		"systemctl is-active --quiet 'nginx'",
		"nginx/1.20.1",
		"ss -ltnH",
		"curl --fail --max-time 10 http://127.0.0.1/",
	} {
		if !strings.Contains(command, marker) {
			t.Fatalf("nginx command missing %q: %s", marker, command)
		}
	}
	if strings.Contains(command, "kill") || strings.Contains(command, "pkill") {
		t.Fatalf("artifact command must not kill a port owner: %s", command)
	}
}

func TestNginxArtifactUninstallOnlyRemovesManagedUnit(t *testing.T) {
	artifact, err := (ArtifactResolver{}).Resolve(nil, "nginx", "1.20.1")
	if err != nil {
		t.Fatal(err)
	}
	command, err := artifactCommand("uninstall", "nginx", "1.20.1", artifact)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, "server-panel-managed nginx 1.20.1") || !strings.Contains(command, "rm -f -- '/etc/systemd/system/nginx.service'") {
		t.Fatalf("uninstall command is not ownership guarded: %s", command)
	}
}
