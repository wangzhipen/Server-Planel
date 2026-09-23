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
		"case \"$(uname -m)\" in amd64|x86_64|arm64|aarch64)",
		"/opt/server-panel/apps/.server-panel-software-artifacts/e462e11533d5c30baa05df7652160ff5979591d291736cfa5edb9fd2edb48c49.artifact",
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

func TestArtifactArchitectureCheckRejectsUnknownArchitectures(t *testing.T) {
	if _, err := artifactArchitectureCheck([]string{"amd64", "x86_64"}); err != nil {
		t.Fatalf("supported architecture metadata rejected: %v", err)
	}
	for _, values := range [][]string{nil, {"amd64;id"}, {"mips64"}} {
		if _, err := artifactArchitectureCheck(values); err == nil {
			t.Fatalf("unsupported architecture metadata unexpectedly accepted: %v", values)
		}
	}
}

func TestNginxArtifactCommandConsumesPanelStagedArtifactWithoutPublicDownload(t *testing.T) {
	artifact, err := (ArtifactResolver{}).ResolveForHost(nil, "ubuntu 24.04", "nginx", "1.20.1")
	if err != nil {
		t.Fatal(err)
	}
	command, err := artifactCommand("install", "nginx", "1.20.1", artifact)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(command, artifact.ArtifactURL) || strings.Contains(command, "curl --fail --location") || strings.Contains(command, "wget ") {
		t.Fatalf("target installer must consume the panel-staged artifact, not download from a public source: %s", command)
	}
	staged := "/opt/server-panel/apps/.server-panel-software-artifacts/" + strings.ToLower(artifact.SHA256) + ".artifact"
	if !strings.Contains(command, shellQuote(staged)) || !strings.Contains(command, "sha256sum -c") {
		t.Fatalf("target installer must verify and consume the checksum-addressed staged artifact %q: %s", staged, command)
	}
}

func TestArtifactRemotePathRejectsInvalidDigest(t *testing.T) {
	for _, digest := range []string{"", strings.Repeat("a", 63), strings.Repeat("g", 64), strings.Repeat("a", 64) + ";id"} {
		if _, err := ArtifactRemotePath(digest); err == nil {
			t.Fatalf("ArtifactRemotePath(%q) unexpectedly accepted an invalid digest", digest)
		}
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
