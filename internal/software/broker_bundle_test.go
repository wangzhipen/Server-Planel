package software

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func brokerELFFixture(machine uint16) []byte {
	data := make([]byte, 64)
	copy(data, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	binary.LittleEndian.PutUint16(data[16:], 2)
	binary.LittleEndian.PutUint16(data[18:], machine)
	binary.LittleEndian.PutUint32(data[20:], 1)
	binary.LittleEndian.PutUint16(data[52:], 64)
	return data
}

func TestBrokerBundleRequiresUniqueChecksumAndCompatibleExecutable(t *testing.T) {
	data := brokerELFFixture(62)
	sum := sha256.Sum256(data)
	line := fmt.Sprintf("%x  %s\n", sum, brokerBinaryName)
	if digest, err := verifyBrokerBundle(data, line); err != nil || digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("valid pinned ELF: %s %v", digest, err)
	}
	for name, sums := range map[string]string{"missing": "", "duplicate": line + line, "changed": strings.Repeat("0", 64) + "  " + brokerBinaryName, "other-path": fmt.Sprintf("%x  ../%s", sum, brokerBinaryName)} {
		t.Run(name, func(t *testing.T) {
			if _, err := verifyBrokerBundle(data, sums); err == nil {
				t.Fatal("untrusted release accepted")
			}
		})
	}
	for _, data := range [][]byte{[]byte("script"), brokerELFFixture(183)} {
		sum := sha256.Sum256(data)
		if _, err := verifyBrokerBundle(data, fmt.Sprintf("%x  %s", sum, brokerBinaryName)); err == nil {
			t.Fatal("wrong executable ABI accepted")
		}
	}
}

func TestBrokerHealthRejectsUnavailableDaemonAndUnhandledRequests(t *testing.T) {
	if got := brokerStatus(`{"handled":true,"response":{"success":true,"status":{"running":true}}}`, nil); got != "running" {
		t.Fatal(got)
	}
	for _, data := range []string{`{`, `{}`, `{"handled":false,"response":{"success":true,"status":{"running":true}}}`, `{"handled":true,"response":{"success":true,"status":{"running":false}}}`, `{"handled":true,"response":{"success":true,"error":"denied","status":{"running":true}}}`} {
		if brokerStatus(data, nil) == "running" {
			t.Fatalf("false ready: %s", data)
		}
	}
	if brokerStatus(`{"handled":true,"response":{"success":true,"status":{"running":true}}}`, context.DeadlineExceeded) == "running" {
		t.Fatal("timeout treated as healthy")
	}
}

func TestBrokerVerificationDoesNotConfuseInstalledWithHealthy(t *testing.T) {
	store := &inventoryTestExecutor{items: []Installation{{ID: brokerSoftwareID, Installed: true, ServiceStatus: "unavailable"}}}
	service := &Service{Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "h1", Enabled: true}), nil), Executor: store}
	user := hosts.User{ID: "admin", Role: "admin"}
	if _, err := service.Verify(context.Background(), user, "h1", brokerSoftwareID, "system", "install"); !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("unready broker accepted: %v", err)
	}
	store.items[0].ServiceStatus = "running"
	if _, err := service.Verify(context.Background(), user, "h1", brokerSoftwareID, "system", "install"); err != nil {
		t.Fatal(err)
	}
	store.items[0].Installed = false
	if _, err := service.Verify(context.Background(), user, "h1", brokerSoftwareID, "system", "uninstall"); err != nil {
		t.Fatal(err)
	}
}

func TestBrokerCatalogDoesNotPublishAgentShellFallback(t *testing.T) {
	item, ok := GetSoftware(brokerSoftwareID)
	if !ok || !item.Installable || !containsString(item.Dependencies, "docker") || containsString(item.SupportedOS, "windows") || containsString(item.SupportedArch, "arm64") {
		t.Fatalf("incorrect component metadata: %#v", item)
	}
	if err := (&AgentExecutor{}).Validate(hosts.Host{ConnectionMode: "agent", OS: "linux"}, brokerSoftwareID, "system", DefaultTargetDir); err == nil {
		t.Fatal("unsupported Agent path accepted")
	}
	if _, err := packageCommand("install", brokerSoftwareID); err == nil {
		t.Fatal("component fell through to package shell")
	}
}

func TestBrokerBuildIdentityRejectsOldSourceDespitePinnedChecksum(t *testing.T) {
	const current = "1111111111111111111111111111111111111111"
	good := `{"component":"docker-broker","protocol":"v8","commit":"` + current + `"}`
	if err := verifyBrokerIdentity([]byte(good), current); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{strings.ReplaceAll(good, current, strings.Repeat("2", 40)), strings.ReplaceAll(good, "v8", "v7"), strings.ReplaceAll(good, "docker-broker", "agent"), `{}`} {
		if err := verifyBrokerIdentity([]byte(data), current); err == nil {
			t.Fatal("mismatched component accepted")
		}
	}
	if err := verifyBrokerIdentity([]byte(good), "development"); err == nil {
		t.Fatal("unversioned release accepted")
	}
}
