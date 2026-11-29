//go:build windows

package agentclient

import (
	"os/exec"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

func hideLogCommandWindow(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// logCollectors reads the Windows event log and, with Docker, its events.
func logCollectors() []logship.Collector {
	collectors := []logship.Collector{&logship.WinEventCollector{Run: runLogCommand}}
	if locateDocker() != "" {
		collectors = append(collectors, &logship.DockerCollector{Fetch: dockerEvents, Repeats: execRepeats})
	}
	return collectors
}
