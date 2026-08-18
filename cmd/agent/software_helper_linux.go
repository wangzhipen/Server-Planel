//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
)

func requireSoftwareHelperPrivilege() error {
	if os.Geteuid() != 0 {
		return errors.New("software helper must run as root")
	}
	return nil
}

func softwareHelperTimeout() time.Duration { return 30 * time.Minute }

func setupPrivilegedSoftware() error {
	if err := requireSoftwareHelperPrivilege(); err != nil {
		return err
	}
	return configurePrivilegedSoftware()
}

func configurePrivilegedSoftware() error {
	const (
		sudoersPath          = "/etc/sudoers.d/server-panel-v4-agent-software"
		operationSudoersPath = "/etc/sudoers.d/server-panel-v4-agent-operations"
		dropInPath           = "/etc/systemd/system/server-panel-v4-agent.service.d/software.conf"
	)
	if err := validateAgentBinaryForPrivilege("/usr/local/bin/server-panel-v4-agent"); err != nil {
		return err
	}
	if err := writeRootFile(sudoersPath, []byte(agentclientSoftwareSudoers()), 0440); err != nil {
		return err
	}
	if err := validateSudoers(sudoersPath); err != nil {
		return err
	}
	if err := writeRootFile(operationSudoersPath, []byte(agentclient.OperationHelperSudoers()), 0440); err != nil {
		return err
	}
	if err := validateSudoers(operationSudoersPath); err != nil {
		return err
	}
	if err := writeRootFile(dropInPath, []byte("[Service]\nNoNewPrivileges=false\n"), 0644); err != nil {
		return err
	}
	if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
		return err
	}
	return exec.Command("systemctl", "restart", "server-panel-v4-agent.service").Run()
}

func validateSudoers(path string) error { return exec.Command("visudo", "-cf", path).Run() }

func validateAgentBinaryForPrivilege(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() != 0755 {
		return errors.New("agent binary must be mode 0755")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return errors.New("agent binary must be owned by root")
	}
	return nil
}

func writeRootFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func agentclientSoftwareSudoers() string { return agentclient.SoftwareHelperSudoers() }
