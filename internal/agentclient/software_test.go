package agentclient

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

func TestFixedSoftwareCommandRejectsShellInput(t *testing.T) {
	if _, _, err := fixedSoftwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx; whoami", Version: "system"}); err == nil {
		t.Fatal("arbitrary software identifier must be rejected")
	}
	if _, _, err := fixedSoftwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx", Version: "1.24"}); err == nil {
		t.Fatal("unverified installer version must be rejected")
	}
	if _, _, err := fixedSoftwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx", Version: "system", TargetDir: "/tmp/unsafe"}); err == nil {
		t.Fatal("arbitrary target directory must be rejected")
	}
	if _, _, err := fixedSoftwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx", Version: "system", TargetDir: "/opt/server-panel/software"}); err != nil {
		t.Fatalf("catalog target directory must be accepted: %v", err)
	}
}

func TestLinuxSoftwareCommandUsesRootOnlyHelper(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux service uses the privileged helper")
	}
	command, args, err := softwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx", Version: "system"})
	if err != nil {
		t.Fatal(err)
	}
	if command != "sudo" || strings.Join(args, " ") != "-n /usr/local/bin/server-panel-agent software-helper install nginx system" {
		t.Fatalf("command=%q args=%q", command, args)
	}
}

func TestSoftwarePreflightUsesOnlyFixedCapabilityCheck(t *testing.T) {
	command, args, err := softwareCommand(protocol.SoftwareRequest{Operation: "preflight", Software: "nginx", Version: "system"})
	if runtime.GOOS == "windows" {
		if err != nil || command != "winget" || len(args) != 1 || args[0] != "--version" {
			t.Fatalf("Windows preflight command=%q args=%q err=%v", command, args, err)
		}
	} else if err != nil || command != "/bin/sh" || len(args) != 2 || args[0] != "-c" || !strings.Contains(args[1], "command -v apt-get") {
		t.Fatalf("preflight command=%q args=%q err=%v", command, args, err)
	}
	if _, _, err := softwareCommand(protocol.SoftwareRequest{Operation: "preflight", Software: "nginx; whoami", Version: "system"}); err == nil {
		t.Fatal("unsafe preflight software was accepted")
	}
}

func TestSoftwareInventoryUsesOnlyCatalogQueries(t *testing.T) {
	command, args, err := softwareCommand(protocol.SoftwareRequest{Operation: "inventory", Software: "nginx", Version: "system"})
	if err != nil || command == "" || len(args) == 0 {
		t.Fatalf("inventory command=%q args=%q err=%v", command, args, err)
	}
	if _, _, err = softwareCommand(protocol.SoftwareRequest{Operation: "inventory", Software: "nginx; whoami", Version: "system"}); err == nil {
		t.Fatal("unsafe inventory request was accepted")
	}
	if installed, version := parseSoftwareInventory("installed\t1.2.3\n"); !installed || version != "1.2.3" {
		t.Fatalf("inventory parse=%t %q", installed, version)
	}
	if installed, version := parseSoftwareInventory("absent\t\n"); installed || version != "" {
		t.Fatalf("absent inventory parse=%t %q", installed, version)
	}
	debianInventory := softwareInventoryScript(softwareInventoryPackages["git"])
	if !strings.Contains(debianInventory, "${db:Status-Abbrev}") || !strings.Contains(debianInventory, `case "${status#?}" in i*`) {
		t.Fatalf("Debian Agent inventory must distinguish installed state from retained config files: %s", debianInventory)
	}
}

func TestAgentLinuxInventoryAcceptsEveryRunnableCatalogItem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux Agent inventory uses package-manager candidates")
	}
	for _, item := range software.ListCatalog() {
		if item.ID == "panel-docker-broker" {
			continue // Direct SSH-only broker installation.
		}
		if _, _, err := fixedSoftwareInventoryCommand(protocol.SoftwareRequest{Operation: "inventory", Software: item.ID, Version: "system"}); err != nil {
			t.Errorf("catalog item %q cannot be inventoried by Agent: %v", item.ID, err)
		}
	}
}

