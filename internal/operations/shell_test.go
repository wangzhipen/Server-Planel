package operations

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/market"
)

// Every market job must launch as one exec argument, also on Agents that
// still run "sh -c <command>" (r408 and earlier): LNMP and the other stacks
// were 200-300 KiB and failed with E2BIG before the shell started.
func TestMarketCommandsFitOneArgument(t *testing.T) {
	for _, app := range market.Apps() {
		for _, line := range app.Lines {
			if len(line.Versions) == 0 {
				continue
			}
			for _, action := range []string{"install", "uninstall"} {
				command, err := CommandFor("linux", protocol.OperationRequest{Area: "market", Action: action, Name: app.ID, Version: line.Versions[0], Job: "0123456789abcdef", Confirm: true})
				if err != nil {
					t.Fatalf("%s %s: %v", app.ID, action, err)
				}
				if len(command) > MaxShellArgument {
					t.Errorf("%s %s %s: %d bytes", app.ID, line.Versions[0], action, len(command))
				}
			}
		}
	}
	long := strings.Repeat("x", MaxShellArgument+1)
	if args, stdin := ShellInvocation(long); stdin != long || args[1] != StdinShellScript {
		t.Fatal("long command still passed as an argument")
	}
	if args, stdin := ShellInvocation("echo ok"); stdin != "" || args[1] != "echo ok" {
		t.Fatalf("short command: %v %q", args, stdin)
	}
}

func TestStdinShellRunsALongScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	script := "X=" + strings.Repeat("a", 200<<10) + "\n" + `printf '%s\n' "${#X}"` + "\nread line || echo eof\n"
	args, stdin := ShellInvocation(script)
	cmd := exec.Command("/bin/sh", args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "204800\neof" {
		t.Fatalf("%v %q", err, out)
	}
}
