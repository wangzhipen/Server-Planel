package vmlab

import "path/filepath"

// noCloudISOGeneratorArgs creates the fixed NoCloud volume layout expected by
// cloud-init. Paths are service-owned files inside the managed seed directory;
// caller input is never used as an executable argument or ISO path.
func noCloudISOGeneratorArgs(seedDir, seedISO string) []string {
	return []string{
		"-output", seedISO,
		"-volid", "cidata",
		"-joliet",
		"-rock",
		"-graft-points",
		"user-data=" + filepath.Join(seedDir, "user-data"),
		"meta-data=" + filepath.Join(seedDir, "meta-data"),
		"network-config=" + filepath.Join(seedDir, "network-config"),
	}
}
