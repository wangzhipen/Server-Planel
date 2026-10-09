//go:build !linux

package main

import "errors"

func migrateFileRoots([]string) error {
	return errors.New("file-root migration is available only on Linux")
}
