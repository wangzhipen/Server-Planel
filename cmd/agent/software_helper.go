package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
)

func runSoftwareHelper(args []string) error {
	if err := requireSoftwareHelperPrivilege(); err != nil {
		return err
	}
	command, commandArgs, err := agentclient.SoftwareHelperCommand(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), softwareHelperTimeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, command, commandArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("software deployment timed out")
		}
		return fmt.Errorf("software deployment failed: %w", err)
	}
	return nil
}
