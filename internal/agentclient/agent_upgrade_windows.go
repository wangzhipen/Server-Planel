//go:build windows

package agentclient

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
)

// startAgentUpgradeWorker writes the upgrade worker and starts it detached
// (own process group, no console, no inherited handles), because stopping
// the service ends this process.
func startAgentUpgradeWorker(request protocol.OperationRequest) error {
	worker, err := hostoperations.WindowsAgentUpgradeWorker(request)
	if err != nil {
		return err
	}
	dir := filepath.Join(os.Getenv("ProgramData"), "ServerPanel", "Agent")
	path := filepath.Join(dir, "agent-upgrade.ps1")
	// A UTF-8 BOM makes Windows PowerShell 5.1 read the file as UTF-8.
	if err := os.WriteFile(path, append([]byte{0xEF, 0xBB, 0xBF}, worker...), 0o600); err != nil {
		return err
	}
	cmd := exec.Command(powershellExecutable(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-File", path)
	const detachedProcess, newProcessGroup = 0x00000008, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | newProcessGroup, HideWindow: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
