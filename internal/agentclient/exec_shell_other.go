//go:build !linux

package agentclient

import (
	"context"
	"errors"
)

func runShellCommand(context.Context, string, int) (string, int, error) {
	return "", -1, errors.New("shell commands run on Linux hosts only")
}

func runShellCommandWithEnv(context.Context, string, map[string]string, int) (string, int, error) {
	return "", -1, errors.New("shell commands run on Linux hosts only")
}
