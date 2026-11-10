package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// A machine can be given a script when it is created: it runs once inside,
// as root, at the end of the first boot (after the panel's Agent), with its
// output in labScriptLog and its exit status in labScriptExit. Templates and
// scenarios use the same mechanism.

const (
	labScriptDir  = "/var/lib/server-panel-lab"
	labScriptFile = labScriptDir + "/init.sh"
	labScriptExit = labScriptDir + "/init.exit"
	labScriptLog  = "/var/log/server-panel-lab-init.log"
)

// labScriptRun is the shell line that writes the script and runs it: by its
// own #! line when it has one, by sh otherwise.
func labScriptRun(script string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(script))
	return "mkdir -p " + labScriptDir + " && echo " + encoded + " | base64 -d > " + labScriptFile + " && chmod 700 " + labScriptFile + "; " +
		"export HOME=/root DEBIAN_FRONTEND=noninteractive; cd /root; " +
		"{ if [ \"$(head -c 2 " + labScriptFile + ")\" = '#!' ]; then " + labScriptFile + "; else sh " + labScriptFile + "; fi; } >" + labScriptLog + " 2>&1; " +
		"echo $? > " + labScriptExit
}

// scriptResult waits for the first-boot script of a running machine and
// records it when it failed.
func (l *Lab) scriptResult(ctx context.Context, id string) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Minute)
	for {
		status, err := l.runSSH(ctx, vm, "sudo cat "+labScriptExit+" 2>/dev/null", 30*time.Second)
		status = strings.TrimSpace(status)
		if err == nil && status != "" {
			if status == "0" {
				l.remember(id, labHistory{Kind: "script", Detail: "exit 0"})
				return nil
			}
			output, _ := l.runSSH(ctx, vm, "sudo tail -n 15 "+labScriptLog, time.Minute)
			detail := clip(fmt.Sprintf("the first-boot script ended with status %s: %s", status, output), 600)
			l.recordEvent(id, labEventScriptFailed, detail, nil)
			return fmt.Errorf("%s is ready, but %s", vm.Name, detail)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s is ready, but its first-boot script is still running after 30 minutes; its output is in %s", vm.Name, labScriptLog)
		}
		time.Sleep(5 * time.Second)
	}
}

// scriptLog is the script's output so far and its status ("" while it runs).
func (l *Lab) scriptLog(id string) (string, error) {
	vm, err := l.machine(id)
	if err != nil {
		return "", err
	}
	if vm.Script == "" {
		return "", fmt.Errorf("%s has no first-boot script", vm.Name)
	}
	if !l.running(vm) {
		return "", fmt.Errorf("start %s to read its script's output", vm.Name)
	}
	output, err := l.runSSH(context.Background(), vm, "sudo tail -c 65536 "+labScriptLog+" 2>/dev/null; echo; echo \"== exit: $(sudo cat "+labScriptExit+" 2>/dev/null || echo running)\"", time.Minute)
	if err != nil && output == "" {
		return "", fmt.Errorf("could not reach %s over SSH", vm.Name)
	}
	return output, nil
}
