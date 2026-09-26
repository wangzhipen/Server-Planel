//go:build !linux

package vmlab

func isImportedReadOnlyBase(string) bool { return false }
