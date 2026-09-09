package software

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

type inventoryTestExecutor struct {
	items []Installation
	host  hosts.Host
}

func (e *inventoryTestExecutor) Execute(context.Context, hosts.User, hosts.Host, Task, func(string, string) error) error {
	return nil
}

func (e *inventoryTestExecutor) Inventory(_ context.Context, _ hosts.User, host hosts.Host) ([]Installation, error) {
	e.host = host
	return e.items, nil
}

func TestInstalledRequiresHostAccessAndUsesAuthorizedHost(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "allowed", Name: "Allowed", OS: "linux", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "denied", Name: "Denied", OS: "linux", ConnectionMode: "agent", Enabled: true},
	)
	executor := &inventoryTestExecutor{items: []Installation{{ID: "nginx", Installed: true, Available: true}}}
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "inventory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}}), NewSQLiteStore(migrations.Database()), executor)
	member := hosts.User{ID: "member", Role: "member"}

	items, err := service.Installed(context.Background(), member, "allowed")
	if err != nil || len(items) != 1 || executor.host.ID != "allowed" {
		t.Fatalf("allowed inventory items=%#v host=%#v err=%v", items, executor.host, err)
	}
	if _, err = service.Installed(context.Background(), member, "denied"); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("denied inventory err=%v", err)
	}
}

func TestDirectInventoryCommandIsCatalogDerived(t *testing.T) {
	command, err := directInventoryCommand("nginx")
	if err != nil || command == "" || !containsAll(command, "dpkg-query", "rpm", "apk", "nginx") {
		t.Fatalf("catalog inventory command=%q err=%v", command, err)
	}
	if _, err = directInventoryCommand("nginx; whoami"); !errors.Is(err, ErrUnsupportedSoftware) {
		t.Fatalf("unsafe package name err=%v", err)
	}
	if installed, version, parseErr := parseInventoryOutput("installed\t1.24.0\n"); parseErr != nil || !installed || version != "1.24.0" {
		t.Fatalf("installed parse=%t %q err=%v", installed, version, parseErr)
	}
	if installed, version, parseErr := parseInventoryOutput("absent\t\n"); parseErr != nil || installed || version != "" {
		t.Fatalf("absent parse=%t %q err=%v", installed, version, parseErr)
	}
	if _, _, parseErr := parseInventoryOutput("unexpected"); parseErr == nil {
		t.Fatal("invalid inventory output was accepted")
	}
}

func TestDirectInventoryUsesDistributionCandidates(t *testing.T) {
	for _, test := range []struct {
		software string
		markers  []string
	}{
		{software: "java", markers: []string{"openjdk-17-jre", "java-17-openjdk", "openjdk17-jre", "apk info -e -v"}},
		{software: "docker", markers: []string{"docker-ce", "moby-engine", "docker.io"}},
		{software: "apache", markers: []string{"apache2", "httpd"}},
	} {
		t.Run(test.software, func(t *testing.T) {
			command, err := directInventoryCommand(test.software)
			if err != nil {
				t.Fatal(err)
			}
			if !containsAll(command, test.markers...) {
				t.Fatalf("inventory command does not contain candidates: %s", command)
			}
		})
	}
}

func TestInventoryResponseRequiresRequestedSoftware(t *testing.T) {
	response, err := validateInventoryResponse([]byte(`{"success":true,"operation":"inventory","softwareId":"nginx","installed":true,"version":"1.24"}`), "nginx")
	if err != nil || !response.Installed {
		t.Fatalf("valid inventory response=%#v err=%v", response, err)
	}
	if _, err = validateInventoryResponse([]byte(`{"success":true,"operation":"inventory","softwareId":"docker"}`), "nginx"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("mismatched software response err=%v", err)
	}
}

func containsAll(value string, markers ...string) bool {
	for _, marker := range markers {
		if !strings.Contains(value, marker) {
			return false
		}
	}
	return true
}

func TestServiceVerifyUsesServerObservedInventory(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "h1", Name: "test", OS: "linux", ConnectionMode: "agent", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "verify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	executor := &inventoryTestExecutor{items: []Installation{{ID: "nginx", Installed: true, Version: "1.20.1"}}}
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteStore(migrations.Database()), executor)
	installation, err := service.Verify(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "h1", "nginx", "1.20.1", "verify")
	if err != nil || !installation.Installed {
		t.Fatalf("verify installed=%#v err=%v", installation, err)
	}
	if _, err := service.Verify(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "h1", "nginx", "1.24", "verify"); !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("mismatched version err=%v", err)
	}
	executor.items = []Installation{{ID: "nginx", Installed: false}}
	if _, err := service.Verify(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "h1", "nginx", "", "verify"); !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("absent software err=%v", err)
	}
	if _, err := service.Verify(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "h1", "nginx", "", "uninstall"); err != nil {
		t.Fatalf("uninstall postcondition err=%v", err)
	}
}
