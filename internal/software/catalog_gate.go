package software

import (
	"fmt"
	"strings"
)

// CatalogGate verifies that every published software entry can be surfaced to
// the generic AI software tools and has a concrete inventory/installation
// strategy in this package. Runtime compatibility is still checked by the
// selected executor immediately before a task is created or executed.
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
		packages, ok := directInventoryPackages[item.ID]
		if item.ID != brokerSoftwareID && (!ok || !validPackageSet(packages)) {
			return fmt.Errorf("%s has no direct inventory strategy", item.ID)
		}
		for version, artifact := range item.Artifacts {
			known := false
			for _, candidate := range item.Versions {
				if candidate == version {
					known = true
					break
				}
			}
			if !known {
				return fmt.Errorf("%s artifact version %s is not published", item.ID, version)
			}
			if err := ValidateArtifact(artifact); err != nil {
				return fmt.Errorf("%s artifact %s: %w", item.ID, version, err)
			}
		}
		manifest := BuildManifest(item)
		if err := ValidateManifest(manifest); err != nil {
			return fmt.Errorf("%s manifest: %w", item.ID, err)
		}
		adapter, registered := PackageAdapterFor(item.ID)
		shouldInstall := registered && containsString(adapter.Operations, "install") && len(adapter.HealthChecks) > 0
		if item.Installable != shouldInstall {
			return fmt.Errorf("%s availability is not backed by a registered adapter", item.ID)
		}
	}
	return nil
}

// validPackageSet keeps catalog-derived package manager arguments explicit and
// shell-safe. The executor treats these values as argv-like tokens inside a
// fixed script; an empty or malformed entry would turn the generic catalog
// strategy into a false capability claim or an injection surface.
func validPackageSet(packages directInventoryPackageSet) bool {
	all := append(append(append([]string{}, packages.Debian...), packages.RPM...), packages.Alpine...)
	if len(all) == 0 {
		return false
	}
	for _, name := range all {
		name = strings.TrimSpace(name)
		if name == "" || strings.ContainsAny(name, " \t\r\n;|&$`'\"<>\\") {
			return false
		}
	}
	return true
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
	if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Detect) == "" || strings.TrimSpace(item.Install) == "" || strings.TrimSpace(item.Upgrade) == "" || strings.TrimSpace(item.Uninstall) == "" || strings.TrimSpace(item.Start) == "" || strings.TrimSpace(item.Stop) == "" || strings.TrimSpace(item.Restart) == "" || strings.TrimSpace(item.Verify) == "" {
		return false
	}
	packages, inventorySupported := directInventoryPackages[item.ID]
	return item.ID == brokerSoftwareID || (inventorySupported && validPackageSet(packages))
}
