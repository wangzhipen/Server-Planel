//go:build !linux

package agentclient

import (
	"context"
	"errors"
)

func runShellCommand(context.Context, string, int) (string, int, error) {
	return "", -1, errors.New("shell commands run on Linux hosts only")
}
