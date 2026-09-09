package software

import (
	"fmt"
	"strings"
)

// CatalogGate verifies that every published software entry can be surfaced to
// the generic AI software tools. It checks declarative capability metadata;
// execution still goes through Service and the selected executor.
func CatalogGate() error {
	for _, item := range catalog {
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Name) == "" {
			return fmt.Errorf("catalog entry has no identity")
		}
		if len(item.SupportedOS) == 0 || len(item.OSVersions) == 0 || len(item.SupportedArch) == 0 {
			return fmt.Errorf("%s has incomplete compatibility metadata", item.ID)
		}
		if len(item.Versions) == 0 || strings.TrimSpace(item.DefaultVersion) == "" {
			return fmt.Errorf("%s has no valid version strategy", item.ID)
		}
		for _, version := range item.Versions {
			if strings.TrimSpace(version) == "" {
				return fmt.Errorf("%s has an empty version", item.ID)
			}
		}
		for field, value := range map[string]string{"install": item.Install, "upgrade": item.Upgrade, "uninstall": item.Uninstall, "start": item.Start, "stop": item.Stop, "restart": item.Restart, "detect": item.Detect, "verify": item.Verify, "healthCheck": item.HealthCheck, "installMethod": item.InstallMethod} {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("%s has no %s strategy", item.ID, field)
			}
		}
		if item.Uninstall == "catalog.uninstall" && item.ID == "" {
			return fmt.Errorf("%s has no safe uninstall strategy", item.ID)
		}
	}
	return nil
}

func CatalogAICoverage() (published, supported int) {
	for _, item := range catalog {
		published++
		if catalogToolCapable(item) {
			supported++
		}
	}
	return published, supported
}

func catalogToolCapable(item Software) bool {
	return strings.TrimSpace(item.ID) != "" && strings.TrimSpace(item.Detect) != "" && strings.TrimSpace(item.Install) != "" && strings.TrimSpace(item.Upgrade) != "" && strings.TrimSpace(item.Uninstall) != "" && strings.TrimSpace(item.Start) != "" && strings.TrimSpace(item.Stop) != "" && strings.TrimSpace(item.Restart) != "" && strings.TrimSpace(item.Verify) != ""
}
