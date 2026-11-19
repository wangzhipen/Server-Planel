package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
)

func runOperationHelper(args []string) error {
	if err := requireSoftwareHelperPrivilege(); err != nil {
		return err
	}
	command, commandArgs, err := agentclient.OperationHelperCommand(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var stdin string
	if command == "/bin/sh" && len(commandArgs) == 2 && commandArgs[0] == "-c" {
		commandArgs, stdin = hostoperations.ShellInvocation(commandArgs[1])
	}
	cmd := exec.CommandContext(ctx, command, commandArgs...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("operation timed out")
		}
		return fmt.Errorf("operation failed: %w", err)
	}
	return nil
}
