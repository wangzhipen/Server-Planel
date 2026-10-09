package software

import (
	"context"
	"errors"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestSignedCDNRedirectIsNarrowlyBoundToPinnedCompose(t *testing.T) {
	target, _ := url.Parse("https://release-assets.githubusercontent.com/asset?signature=temporary")
	record := ArtifactRecord{SoftwareID: "docker-compose", Version: ManagedComposeVersion, SHA256: ManagedComposeSHA256}
	if strings.Contains(artifactRedirectValidationURL(ManagedComposeURL, record, target), "signature") {
		t.Fatal("pinned CDN redirect was not normalized for validation")
	}
	if target.RawQuery == "" {
		t.Fatal("original download URL was changed")
	}
	for _, source := range []string{"https://evil.example/tool", strings.Replace(ManagedComposeURL, "v2.39.4", "latest", 1)} {
		if !strings.Contains(artifactRedirectValidationURL(source, record, target), "signature") {
			t.Fatal("custom source acquired CDN exception")
		}
	}
	for _, hostname := range []string{"evil.release-assets.githubusercontent.com", "127.0.0.1", "localhost", "release-assets.githubusercontent.com:8080"} {
		copy := *target
		copy.Host = hostname
		if !strings.Contains(artifactRedirectValidationURL(ManagedComposeURL, record, &copy), "signature") {
			t.Fatalf("untrusted CDN accepted: %s", hostname)
		}
	}
}

func TestManagedComposeCommandsParseAsPOSIXShell(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("POSIX shell")
	}
	commands := []string{managedComposePreflight(), ManagedComposeInventoryProbe() + "true"}
	for _, op := range []string{"install", "upgrade", "uninstall"} {
		command, err := artifactCommand(op, "docker-compose", ManagedComposeVersion, managedComposeArtifact())
		if err != nil {
			t.Fatal(err)
		}
		commands = append(commands, command)
	}
	for _, command := range commands {
		cmd := exec.Command("/bin/sh", "-n")
		cmd.Stdin = strings.NewReader(command)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("invalid shell: %s %v", output, err)
		}
	}
}

func TestComposeArtifactUsesOnlyPinnedOfficialSource(t *testing.T) {
	a, err := (ArtifactResolver{}).CheckCompatibility(context.Background(), "centos7", "x86_64", "docker-compose", ManagedComposeVersion)
	if err != nil || a.SHA256 != ManagedComposeSHA256 {
		t.Fatalf("resolve %#v: %v", a, err)
	}
	for _, raw := range []string{strings.Replace(ManagedComposeURL, "v2.39.4", "latest", 1), "https://evil.github.com/docker/compose/releases/download/v2.39.4/docker-compose-linux-x86_64", "https://github.com/other/project/releases/download/v1/tool"} {
		if validateArtifactURL(raw, nil) == nil {
			t.Fatalf("untrusted source allowed: %s", raw)
		}
	}
	if _, err := (ArtifactResolver{}).CheckCompatibility(context.Background(), "centos7", "arm64", "docker-compose", ManagedComposeVersion); !errors.Is(err, ErrArtifactUnsupported) {
		t.Fatalf("wrong architecture: %v", err)
	}
}

func TestManagedComposePreservesSystemSoftwareAndVerifiesBeforePromotion(t *testing.T) {
	a := managedComposeArtifact()
	command, err := artifactCommand("install", "docker-compose", ManagedComposeVersion, a)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"sha256sum -c", "stat -c %u", "0022", "test ! -L", "version --short", ManagedComposeBinary} {
		if !strings.Contains(command, s) {
			t.Fatalf("missing boundary %q", s)
		}
	}
	if strings.Index(command, "sha256sum -c") > strings.Index(command, "chmod 0755 \"$tmp\"") {
		t.Fatal("unverified binary became executable")
	}
	for _, s := range []string{"/usr/bin/docker-compose", "apt-get", "yum", "systemctl", "rm -rf"} {
		if strings.Contains(command, s) {
			t.Fatalf("shared mutation %q", s)
		}
	}
	a.SHA256 = strings.Repeat("a", 64)
	if _, err := artifactCommand("install", "docker-compose", ManagedComposeVersion, a); err == nil {
		t.Fatal("unregistered binary was allowed")
	}
	a = managedComposeArtifact()
	if _, err := artifactCommand("install", "nginx", ManagedComposeVersion, a); err == nil {
		t.Fatal("binary installer accepted another catalog item")
	}
	command, err = artifactCommand("uninstall", "docker-compose", ManagedComposeVersion, a)
	if err != nil || !strings.Contains(command, ".server-panel-managed") || !strings.Contains(command, "sha256sum -c") || strings.Contains(command, "rm -rf") {
		t.Fatalf("unsafe uninstall: %s %v", command, err)
	}
}

func TestPinnedVersionRequiresObservedVersionAndUninstallPreservesDifferentSystemCompose(t *testing.T) {
	ex := &inventoryTestExecutor{items: []Installation{{ID: "docker-compose", Installed: true}}}
	h := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "h", Enabled: true}), nil)
	s := &Service{Hosts: h, Executor: ex}
	u := hosts.User{ID: "admin", Role: "admin"}
	if _, err := s.Verify(context.Background(), u, "h", "docker-compose", ManagedComposeVersion, "install"); !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("empty version accepted: %v", err)
	}
	ex.items[0].Version = ManagedComposeVersion
	if _, err := s.Verify(context.Background(), u, "h", "docker-compose", ManagedComposeVersion, "uninstall"); !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("retained pinned binary accepted: %v", err)
	}
	ex.items[0].Version = "1.18.0-4.el7"
	if _, err := s.Verify(context.Background(), u, "h", "docker-compose", ManagedComposeVersion, "uninstall"); err != nil {
		t.Fatalf("shared package must be preserved: %v", err)
	}
}
