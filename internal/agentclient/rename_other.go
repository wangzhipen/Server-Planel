//go:build !linux && !windows

package agentclient

import "errors"

func renameNoReplace(from, to string) error {
	return errors.New("atomic no-replace move is unsupported on this operating system")
}
