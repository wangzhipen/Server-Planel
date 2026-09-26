//go:build !linux

package vmlab

// Native Windows development does not provision VMs. Production Panel builds
// use the Linux implementation backed by Statfs and reject unknown capacity.
func checkImageDownloadSpace(root string, bytesToWrite, reserve uint64) error { return nil }
