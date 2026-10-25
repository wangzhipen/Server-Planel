//go:build !linux

package agentclient

import "errors"

func runShellCommand(string, int) (string, int, error) {
	return "", -1, errors.New("shell commands run on Linux hosts only")
}
