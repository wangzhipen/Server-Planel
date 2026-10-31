//go:build windows

package agentclient

import (
	"context"
	"strings"
	"testing"
)

func TestRunPowerShellScript(t *testing.T) {
	// PowerShell can take tens of seconds to start while the whole suite runs
	// in parallel; the budget is for the script, not for a loaded machine.
	output, code, err := runPowerShellScript(context.Background(), "Write-Output '中文输出 ok'; exit 3", 180)
	if err != nil || code != 3 || !strings.Contains(output, "中文输出 ok") {
		t.Fatalf("output %q code %d err %v", output, code, err)
	}
	if _, code, err := runPowerShellScript(context.Background(), "Start-Sleep -Seconds 5", 1); err == nil || code != -1 {
		t.Fatalf("timeout not reported: code %d err %v", code, err)
	}
}
