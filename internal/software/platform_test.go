package software

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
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
