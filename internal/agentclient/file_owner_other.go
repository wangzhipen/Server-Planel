//go:build !linux && !darwin && !freebsd

package agentclient

import (
	"errors"
	"os"
)

func preserveFileOwner(file *os.File, original os.FileInfo) error {
	return errors.New("atomic replacement cannot preserve ownership on this platform")
}

func adoptParent(string, bool) error { return nil }

func adoptTree(string) {}
