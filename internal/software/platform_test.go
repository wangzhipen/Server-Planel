package software

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func TestDetectPlatformNormalizesSupportedDistributions(t *testing.T) {
	tests := []struct {
		name, os, distribution, manager, version, arch string
	}{
		{"centos7", "CentOS 7 x86_64", "centos", "yum", "7", "amd64"},
		{"rocky9", "Rocky Linux 9 aarch64", "rocky", "dnf", "9", "arm64"},
		{"ubuntu22", "Ubuntu 22.04 amd64", "ubuntu", "apt", "22.04", "amd64"},
		{"debian12", "Debian GNU/Linux 12 x86_64", "debian", "apt", "12", "amd64"},
		{"windows", "Windows Server 2022 x86_64", "windows", "binary", "2022", "amd64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectPlatform(hosts.Host{OS: tt.os})
			if got.Distribution != tt.distribution || got.PackageManager != tt.manager || got.DistributionVersion != tt.version || got.Architecture != tt.arch {
				t.Fatalf("platform=%+v", got)
			}
		})
	}
}

func TestResolveCompatibilityUsesCatalogVersions(t *testing.T) {
	result, err := ResolveCompatibility(hosts.Host{ID: "h1", OS: "CentOS 7 x86_64"}, "nginx", "1.20.1")
	if err != nil || !result.Supported || result.Platform.PackageManager != "yum" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if _, err := ResolveCompatibility(hosts.Host{ID: "h1", OS: "Ubuntu 22.04"}, "nginx", "does-not-exist"); err != nil {
		t.Fatalf("unexpected resolver error: %v", err)
	}
}

func TestResolveVersionUsesCatalogPolicy(t *testing.T) {
	item, ok := GetSoftware("nginx")
	if !ok {
		t.Fatal("nginx missing from catalog")
	}
	for _, policy := range []string{"latest", "recommended"} {
		version, err := ResolveVersion(item, policy)
		if err != nil || version != item.LatestVersion {
			t.Fatalf("policy=%s version=%q err=%v", policy, version, err)
		}
	}
	for _, policy := range []string{"stable", "lts"} {
		if _, err := ResolveVersion(item, policy); err == nil {
			t.Fatalf("policy=%s must be rejected until the catalog publishes a channel", policy)
		}
	}
	if _, err := ResolveVersion(item, "unknown"); err == nil {
		t.Fatal("unknown catalog version must be rejected")
	}
}

func TestResolveCompatibilityRejectsUnknownPlatform(t *testing.T) {
	result, err := ResolveCompatibility(hosts.Host{ID: "unknown", OS: ""}, "nginx", "")
	if err != nil {
		t.Fatalf("unexpected resolver error: %v", err)
	}
	if result.Supported || len(result.Versions) != 0 {
		t.Fatalf("unknown platform must not be reported compatible: %+v", result)
	}
}

func TestParseDirectPlatformProbeRequiresCompleteSupportedFacts(t *testing.T) {
	host := hosts.Host{ID: "vm", OS: "ubuntu", ConnectionMode: "direct"}
	platform, err := parseDirectPlatformProbe("SP_PLATFORM\tubuntu\t24.04\tx86_64\t6.8.0-1-generic\tapt\tsystemd", host)
	if err != nil {
		t.Fatal(err)
	}
	if platform.OSFamily != "linux" || platform.Distribution != "ubuntu" || platform.DistributionVersion != "24.04" || platform.Architecture != "amd64" || platform.PackageManager != "apt" || platform.Source != "ssh" {
		t.Fatalf("normalized direct probe=%+v", platform)
	}
	if _, err := parseDirectPlatformProbe("SP_PLATFORM\tubuntu\t24.04\tunknown\t6.8\tapt\tsystemd", host); err == nil {
		t.Fatal("probe without recognized architecture must not be trusted for compatibility")
	}
}

func TestPlatformSnapshotCacheUsesLiveFactsAndRefresh(t *testing.T) {
	cache := NewPlatformSnapshotCache(time.Hour)
	host := hosts.Host{ID: "h1", OS: "CentOS 7 x86_64"}
	first := cache.Resolve(host, PlatformFacts{OS: "Rocky Linux", OSVersion: "9", Architecture: "aarch64", Kernel: "5.14"}, "agent", false)
	if first.Distribution != "rocky" || first.DistributionVersion != "9" || first.Architecture != "arm64" || first.Source != "agent" {
		t.Fatalf("live platform facts were not normalized: %+v", first)
	}
	second := cache.Resolve(host, PlatformFacts{OS: "Ubuntu", OSVersion: "22.04", Architecture: "x86_64"}, "agent", false)
	if second.Distribution != "rocky" {
		t.Fatalf("cached snapshot was not reused: %+v", second)
	}
	refreshed := cache.Resolve(host, PlatformFacts{OS: "Ubuntu", OSVersion: "22.04", Architecture: "x86_64"}, "agent", true)
	if refreshed.Distribution != "ubuntu" || refreshed.PackageManager != "apt" {
		t.Fatalf("forced refresh did not replace snapshot: %+v", refreshed)
	}
}

func TestSQLitePlatformSnapshotStoreRoundTrip(t *testing.T) {
	db, err := sql.Open("sqlite", "file:platform-snapshot-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE host_platform_snapshots (host_id TEXT PRIMARY KEY, distribution TEXT NOT NULL, distribution_version TEXT NOT NULL, architecture TEXT NOT NULL, package_manager TEXT NOT NULL, kernel TEXT NOT NULL, init_system TEXT NOT NULL, container_runtime TEXT NOT NULL, checked_at TEXT NOT NULL, source TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewSQLitePlatformSnapshotStore(db)
	want := Platform{HostID: "h1", Distribution: "rocky", DistributionVersion: "9", Architecture: "arm64", PackageManager: "dnf", Kernel: "5.14", InitSystem: "systemd", Source: "agent", CheckedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := store.Save(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.Load(context.Background(), "h1")
	if err != nil || !found {
		t.Fatalf("load snapshot found=%v err=%v", found, err)
	}
	if got.Distribution != want.Distribution || got.Architecture != want.Architecture || got.OSFamily != "linux" || got.Source != want.Source {
		t.Fatalf("snapshot=%+v", got)
	}
}