func TestSoftwareInventoryUsesDistributionCandidatesAndVersions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux package-manager inventory is not used on Windows")
	}
	for _, test := range []struct {
		software string
		markers  []string
	}{
		{software: "java", markers: []string{"openjdk-17-jre", "java-17-openjdk", "openjdk17-jre", "apk info -e -v"}},
		{software: "docker", markers: []string{"docker-ce", "moby-engine", "docker.io"}},
		{software: "apache", markers: []string{"apache2", "httpd"}},
	} {
		t.Run(test.software, func(t *testing.T) {
			_, args, err := fixedSoftwareInventoryCommand(protocol.SoftwareRequest{Operation: "inventory", Software: test.software, Version: "system"})
			if err != nil || len(args) != 2 {
				t.Fatalf("inventory command args=%q err=%v", args, err)
			}
			for _, marker := range test.markers {
				if !strings.Contains(args[1], marker) {
					t.Fatalf("inventory command missing %q: %s", marker, args[1])
				}
			}
		})
	}
}

func TestSoftwareHelperArgsAreClosed(t *testing.T) {
	for _, args := range [][]string{
		{"install", "nginx; whoami", "system"},
		{"install", "nginx", "system", "extra"},
		{"install", "nginx", "1.24"},
	} {
		if _, err := ValidateSoftwareHelperArgs(args); err == nil {
			t.Fatalf("accepted invalid helper args: %#v", args)
		}
	}
	request, err := ValidateSoftwareHelperArgs([]string{"uninstall", "nginx", "system"})
	if err != nil || request.Software != "nginx" {
		t.Fatalf("valid helper args rejected: %#v err=%v", request, err)
	}
}

func TestSoftwareHelperSudoersHasNoWildcard(t *testing.T) {
	content := SoftwareHelperSudoers()
	if strings.Contains(content, "*") || !strings.Contains(content, "software-helper install nginx system") {
		t.Fatalf("sudoers is not exact: %q", content)
	}
	if !strings.Contains(content, "software-helper install nginx 1.20.1") || !strings.Contains(content, "software-helper upgrade nginx 1.20.1") {
		t.Fatalf("sudoers is missing pinned nginx artifact entries: %q", content)
	}
}

func TestNginxArtifactHelperCommandIsCatalogDerived(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux Agent uses the privileged source-artifact helper")
	}
	command, args, err := SoftwareHelperCommand([]string{"install", "nginx", "1.20.1"})
	if err != nil {
		t.Fatal(err)
	}
	if command != "/bin/sh" || len(args) != 2 || !strings.Contains(args[1], "sha256sum -c") || !strings.Contains(args[1], "nginx/1.20.1") || !strings.Contains(args[1], "/opt/server-panel/apps/.server-panel-software-artifacts/e462e11533d5c30baa05df7652160ff5979591d291736cfa5edb9fd2edb48c49.artifact") {
		t.Fatalf("unexpected pinned artifact helper command: %q %q", command, args)
	}
	if strings.Contains(args[1], "https://nginx.org/download/nginx-1.20.1.tar.gz") || strings.Contains(args[1], "curl --fail --location") || strings.Contains(args[1], "wget ") {
		t.Fatalf("Agent helper must consume the Panel-staged artifact without public target downloads: %q", args[1])
	}
}

func TestSystemUpgradeUsesUpgradeVerb(t *testing.T) {
	_, args, err := SoftwareHelperCommand([]string{"upgrade", "nginx", "system"})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if len(args) == 0 || args[0] != "upgrade" {
			t.Fatalf("Windows system upgrade command is not an upgrade: %q", args)
		}
		return
	}
	if !strings.Contains(strings.Join(args, " "), "--only-upgrade") && !strings.Contains(strings.Join(args, " "), " upgrade ") {
		t.Fatalf("system upgrade command is not an upgrade: %q", args)
	}
}

func TestSoftwareTunnelHandlerUsesPurposeSession(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "software-1", Purpose: "software"}, send)
	var opened protocol.TunnelFrame
	select {
	case opened = <-frames:
	default:
		t.Fatal("software session was not opened")
	}
	if opened.Type != "opened" || opened.Purpose != "software" {
		t.Fatalf("opened=%#v", opened)
	}
	payload, _ := json.Marshal(protocol.SoftwareRequest{Operation: "install", Software: "arbitrary; command", Version: "system"})
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "software-1", Purpose: "software", Payload: payload}, send)
	response := <-frames
	if response.Type != "data" {
		t.Fatalf("unexpected frame=%#v", response)
	}
	var body protocol.SoftwareResponse
	if err := json.Unmarshal(response.Payload, &body); err != nil || body.Success || !strings.Contains(body.Error, "not allowed") {
		t.Fatalf("response=%#v err=%v", body, err)
	}
}
