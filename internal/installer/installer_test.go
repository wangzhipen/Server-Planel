package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fixtureProbe struct {
	osInfo    OSInfo
	resources ResourceInfo
	ports     map[int]PortStatus
	firewall  FirewallStatus
	commands  map[string]bool
}

func (p fixtureProbe) OSRelease(context.Context) (OSInfo, error)         { return p.osInfo, nil }
func (p fixtureProbe) Resources(context.Context) (ResourceInfo, error)   { return p.resources, nil }
func (p fixtureProbe) HasCommand(_ context.Context, command string) bool { return p.commands[command] }
func (p fixtureProbe) PortStatus(_ context.Context, port int) (PortStatus, error) {
	value, ok := p.ports[port]
	if !ok {
		return PortStatus{Port: port, Available: true}, nil
	}
	return value, nil
}
func (p fixtureProbe) FirewallStatus(context.Context, []int) (FirewallStatus, error) {
	return p.firewall, nil
}
func (p fixtureProbe) DNSReachable(context.Context) bool      { return true }
func (p fixtureProbe) InternetReachable(context.Context) bool { return true }

func TestConfigRejectsCommandInjectionAndUnsafePorts(t *testing.T) {
	config := Config{ListenAddress: "0.0.0.0", HTTPPort: 8080, HTTPSPort: 8443, AdminUsername: "admin;touch /tmp/pwned"}
	if err := config.Validate(); err == nil {
		t.Fatal("unsafe username accepted")
	}
	config.AdminUsername = "admin"
	config.HTTPPort = 0
	if err := config.Validate(); err == nil {
		t.Fatal("invalid port accepted")
	}
	config.HTTPPort = 8080
	config.ListenAddress = "0.0.0.0;curl http://evil"
	if err := config.Validate(); err == nil {
		t.Fatal("unsafe listen address accepted")
	}
}

func TestPreflightSeparatesBlockedFromUnsupported(t *testing.T) {
	probe := fixtureProbe{osInfo: OSInfo{Distribution: "ubuntu", Architecture: "amd64", Supported: true}, ports: map[int]PortStatus{443: {Port: 443, Available: false, Owner: "nginx"}}, firewall: FirewallStatus{Allowed: map[int]bool{}, NeedsConfirmation: true}, commands: map[string]bool{"systemctl": true, "apt-get": true}}
	report, err := EvaluatePreflight(context.Background(), probe, PreflightOptions{Ports: []int{443}})
	if err != nil || report.Status != "BLOCKED" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	probe.osInfo.Supported = false
	report, err = EvaluatePreflight(context.Background(), probe, PreflightOptions{})
	if err != nil || report.Status != "UNSUPPORTED" {
		t.Fatalf("unsupported report=%+v err=%v", report, err)
	}
}

