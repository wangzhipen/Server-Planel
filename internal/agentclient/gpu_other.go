//go:build !windows

package agentclient

import (
	"os"
	"os/exec"
)

func nvidiaSMI() string {
	for _, path := range []string{"/usr/bin/nvidia-smi", "/usr/local/bin/nvidia-smi", "/usr/local/nvidia/bin/nvidia-smi", "/usr/lib/wsl/lib/nvidia-smi"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func hideWindow(*exec.Cmd) {}
