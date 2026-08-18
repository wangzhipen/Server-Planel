package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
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
	cmd := exec.CommandContext(ctx, command, commandArgs...)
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
