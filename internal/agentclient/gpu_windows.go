//go:build windows

package agentclient

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// nvidiaSMI looks only where the driver installs it: the service runs as
// SYSTEM and must not start whatever is first in PATH.
func nvidiaSMI() string {
	for _, path := range []string{
		filepath.Join(os.Getenv("SystemRoot"), "System32", "nvidia-smi.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "NVIDIA Corporation", "NVSMI", "nvidia-smi.exe"),
	} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func hideWindow(command *exec.Cmd) { command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