func TestJournalRedactsSecretsAndUses0600(t *testing.T) {
	root := t.TempDir()
	store := &JournalStore{Path: filepath.Join(root, "journal.json")}
	if err := store.Append(JournalEntry{InstallationID: "i1", Operation: OperationInstall, Step: "x", Status: StatusFailed, ErrorMessage: "password=secret-value token=abc"}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.Load()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
	if entries[0].ErrorMessage == "password=secret-value token=abc" || !containsRedacted(entries[0].ErrorMessage) {
		t.Fatalf("secret was not redacted: %q", entries[0].ErrorMessage)
	}
	info, err := os.Stat(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("journal permissions=%o", info.Mode().Perm())
	}
}

func containsRedacted(value string) bool {
	for _, marker := range []string{"[REDACTED]"} {
		if len(value) > 0 && stringContains(value, marker) {
			return true
		}
	}
	return false
}
func stringContains(value, needle string) bool {
	for i := 0; i+len(needle) <= len(value); i++ {
		if value[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

func TestReleaseChecksumAndBackupRestore(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.txt")
	data := []byte("panel backup fixture")
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	expected := hex.EncodeToString(sum[:])
	verified, err := VerifyFileSHA256(source, expected, 0)
	if err != nil || verified.Size != int64(len(data)) {
		t.Fatalf("verified=%+v err=%v", verified, err)
	}
	engine := NewEngine(root, NewFakeRunner())
	engine.Now = func() time.Time { return time.Unix(100, 0).UTC() }
	backup := filepath.Join(root, "backup.sql")
	metadata, err := engine.CreateBackup(source, backup, "v1.1.0", 14, true)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.SHA256 != expected {
		t.Fatalf("metadata=%+v", metadata)
	}
	restore := filepath.Join(root, "restore.sql")
	if err := engine.RestoreBackup(backup, restore, expected, true); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(restore)
	if err != nil || string(restored) != string(data) {
		t.Fatalf("restored=%q err=%v", restored, err)
	}
}

func TestUninstallProtectsPreexistingInventoryAndRequiresPurge(t *testing.T) {
	root := t.TempDir()
	engine := NewEngine(root, NewFakeRunner())
	ownedPath := filepath.Join(root, "owned")
	preexistingPath := filepath.Join(root, "preexisting")
	_ = os.WriteFile(ownedPath, []byte("owned"), 0o600)
	_ = os.WriteFile(preexistingPath, []byte("keep"), 0o600)
	if err := engine.Inventory.Save([]InventoryRecord{{Component: "panel", Path: ownedPath, InstalledByPanel: true}, {Component: "postgres", Path: preexistingPath, Preexisting: true}}); err != nil {
		t.Fatal(err)
	}
	var installerErr *InstallerError
	if _, err := engine.UninstallPlan(UninstallOptions{Purge: true, Confirmation: "no"}); !errors.As(err, &installerErr) {
		t.Fatalf("expected confirmation error: %v", err)
	}
	remaining, err := engine.UninstallPlan(UninstallOptions{})
	if err != nil || len(remaining) != 1 || remaining[0].Component != "postgres" {
		t.Fatalf("remaining=%+v err=%v", remaining, err)
	}
}

func TestStepPlansAreNumberedAndNoFakeLifecycleSuccess(t *testing.T) {
	engine := NewEngine(t.TempDir(), NewFakeRunner())
	steps := engine.Steps(OperationInstall)
	if len(steps) != 12 || steps[0].Number != 1 || steps[len(steps)-1].Number != 12 {
		t.Fatalf("steps=%+v", steps)
	}
	if _, err := engine.Uninstall(context.Background(), UninstallOptions{}); err == nil {
		t.Fatal("uninstall without --apply reported success")
	}
}

func TestUpdateUsesImmutableReleaseAndHealthGate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics are Linux release behavior")
	}
	root := t.TempDir()
	release := filepath.Join(root, "candidate")
	if err := os.MkdirAll(release, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(release, "release-manifest.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	backupSource := filepath.Join(root, "db.sql")
	if err := os.WriteFile(backupSource, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, "panel")
	if err := os.MkdirAll(filepath.Join(base, "releases", "old"), 0o750); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(base, "current")
	if err := os.Symlink(filepath.Join(base, "releases", "old"), current); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("binary"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	engine := NewEngine(filepath.Join(root, "installer"), NewFakeRunner())
	manifest := ReleaseManifest{Version: "v1.1.2", Commit: "abc", BinaryHash: hex.EncodeToString(hash[:]), SchemaVersion: 14}
	result, err := engine.Update(context.Background(), UpdateOptions{Manifest: manifest, ReleaseDir: release, BaseDir: base, CurrentPath: current, BackupSource: backupSource, BackupPath: filepath.Join(root, "backup.sql"), Apply: true, HealthURL: server.URL + "/health", ReadyURL: server.URL + "/ready"})
	if err != nil || result.Status != StatusSuccess {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	target, err := os.Readlink(current)
	if err != nil || target != filepath.Join(base, "releases", "v1.1.2") {
		t.Fatalf("current=%q err=%v", target, err)
	}
}

func TestInstallRequiresExplicitFirewallConsent(t *testing.T) {
	root := t.TempDir()
	release := filepath.Join(root, "release")
	if err := os.MkdirAll(release, 0o750); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("binary"))
	manifest := ReleaseManifest{Version: "v1.1.1", Commit: "abc", BinaryHash: hex.EncodeToString(hash[:]), SchemaVersion: 14}
	encoded, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(release, "release-manifest.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := NewFakeRunner()
	probe := fixtureProbe{osInfo: OSInfo{Distribution: "ubuntu", Architecture: "amd64", Supported: true}, resources: ResourceInfo{MemoryBytes: 8 << 30, DiskBytes: 80 << 30}, ports: map[int]PortStatus{8080: {Port: 8080, Available: true}}, firewall: FirewallStatus{Allowed: map[int]bool{}, NeedsConfirmation: true}, commands: map[string]bool{"systemctl": true, "apt-get": true, "ufw": true}}
	engine := NewEngine(root, runner)
	engine.Probe = probe
	_, err := engine.Install(context.Background(), InstallOptions{Config: Config{HTTPPort: 8080, HTTPSPort: 8443, AdminUsername: "admin"}, Manifest: manifest, ReleaseDir: release, Apply: true, AdminPasswordProvided: true, Preflight: PreflightOptions{Ports: []int{8080}}})
	var typed *InstallerError
	if !errors.As(err, &typed) || typed.Code != ErrFirewallBlocked {
		t.Fatalf("expected explicit consent error: %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the positive install path executes Linux package manager commands")
	}
	result, err := engine.Install(context.Background(), InstallOptions{Config: Config{HTTPPort: 8080, HTTPSPort: 8443, AdminUsername: "admin"}, Manifest: manifest, ReleaseDir: release, Apply: true, ConfirmFirewall: true, AdminPasswordProvided: true, Preflight: PreflightOptions{Ports: []int{8080}}})
	if err != nil || result.Status != StatusSuccess {
		t.Fatalf("consented install result=%+v err=%v", result, err)
	}
	if len(runner.Commands) == 0 || runner.Commands[0].Name != "ufw" {
		t.Fatalf("firewall command not recorded: %+v", runner.Commands)
	}
}

func TestInstallInventoryRecordsOwnership(t *testing.T) {
	root := t.TempDir()
	engine := NewEngine(root, NewFakeRunner())
	manifest := ReleaseManifest{Version: "v1.1.1", Commit: "abc", BinaryHash: strings.Repeat("a", 64), SchemaVersion: 14}
	if err := engine.recordInstallInventory(InstallOptions{Config: Config{DatabaseMode: "existing", PrometheusMode: "managed", RelayEnabled: true}, Manifest: manifest, ReleaseDir: "/opt/server-panel/releases/v1.1.1"}); err != nil {
		t.Fatal(err)
	}
	records, err := engine.Inventory.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 4 {
		t.Fatalf("records=%+v", records)
	}
	for _, record := range records {
		if record.Component == "postgresql" && (!record.Preexisting || record.InstalledByPanel) {
			t.Fatalf("postgres ownership=%+v", record)
		}
	}
}
