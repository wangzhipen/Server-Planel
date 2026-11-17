//go:build !linux && !windows

package agentclient

import (
	"os/exec"

	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

func hideLogCommandWindow(*exec.Cmd) {}

func logCollectors() []logship.Collector { return nil }
