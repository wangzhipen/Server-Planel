//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// A new machine's job ends only when the machine can be used: SSH answers
// with the lab key, cloud-init has finished its first boot, and, when the
// panel's Agent was asked for, its service is running. Whatever stops short
// of that is said on the machine and in the job, instead of a machine that
// looks fine and cannot be reached.

const (
	labAgentService = "server-panel-agent-v8.service"

	labEventReady        = "ready"         // first boot finished and checked
	labEventFirstBoot    = "first-boot"    // first boot did not finish cleanly
	labEventAgentFailed  = "agent-failed"  // the panel's Agent is not running
	labEventScriptFailed = "script-failed" // the first-boot script ended with an error
)

// runSSH runs one command on a machine with the lab key.
func (l *Lab) runSSH(ctx context.Context, vm labVM, command string, timeout time.Duration) (string, error) {
	program, err := sshProgram()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := exec.CommandContext(ctx, program, l.sshArgs(vm, command)...)
	run.SysProcAttr = hiddenProcess()
	output, err := run.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

func clip(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) > limit {
		return "…" + text[len(text)-limit:]
	}
	return text
}

// waitReady follows a machine's first boot. The limits allow for software
// emulation, which is several times slower than WHPX.
func (l *Lab) waitReady(ctx context.Context, job *labJob, id string, agent bool) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	l.report(job, 0.96, "Waiting for "+vm.Name+" to boot")
	deadline := time.Now().Add(20 * time.Minute)
	for {
		if _, err := l.runSSH(ctx, vm, "true", 20*time.Second); err == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if current, err := l.machine(id); err != nil || !l.running(current) {
			return errors.New(vm.Name + " stopped while booting; see the serial console or qemu.log")
		}
		if time.Now().After(deadline) {
			detail := "SSH did not answer within 20 minutes; the serial console shows how far it got"
			l.recordEvent(id, labEventFirstBoot, detail, nil)
			return errors.New(detail)
		}
		time.Sleep(5 * time.Second)
	}

	l.report(job, 0.97, vm.Name+" is applying its first-boot settings")
	status, _ := l.runSSH(ctx, vm, "cloud-init status --wait >/dev/null 2>&1; cloud-init status --long", 20*time.Minute)
	if !strings.Contains(status, "status: done") {
		// The lab's own log says what really failed (V-04); cloud-init's
		// output only names the module that ran it.
		labLog, _ := l.runSSH(ctx, vm, "sudo tail -n 6 /var/log/server-panel-lab.log", time.Minute)
		detail := "first boot did not finish cleanly: " + clip(labLog, 400)
		if reason := firstBootReason(labLog); reason != "" {
			detail = reason + " | " + clip(labLog, 300)
		}
		if strings.TrimSpace(labLog) == "" {
			output, _ := l.runSSH(ctx, vm, "sudo tail -n 15 /var/log/cloud-init-output.log", time.Minute)
			detail = clip("first boot did not finish cleanly: "+status+" | "+output, 600)
		}
		l.recordEvent(id, labEventFirstBoot, detail, nil)
		return errors.New(detail)
	}

	if agent {
		l.report(job, 0.99, "Checking the panel Agent on "+vm.Name)
		if err := l.agentRunning(ctx, vm); err != nil {
			l.recordEvent(id, labEventAgentFailed, err.Error(), nil)
			return err
		}
	}
	l.recordEvent(id, labEventReady, "", nil)
	return nil
}

// agentRunning checks the panel's Agent service, waiting a little for it to
// settle, and gives the end of the install log when it is not running.
func (l *Lab) agentRunning(ctx context.Context, vm labVM) error {
	for attempt := 0; attempt < 6; attempt++ {
		state, _ := l.runSSH(ctx, vm, "systemctl is-active "+labAgentService, 30*time.Second)
		if state == "active" {
			return nil
		}
		time.Sleep(5 * time.Second)
	}
	log, _ := l.runSSH(ctx, vm, "sudo tail -n 12 /var/log/server-panel-lab.log; sudo journalctl -u "+labAgentService+" -n 8 --no-pager", time.Minute)
	return fmt.Errorf("the panel Agent is not running; use Join the panel to install it again. %s", clip(log, 500))
}

// firstBootReason names the common first-boot failures found in the lab's
// log, in words the page can explain; "" when none matches.
func firstBootReason(labLog string) string {
	text := strings.ToLower(labLog)
	switch {
	case strings.Contains(text, "registration failed: 401"), strings.Contains(text, "registration failed: 403"):
		return "the panel refused the Agent's registration (the token expired or was already used); use Join the panel to try again"
	case strings.Contains(text, "agent checksum mismatch"):
		return "the Agent download was damaged; use Join the panel to try again"
	case strings.Contains(text, "could not resolve host"), strings.Contains(text, "connection timed out"), strings.Contains(text, "failed to connect"), strings.Contains(text, "connection refused"):
		return "the machine could not reach the panel or a download source; check the panel address and this computer's network"
	case strings.Contains(text, "temporary failure resolving"), strings.Contains(text, "unable to locate package"), strings.Contains(text, "failed to download metadata"):
		return "the machine could not reach the package mirror; check this computer's network or proxy"
	}
	return ""
}
